package demo

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// ages are how long some creatures have lived in the pretend tank, picked
// so the demo has a birthday, a hundred-day party, a one-week-old, an old
// soul and a newcomer. Everyone else gets a stable age from their name.
var ages = map[string]func(now time.Time) time.Time{
	"plex":           func(n time.Time) time.Time { return n.AddDate(-1, 0, 0) },
	"pihole":         func(n time.Time) time.Time { return n.AddDate(0, 0, -100) },
	"dozzle":         func(n time.Time) time.Time { return n.AddDate(0, 0, -7) },
	"old-wiki":       func(n time.Time) time.Time { return n.AddDate(-2, 0, -40) },
	"homeassistant":  func(n time.Time) time.Time { return n.AddDate(-1, -3, -12) },
	"govee2mqtt":     func(n time.Time) time.Time { return n.Add(-26 * time.Hour) },
	"nightly-backup": func(n time.Time) time.Time { return n.AddDate(0, -8, -3) },
}

// FirstSeen backdates a creature the engine meets for the first time.
func (s *Source) FirstSeen(name string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.firstSeenLocked(name)
}

// firstSeenLocked is FirstSeen for callers holding s.mu.
func (s *Source) firstSeenLocked(name string) time.Time {
	if f, ok := ages[name]; ok {
		return f(s.born)
	}
	for _, b := range s.boxes {
		if b.c.Names[0][1:] != name {
			continue
		}
		h := fnv.New32a()
		h.Write([]byte(name))
		d := 12 + int(h.Sum32()%320)
		switch d { // no accidental parties
		case 30, 100, 200:
			d++
		}
		return s.born.AddDate(0, 0, -d).Add(-time.Duration(h.Sum32()%600) * time.Minute)
	}
	return time.Time{}
}

// nightOwls do their heavy lifting after midnight; officeHours in the day.
var (
	nightOwls   = map[string]bool{"immich_machine_learning": true, "qbittorrent": true, "sonarr": true, "radarr": true}
	officeHours = map[string]bool{"audiobookshelf": true, "recipes": true, "jellyfin": true}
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
	if err := st.PutDays(ctx, s.pastDays(now)); err != nil {
		return err
	}
	// Water clarity: mostly clear, clouding over when Music Assistant fell
	// over after its update and around the nightly restarts.
	trouble := []time.Time{}
	for _, e := range entries {
		if e.Severity == tank.SevBad || e.Severity == tank.SevWarn {
			trouble = append(trouble, e.Time)
		}
	}
	for t := now.Add(-36 * time.Hour).Truncate(5 * time.Minute); t.Before(now); t = t.Add(5 * time.Minute) {
		score := 92 + 3*math.Sin(float64(t.Unix())/5400)
		for _, tt := range trouble {
			if d := t.Sub(tt); d >= 0 && d < time.Hour {
				score -= 18 * (1 - d.Hours())
			}
		}
		if err := st.AddMood(ctx, t, int(score)); err != nil {
			return err
		}
	}
	return st.SetMeta(ctx, historyMeta, now.UTC().Format(time.RFC3339))
}

// pastDays makes daily summaries for the month before yesterday (yesterday
// and today are rolled up from the backfilled samples).
func (s *Source) pastDays(now time.Time) []store.Day {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Day
	for _, b := range s.boxes {
		name := b.c.Names[0][1:]
		if b.baseMem == 0 {
			continue // never runs
		}
		first := s.firstSeenLocked(name)
		h := fnv.New32a()
		h.Write([]byte(name))
		seed := h.Sum32()
		for back := 31; back >= 2; back-- {
			day := now.AddDate(0, 0, -back)
			if !first.IsZero() && day.Before(first) {
				continue
			}
			wob := 0.85 + 0.3*float64((seed>>uint(back%24))&7)/7
			cpu := b.baseCPU * 0.75 * wob
			night, daytime := cpu*0.8, cpu*1.1
			switch {
			case nightOwls[name]:
				night, daytime = cpu*2.6, cpu*0.5
			case officeHours[name]:
				night, daytime = cpu*0.2, cpu*2.2
			}
			mem := b.baseMem * (0.95 + 0.05*wob)
			if b.leakMBh > 0 {
				mem = b.baseMem + b.leakMBh*float64((back%5)*24) // restarted every few days
			}
			if b.limitMB > 0 {
				mem = math.Min(mem, b.limitMB*0.97/1.12)
			}
			d := store.Day{
				Key: name, Day: day.Format(store.DayFormat),
				CPUAvg: cpu, CPUPeak: cpu * 3.2, CPUNight: night, CPUDay: daytime,
				MemAvg: uint64(mem * (1 << 20)), MemPeak: uint64(mem * 1.12 * (1 << 20)), UpMin: 1440,
			}
			switch {
			case name == "uptime-kuma" && back%9 == 0, name == "gluetun" && back%6 == 0:
				d.Incidents = 1
			case name == "qbittorrent" && back%4 == 0:
				d.Incidents, d.UpMin = 2, 1380
			case name == "tautulli":
				d.Incidents = 1 // the nightly restart
			}
			out = append(out, d)
		}
	}
	return out
}
