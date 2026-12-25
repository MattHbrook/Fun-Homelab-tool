package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/tank"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "nested", "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestFishRoundTripKeepsNickname(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	rec := FishRecord{
		Memory: tank.Memory{Key: "plex", ID: "abc", ImageID: "img", Image: "plex:latest", State: "running",
			Health: "healthy", ExitCode: 0, StartedAt: t0, Nickname: "Sir Plex", Species: "angelfish"},
		FirstSeen: t0, LastSeen: t0, Restarts: 2, Molts: 1,
	}
	if err := s.SaveFish(ctx, []FishRecord{rec}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNickname(ctx, "plex", "Bubbles"); err != nil {
		t.Fatal(err)
	}
	// A later save must not wipe the user's nickname.
	rec.Restarts = 3
	rec.Memory.Gone = true
	if err := s.SaveFish(ctx, []FishRecord{rec}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadFish(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := got["plex"]
	if r.Nickname != "Bubbles" || r.Restarts != 3 || r.Molts != 1 || !r.Memory.Gone {
		t.Errorf("unexpected record: %+v", r)
	}
	if !r.Memory.StartedAt.Equal(t0) || !r.FirstSeen.Equal(t0) {
		t.Errorf("times not preserved: %v %v", r.Memory.StartedAt, r.FirstSeen)
	}
	if err := s.SetNickname(ctx, "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestJournalPagingAndFilters(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	base := time.Now().Add(-2 * time.Hour)
	var es []tank.Entry
	for i := 0; i < 10; i++ {
		sev := tank.SevInfo
		if i%3 == 0 {
			sev = tank.SevBad
		}
		key := "a"
		if i%2 == 0 {
			key = "b"
		}
		es = append(es, tank.Entry{Time: base.Add(time.Duration(i) * 10 * time.Minute), Key: key,
			Nickname: key, Kind: "k", Severity: sev, Title: "t"})
	}
	if err := s.AddEntries(ctx, es); err != nil {
		t.Fatal(err)
	}
	if es[9].ID == 0 {
		t.Fatal("ids should be filled in")
	}
	page1, _ := s.Journal(ctx, JournalQuery{Limit: 4})
	if len(page1) != 4 || page1[0].ID != es[9].ID {
		t.Fatalf("newest first expected: %+v", page1)
	}
	page2, _ := s.Journal(ctx, JournalQuery{Limit: 4, BeforeID: page1[3].ID})
	if len(page2) != 4 || page2[0].ID != page1[3].ID-1 {
		t.Fatalf("paging broken: %+v", page2)
	}
	onlyA, _ := s.Journal(ctx, JournalQuery{Key: "a"})
	if len(onlyA) != 5 {
		t.Errorf("key filter: %d", len(onlyA))
	}
	bad, _ := s.Journal(ctx, JournalQuery{Severity: tank.SevBad})
	if len(bad) != 4 {
		t.Errorf("severity filter: %d", len(bad))
	}
	n, _ := s.CountSince(ctx, tank.SevBad, base.Add(25*time.Minute))
	if n != 3 { // i = 3, 6, 9
		t.Errorf("CountSince = %d", n)
	}
	// Prune at a fixed instant: the cutoff is base+60min, so the entry at
	// exactly +60min survives (the cutoff is exclusive) along with +70..+90.
	if err := s.Prune(ctx, base.Add(2*time.Hour), time.Hour, time.Hour); err != nil {
		t.Fatal(err)
	}
	left, _ := s.Journal(ctx, JournalQuery{})
	if len(left) != 4 {
		t.Errorf("prune left %d entries, want 4", len(left))
	}
}

func TestSamplesBucketToMinute(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	t0 := time.Now().Truncate(time.Minute).Add(-10 * time.Minute)
	_ = s.AddSamples(ctx, t0.Add(5*time.Second), map[string]Sample{"plex": {CPU: 1, Mem: 100}})
	_ = s.AddSamples(ctx, t0.Add(40*time.Second), map[string]Sample{"plex": {CPU: 2, Mem: 200}})
	_ = s.AddSamples(ctx, t0.Add(70*time.Second), map[string]Sample{"plex": {CPU: 3, Mem: 300}, "x": {CPU: 9}})
	pts, err := s.Samples(ctx, "plex", t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].CPU != 2 || pts[1].Mem != 300 {
		t.Errorf("unexpected samples: %+v", pts)
	}
	if err := s.Prune(ctx, t0.Add(90*time.Second), time.Minute, time.Hour); err != nil {
		t.Fatal(err)
	}
	pts, _ = s.Samples(ctx, "plex", time.Time{})
	if len(pts) != 1 {
		t.Errorf("prune should keep only the newest minute, got %d", len(pts))
	}
}

func TestMeta(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if v, err := s.Meta(ctx, "missing"); err != nil || v != "" {
		t.Errorf("missing meta: %q %v", v, err)
	}
	_ = s.SetMeta(ctx, "k", "1")
	_ = s.SetMeta(ctx, "k", "2")
	if v, _ := s.Meta(ctx, "k"); v != "2" {
		t.Errorf("meta = %q", v)
	}
}

func TestBuckets(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	base := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 20; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		if err := s.AddSamples(ctx, ts, map[string]Sample{"a": {CPU: float64(i), Mem: uint64(100 + i)}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Buckets(ctx, base, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	b := got["a"]
	if len(b) != 2 {
		t.Fatalf("buckets: %+v", b)
	}
	// CPU is the average, memory the peak, stamped at the bucket's end.
	if b[0].CPU != 4.5 || b[0].Mem != 109 || !b[0].Time.Equal(base.Add(10*time.Minute)) {
		t.Errorf("first bucket: %+v", b[0])
	}
	if b[1].Mem != 119 {
		t.Errorf("second bucket: %+v", b[1])
	}
}

func TestDiagnosesAndMood(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	since := time.Now().Add(-time.Hour).Truncate(time.Millisecond).UTC()
	if err := s.ReplaceDiagnoses(ctx, []StoredDiagnosis{{Key: "a", Code: "oom", Since: since, Body: []byte(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceDiagnoses(ctx, []StoredDiagnosis{{Key: "b", Code: "leak", Since: since, Body: []byte(`{"x":1}`)}}); err != nil {
		t.Fatal(err)
	}
	ds, err := s.LoadDiagnoses(ctx)
	if err != nil || len(ds) != 1 || ds[0].Key != "b" || !ds[0].Since.Equal(since) || string(ds[0].Body) != `{"x":1}` {
		t.Fatalf("replace: %+v %v", ds, err)
	}
	// A doctor's note is bad news about a creature, not another bad event:
	// it mustn't cloud the water a second time.
	err = s.AddEntries(ctx, []tank.Entry{
		{Time: time.Now(), Key: "b", Kind: "diagnosed", Severity: tank.SevBad},
		{Time: time.Now(), Key: "b", Kind: "died", Severity: tank.SevBad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountSince(ctx, tank.SevBad, since); n != 1 {
		t.Errorf("counted %d bad entries, want 1", n)
	}
}

func TestRollupDay(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	loc := time.FixedZone("X", -6*3600)
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, loc)
	// Two hours at night at 40%, two in the afternoon at 10%, one sample the day before.
	for m := 0; m < 120; m++ {
		s.AddSamples(ctx, day.Add(2*time.Hour+time.Duration(m)*time.Minute), map[string]Sample{"a": {CPU: 40, Mem: 100}})
		s.AddSamples(ctx, day.Add(14*time.Hour+time.Duration(m)*time.Minute), map[string]Sample{"a": {CPU: 10, Mem: 300}})
	}
	s.AddSamples(ctx, day.Add(-time.Minute), map[string]Sample{"a": {CPU: 99, Mem: 9999}})
	s.AddEntries(ctx, []tank.Entry{
		{Time: day.Add(3 * time.Hour), Key: "a", Kind: tank.KindRestarted, Severity: tank.SevWarn},
		{Time: day.Add(4 * time.Hour), Key: "b", Kind: tank.KindDied, Severity: tank.SevBad},
		{Time: day.Add(5 * time.Hour), Key: "a", Kind: tank.KindMolted, Severity: tank.SevGood},
	})
	if err := s.RollupDay(ctx, day.Add(13*time.Hour), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := s.Days(ctx, "", "2026-03-01")
	if err != nil {
		t.Fatal(err)
	}
	a := got["a"]
	if len(a) != 1 {
		t.Fatalf("days: %+v", got)
	}
	d := a[0]
	if d.Day != "2026-03-02" || d.CPUAvg != 25 || d.CPUPeak != 40 || d.CPUNight != 40 || d.CPUDay != 10 ||
		d.MemPeak != 300 || d.MemAvg != 200 || d.UpMin != 240 || d.Incidents != 1 {
		t.Errorf("rollup: %+v", d)
	}
	if b := got["b"]; len(b) != 1 || b[0].Incidents != 1 || b[0].UpMin != 0 {
		t.Errorf("incidents only: %+v", b)
	}
	// Idempotent, and slow sampling counts more minutes per sample.
	if err := s.RollupDay(ctx, day, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Days(ctx, "a", "2026-03-01")
	if len(got["a"]) != 1 || got["a"][0].UpMin != 1200 {
		t.Errorf("rerun: %+v", got["a"])
	}
}

func TestRollupKeepsStatsForIncidentOnlyDays(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	s.PutDays(ctx, []Day{{Key: "a", Day: "2026-03-02", CPUAvg: 5, CPUPeak: 9, MemPeak: 100, UpMin: 1440}})
	s.AddEntries(ctx, []tank.Entry{{Time: day.Add(time.Hour), Key: "a", Kind: tank.KindDied, Severity: tank.SevBad}})
	if err := s.RollupDay(ctx, day, time.Minute); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Days(ctx, "a", "2026-03-01")
	if d := got["a"]; len(d) != 1 || d[0].CPUAvg != 5 || d[0].UpMin != 1440 || d[0].Incidents != 1 {
		t.Errorf("clobbered: %+v", d)
	}
}

func TestRollupAcrossDST(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 2026-03-08 is 23 hours long in Chicago; sample every minute of it.
	start := time.Date(2026, 3, 8, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	n := 0
	for t := start; t.Before(end); t = t.Add(time.Minute) {
		s.AddSamples(ctx, t, map[string]Sample{"a": {CPU: 1, Mem: 1}})
		n++
	}
	if n != 23*60 {
		t.Fatalf("setup: %d minutes", n)
	}
	if err := s.RollupDay(ctx, start.Add(12*time.Hour), time.Minute); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Days(ctx, "a", "2026-03-01")
	if len(got["a"]) != 1 || got["a"][0].UpMin != 23*60 || got["a"][0].Day != "2026-03-08" {
		t.Errorf("dst day: %+v", got["a"])
	}
	// Daytime is 09:00–18:00 on the wall clock, even on a short day.
	s.AddSamples(ctx, time.Date(2026, 3, 8, 8, 30, 0, 0, loc), map[string]Sample{"a": {CPU: 500, Mem: 1}})
	s.RollupDay(ctx, start, time.Minute)
	got, _ = s.Days(ctx, "a", "2026-03-01")
	if got["a"][0].CPUDay != 1 {
		t.Errorf("08:30 counted as daytime: %v", got["a"][0].CPUDay)
	}
}

func TestPruneDailyAndMarkers(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s.PutDays(ctx, []Day{{Key: "a", Day: "2025-05-01"}, {Key: "a", Day: "2026-05-01"}})
	s.SetMeta(ctx, "birthday:a:2026-05-01", "1")
	s.SetMeta(ctx, "birthday:a:2026-06-01", "1")
	s.SetMeta(ctx, "keep", "1")
	if err := s.Prune(ctx, now, time.Hour, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Days(ctx, "a", "2000-01-01")
	if len(got["a"]) != 1 || got["a"][0].Day != "2026-05-01" {
		t.Errorf("daily after prune: %+v", got["a"])
	}
	if v, _ := s.Meta(ctx, "birthday:a:2026-05-01"); v != "" {
		t.Error("old marker kept")
	}
	if v, _ := s.Meta(ctx, "birthday:a:2026-06-01"); v == "" {
		t.Error("today's marker pruned")
	}
	if v, _ := s.Meta(ctx, "keep"); v == "" {
		t.Error("other meta pruned")
	}
}

func TestMoodsAndJournalBetween(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	base := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	for i, sc := range []int{90, 80, 70} {
		if err := s.AddMood(ctx, base.Add(time.Duration(i)*time.Hour), sc); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := s.Moods(ctx, base, base.Add(2*time.Hour))
	if err != nil || len(ms) != 2 || ms[0].Score != 90 || ms[1].Score != 80 {
		t.Fatalf("moods: %+v %v", ms, err)
	}
	if first, _ := s.FirstEntry(ctx); !first.IsZero() {
		t.Errorf("empty journal has a first entry: %v", first)
	}
	s.AddEntries(ctx, []tank.Entry{
		{Time: base.Add(-time.Minute), Key: "a", Kind: "x"},
		{Time: base.Add(time.Hour), Key: "b", Kind: "y"},
		{Time: base.Add(25 * time.Hour), Key: "c", Kind: "z"},
	})
	es, err := s.JournalBetween(ctx, base, base.Add(24*time.Hour), 10)
	if err != nil || len(es) != 1 || es[0].Key != "b" {
		t.Errorf("between: %+v %v", es, err)
	}
	if first, _ := s.FirstEntry(ctx); !first.Equal(base.Add(-time.Minute)) {
		t.Errorf("first: %v", first)
	}
}

func TestRollupRecordsWatchedMinutes(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	// Tidepool starts at 23:00 and watches two creatures for the last hour.
	for m := 0; m < 60; m++ {
		at := day.Add(23*time.Hour + time.Duration(m)*time.Minute)
		s.AddSamples(ctx, at, map[string]Sample{"a": {CPU: 1}, "b": {CPU: 1}})
	}
	if err := s.RollupDay(ctx, day, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	w, err := s.Watched(ctx, "2026-03-01")
	if err != nil || w["2026-03-02"] != 60 {
		t.Fatalf("watched = %v, %v", w, err)
	}

	// A day rolled up before the watched table existed falls back to the
	// longest any creature was up.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO daily VALUES
		('a','2026-02-20',1,1,1,1,1,1,300,0), ('b','2026-02-20',1,1,1,1,1,1,420,0)`); err != nil {
		t.Fatal(err)
	}
	w, err = s.Watched(ctx, "2026-02-01")
	if err != nil || w["2026-02-20"] != 420 || w["2026-03-02"] != 60 {
		t.Fatalf("watched with old days = %v, %v", w, err)
	}
}
