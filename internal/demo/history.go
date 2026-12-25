package demo

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// historyMeta marks a database the demo has already given a past.
const historyMeta = "demo.history"

// Backfill gives a fresh demo database a past, so the doctor (and anything
// else that looks back) has a story to tell from the first minute:
//
//   - a day and a half of stats samples for every running creature, which
//     shows Immich's machine-learning worker slowly leaking memory;
//   - Tautulli restarting at about ten past three every night (a ritual);
//   - Music Assistant updating its image this morning and falling over
//     three times since.
//
// It runs once per database and changes the simulated boxes to match.
func (s *Source) Backfill(ctx context.Context, st *store.Store, now time.Time) error {
	if v, _ := st.Meta(ctx, historyMeta); v != "" {
		return nil
	}
	s.mu.Lock()
	var entries []tank.Entry
	entry := func(b *box, t time.Time, kind, sev, title, detail string) {
		name := b.c.Names[0][1:]
		nick := tank.Nickname(name)
		entries = append(entries, tank.Entry{
			Time: t, Key: name, Nickname: nick, Species: tank.ClassifySpecies(name, b.c.Image, b.c.Labels),
			Kind: kind, Severity: sev, Title: nick + " " + title, Detail: detail,
		})
	}

	for _, b := range s.boxes {
		switch b.c.Names[0] {
		case "/tautulli":
			// Restarted by a nightly cron job, at 03:08–03:14.
			var last time.Time
			for d := 6; d >= 0; d-- {
				day := now.AddDate(0, 0, -d)
				t := time.Date(day.Year(), day.Month(), day.Day(), 3, 8+(d*5)%7, 0, 0, now.Location())
				if !t.Before(now) {
					continue
				}
				entry(b, t, tank.KindRestarted, tank.SevWarn, "did a backflip", "Container restarted")
				last = t
			}
			if !last.IsZero() {
				b.startedAt = last
				b.restarts += 6
			}
		case "/music-assistant":
			// Updated this morning, and it hasn't been right since.
			molt := now.Add(-7 * time.Hour)
			old := "sha256:" + stableID("image:old:" + b.c.Image)[:32]
			entry(b, molt, tank.KindMolted, tank.SevGood, "molted into shiny new scales",
				fmt.Sprintf("Image updated: %s (%s → %s)", b.c.Image, tank.ShortImageID(old), tank.ShortImageID(b.c.ImageID)))
			entry(b, molt.Add(14*time.Minute), tank.KindDied, tank.SevBad, "went belly-up", "Exited with code 1 (application error)")
			entry(b, molt.Add(15*time.Minute), tank.KindWoke, tank.SevGood, "woke up", "Container started")
			entry(b, molt.Add(52*time.Minute), tank.KindRestarted, tank.SevWarn, "did a backflip", "Container restarted")
			entry(b, molt.Add(2*time.Hour+5*time.Minute), tank.KindRestarted, tank.SevWarn, "did a backflip", "Container restarted")
			b.startedAt = molt.Add(2*time.Hour + 5*time.Minute)
			b.restarts += 3
		}
	}

	// Samples every five minutes, newest last, from the same formulas Stats
	// uses, so the live line carries on where the past leaves off.
	const step = 5 * time.Minute
	from := now.Add(-36 * time.Hour).Truncate(step)
	var batches []struct {
		t   time.Time
		pts map[string]store.Sample
	}
	for t := from; t.Before(now.Add(-step)); t = t.Add(step) {
		pts := map[string]store.Sample{}
		sec := float64(t.UnixMilli()) / 1000
		for _, b := range s.boxes {
			if b.c.State != "running" {
				continue
			}
			name := b.c.Names[0][1:]
			phase := float64(len(b.c.Names[0]))
			cpu := b.baseCPU * (0.6 + 0.4*math.Sin(sec/7+phase) + 0.15)
			mem := b.baseMem * (0.92 + 0.08*math.Sin(sec/30+phase))
			if t.After(b.startedAt) {
				mem += b.leakMBh * t.Sub(b.startedAt).Hours()
			}
			if b.limitMB > 0 {
				mem = math.Min(mem, b.limitMB*0.97)
			}
			pts[name] = store.Sample{CPU: cpu, Mem: uint64(mem * 1024 * 1024)}
		}
		batches = append(batches, struct {
			t   time.Time
			pts map[string]store.Sample
		}{t, pts})
	}
	s.mu.Unlock()

	for _, bt := range batches {
		if err := st.AddSamples(ctx, bt.t, bt.pts); err != nil {
			return err
		}
	}
	if err := st.AddEntries(ctx, entries); err != nil {
		return err
	}
	return st.SetMeta(ctx, historyMeta, now.UTC().Format(time.RFC3339))
}
