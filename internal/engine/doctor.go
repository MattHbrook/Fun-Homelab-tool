package engine

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Journal kinds written by the doctor.
const (
	KindDiagnosed = "diagnosed"
	KindCured     = "cured"
)

// DoctorEvery is how often Dr. Tidepool does the rounds.
var DoctorEvery = 2 * time.Minute

// curedAfter is how many rounds in a row a diagnosis must be absent before
// it's closed, so a creature hovering at a threshold doesn't flap.
const curedAfter = 2

type openDiag struct {
	d      keeper.Diagnosis
	missed int // consecutive rounds it didn't show up
}

// Clinic returns every open diagnosis, worst first.
func (e *Engine) Clinic() []keeper.Diagnosis {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]keeper.Diagnosis, 0, len(e.diags))
	for _, o := range e.diags {
		out = append(out, o.d)
	}
	sortDiags(out)
	return out
}

// Diagnoses returns one creature's open diagnoses, worst first.
func (e *Engine) Diagnoses(key string) []keeper.Diagnosis {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := []keeper.Diagnosis{}
	for _, o := range e.diags {
		if o.d.Key == key {
			out = append(out, o.d)
		}
	}
	sortDiags(out)
	return out
}

// DoctorCheckedAt is when the doctor last did the rounds.
func (e *Engine) DoctorCheckedAt() time.Time {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.doctorAt
}

func sortDiags(ds []keeper.Diagnosis) {
	sort.SliceStable(ds, func(i, j int) bool {
		if a, b := keeper.Rank(ds[i].Severity), keeper.Rank(ds[j].Severity); a != b {
			return a > b
		}
		if !ds[i].Since.Equal(ds[j].Since) {
			return ds[i].Since.After(ds[j].Since)
		}
		return ds[i].Key+ds[i].Code < ds[j].Key+ds[j].Code
	})
}

func diagID(key, code string) string { return key + "\x00" + code }

