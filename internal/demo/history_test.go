package demo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
)

func TestBackfill(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	s := New(1, time.Second)
	if err := s.Backfill(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	samples, err := st.Samples(ctx, "immich_machine_learning", now.Add(-40*time.Hour))
	if err != nil || len(samples) < 400 {
		t.Fatalf("samples: %d %v", len(samples), err)
	}
	first, last := samples[0].Mem, samples[len(samples)-1].Mem
	if last <= first+150<<20 {
		t.Errorf("no leak: %d → %d", first>>20, last>>20)
	}
	js, _ := st.JournalSince(ctx, now.Add(-8*24*time.Hour), 100)
	kinds := map[string]int{}
	for _, e := range js {
		kinds[e.Key+":"+e.Kind]++
	}
	if kinds["tautulli:restarted"] < 5 || kinds["music-assistant:molted"] != 1 {
		t.Errorf("journal: %v", kinds)
	}
	days, _ := st.Days(ctx, "", now.AddDate(0, 0, -40).Format(store.DayFormat))
	if len(days["immich_machine_learning"]) < 25 || len(days["dozzle"]) > 8 || len(days["old-wiki"]) != 0 {
		t.Errorf("daily: ml %d, dozzle %d, old-wiki %d", len(days["immich_machine_learning"]), len(days["dozzle"]), len(days["old-wiki"]))
	}
	if fs := s.FirstSeen("plex"); fs.Format("01-02") != now.Format("01-02") || now.Year()-fs.Year() != 1 {
		t.Errorf("plex's birthday: %v", fs)
	}
	if fs := s.FirstSeen("sonarr"); fs.IsZero() || !fs.Before(now.AddDate(0, 0, -11)) {
		t.Errorf("sonarr: %v", fs)
	}
	if !s.FirstSeen("nobody").IsZero() {
		t.Error("a stranger has a past")
	}
	// Once only.
	if err := s.Backfill(ctx, st, now); err != nil {
		t.Fatal(err)
	}
	if js2, _ := st.JournalSince(ctx, now.Add(-8*24*time.Hour), 100); len(js2) != len(js) {
		t.Errorf("backfilled twice: %d → %d", len(js), len(js2))
	}
}
