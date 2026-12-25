package engine

import (
	"context"
	"time"

	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// KindBirthday is the journal kind for anniversaries in the tank.
const KindBirthday = "birthday"

// BioEvery is how often today's rollup is refreshed and birthdays checked.
var BioEvery = time.Hour

// runBio keeps the daily rollups current and celebrates anniversaries.
// Samples only live for a week, so the rollups are what remembers longer.
func (e *Engine) runBio(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	// Catch up on days missed while Tidepool was off, but only as far back
	// as samples are complete: a half-pruned day would overwrite a good row.
	keep := e.cfg.SampleRetention
	if keep <= 0 {
		keep = 7 * 24 * time.Hour
	}
	// Only roll up days whose samples are all still kept.
	complete := max(0, int(keep/(24*time.Hour))-1)
	e.rollup(ctx, min(7, complete))
	e.Birthdays(ctx)
	t := time.NewTicker(BioEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.rollup(ctx, min(1, complete)) // yesterday's last hours, if still kept
			e.Birthdays(ctx)
		}
	}
}

// rollup summarises today and the previous `back` days.
func (e *Engine) rollup(ctx context.Context, back int) {
	now := e.now().In(time.Local)
	for i := back; i >= 0; i-- {
		if err := e.st.RollupDay(ctx, now.AddDate(0, 0, -i), e.cfg.StatsInterval); err != nil {
			e.log.Warn("daily rollup", "err", err)
			return
		}
	}
	e.heaviestFrom(ctx, now)
}

// heaviestFrom finds who ate the most memory on average over 30 days.
func (e *Engine) heaviestFrom(ctx context.Context, now time.Time) {
	all, err := e.st.Days(ctx, "", now.AddDate(0, 0, -30).Format(store.DayFormat))
	if err != nil {
		return
	}
	best, bestMem := "", 0.0
	for k, ds := range all {
		s, n := 0.0, 0
		for _, d := range ds {
			if d.UpMin > 0 {
				s += float64(d.MemAvg)
				n++
			}
		}
		if n > 0 && s/float64(n) > bestMem {
			best, bestMem = k, s/float64(n)
		}
	}
	e.mu.Lock()
	e.heaviest = best
	e.mu.Unlock()
}

// Bio writes one creature's biography.
func (e *Engine) Bio(ctx context.Context, key string) (bio.Bio, bool, error) {
	f, ok := e.Fish(key)
	if !ok {
		return bio.Bio{}, false, nil
	}
	now := e.now()
	days, err := e.st.Days(ctx, key, now.In(time.Local).AddDate(-1, 0, 0).Format(store.DayFormat))
	if err != nil {
		return bio.Bio{}, true, err
	}
	journal, err := e.st.Journal(ctx, store.JournalQuery{Key: key, Since: now.Add(-31 * 24 * time.Hour), Limit: 500})
	if err != nil {
		return bio.Bio{}, true, err
	}
	watched, err := e.st.Watched(ctx, now.In(time.Local).AddDate(-1, 0, 0).Format(store.DayFormat))
	if err != nil {
		return bio.Bio{}, true, err
	}
	e.mu.RLock()
	w := bio.World{Now: now, Loc: time.Local, Heaviest: e.heaviest, Watched: watched}
	e.mu.RUnlock()
	return bio.Write(f, days[key], journal, w), true, nil
}

// Birthdays journals today's anniversaries, once per creature per day.
func (e *Engine) Birthdays(ctx context.Context) {
	now := e.now()
	today := now.In(time.Local).Format(store.DayFormat)
	var entries []tank.Entry
	var marks []string
	for _, f := range e.Snapshot().Fish {
		if f.Birthday == "" {
			continue
		}
		mk := "birthday:" + f.Key + ":" + today
		if v, _ := e.st.Meta(ctx, mk); v != "" {
			continue
		}
		title, detail := bio.Toast(f.Nickname, f.Birthday)
		entries = append(entries, tank.Entry{
			Time: now, Key: f.Key, Nickname: f.Nickname, Species: f.Species,
			Kind: KindBirthday, Severity: tank.SevGood, Title: title, Detail: detail,
		})
		marks = append(marks, mk)
	}
	if len(entries) == 0 {
		return
	}
	if err := e.st.AddEntries(ctx, entries); err != nil {
		e.log.Error("save journal", "err", err)
		return // no marks written: the next check tries again
	}
	for _, mk := range marks {
		if err := e.st.SetMeta(ctx, mk, "1"); err != nil {
			e.log.Warn("birthday", "err", err)
		}
	}
	for _, en := range entries {
		e.log.Info("journal", "fish", en.Key, "kind", en.Kind, "title", en.Title)
		if e.notify != nil {
			e.notify(en)
		}
	}
	e.publish(Update{Entries: entries})
}