// loadDiagnoses restores open diagnoses from the last run, so a restart of
// Tidepool doesn't re-announce everything.
func (e *Engine) loadDiagnoses(ctx context.Context) {
	rows, err := e.st.LoadDiagnoses(ctx)
	if err != nil {
		e.log.Warn("load diagnoses", "err", err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range rows {
		var d keeper.Diagnosis
		if json.Unmarshal(r.Body, &d) == nil {
			e.diags[diagID(r.Key, r.Code)] = &openDiag{d: d}
		}
	}
}

// runDoctor does the rounds now and then, and soon after anything happens.
func (e *Engine) runDoctor(ctx context.Context) {
	first := time.NewTimer(15 * time.Second)
	defer first.Stop()
	t := time.NewTicker(DoctorEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		case <-t.C:
		case <-e.doctorKick:
			// Let the dust settle (a restart often comes with a few events).
			select {
			case <-time.After(20 * time.Second):
			case <-ctx.Done():
				return
			}
		}
		e.Rounds(ctx)
	}
}

// Rounds examines every creature once and journals what changed. Calls are
// serialised: a round reads the open diagnoses (for hysteresis) and then
// replaces them, so two rounds must never interleave.
func (e *Engine) Rounds(ctx context.Context) {
	e.roundsMu.Lock()
	defer e.roundsMu.Unlock()
	now := e.now()
	snap := e.Snapshot()
	recent, err := e.st.SamplesSince(ctx, now.Add(-90*time.Minute))
	if err != nil {
		e.log.Warn("doctor: samples", "err", err)
		return
	}
	day, err := e.st.Buckets(ctx, now.Add(-24*time.Hour), 10*time.Minute)
	if err != nil {
		e.log.Warn("doctor: buckets", "err", err)
		return
	}
	journal, err := e.st.JournalSince(ctx, now.Add(-14*24*time.Hour), 20000)
	if err != nil {
		e.log.Warn("doctor: journal", "err", err)
		return
	}
	byKey := map[string][]tank.Entry{}
	for _, en := range journal {
		if en.Key != "" && en.Kind != KindDiagnosed && en.Kind != KindCured {
			byKey[en.Key] = append(byKey[en.Key], en)
		}
	}
	w := keeper.World{Now: now, HostMem: uint64(max(snap.Host.MemTotal, 0)), Fish: snap.Fish, Loc: time.Local, Quote: e.cfg.QuoteHealth}
	open := map[string]map[string]bool{}
	e.mu.RLock()
	for _, o := range e.diags {
		if open[o.d.Key] == nil {
			open[o.d.Key] = map[string]bool{}
		}
		open[o.d.Key][o.d.Code] = true
	}
	e.mu.RUnlock()
	found := map[string]keeper.Diagnosis{}
	for _, f := range snap.Fish {
		p := keeper.Patient{Fish: f, Recent: recent[f.Key], Day: day[f.Key], Journal: byKey[f.Key], Open: open[f.Key]}
		for _, d := range keeper.Examine(p, w) {
			found[diagID(d.Key, d.Code)] = d
		}
	}

	var entries []tank.Entry
	e.mu.Lock()
	for id, d := range found {
		if o, ok := e.diags[id]; ok {
			if !o.d.Since.IsZero() && o.d.Since.Before(d.Since) {
				d.Since = o.d.Since // first seen wins
			}
			o.d, o.missed = d, 0
			continue
		}
		e.diags[id] = &openDiag{d: d}
		entries = append(entries, tank.Entry{
			Time: now, Key: d.Key, Nickname: d.Nickname, Species: speciesOf(snap.Fish, d.Key),
			Kind: KindDiagnosed, Severity: d.Severity,
			Title:  "Doctor's note for " + d.Nickname + ": " + lowerFirst(d.Title),
			Detail: d.Summary,
		})
	}
	alive := map[string]bool{}
	for _, f := range snap.Fish {
		alive[f.Key] = true
	}
	for id, o := range e.diags {
		if _, ok := found[id]; ok {
			continue
		}
		o.missed++
		if !alive[o.d.Key] {
			delete(e.diags, id) // swam away: nothing to cure
			continue
		}
		if o.missed < curedAfter {
			continue
		}
		delete(e.diags, id)
		entries = append(entries, tank.Entry{
			Time: now, Key: o.d.Key, Nickname: o.d.Nickname, Species: speciesOf(snap.Fish, o.d.Key),
			Kind: KindCured, Severity: tank.SevGood,
			Title:  o.d.Nickname + " got a clean bill of health",
			Detail: "No longer: " + lowerFirst(o.d.Title),
		})
	}
	e.doctorAt = now
	stored := make([]store.StoredDiagnosis, 0, len(e.diags))
	for _, o := range e.diags {
		b, _ := json.Marshal(o.d)
		stored = append(stored, store.StoredDiagnosis{Key: o.d.Key, Code: o.d.Code, Since: o.d.Since, Body: b})
	}
	e.mu.Unlock()

	if err := e.st.ReplaceDiagnoses(ctx, stored); err != nil {
		e.log.Warn("save diagnoses", "err", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key+entries[i].Kind < entries[j].Key+entries[j].Kind })
	if err := e.st.AddEntries(ctx, entries); err != nil {
		e.log.Error("save journal", "err", err)
	}
	rc := e.loadRecent(now)
	e.mu.Lock()
	e.rebuildLocked(now, rc)
	s := e.snap
	s.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()
	for _, en := range entries {
		e.log.Info("journal", "fish", en.Key, "kind", en.Kind, "title", en.Title)
		if e.notify != nil {
			e.notify(en)
		}
	}
	e.publish(Update{Snapshot: &s, Entries: entries})
}

// applyDiagsLocked marks each creature with its worst open diagnosis.
func (e *Engine) applyDiagsLocked(fish []tank.Fish) {
	if len(e.diags) == 0 {
		return
	}
	worst := map[string]keeper.Diagnosis{}
	for _, o := range e.diags {
		if w, ok := worst[o.d.Key]; !ok || keeper.Rank(o.d.Severity) > keeper.Rank(w.Severity) {
			worst[o.d.Key] = o.d
		}
	}
	for i := range fish {
		if d, ok := worst[fish[i].Key]; ok {
			fish[i].Diag, fish[i].DiagSev = d.Code, d.Severity
		}
	}
}

func speciesOf(fish []tank.Fish, key string) string {
	for _, f := range fish {
		if f.Key == key {
			return f.Species
		}
	}
	return ""
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
