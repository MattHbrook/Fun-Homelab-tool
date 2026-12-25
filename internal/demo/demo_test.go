package demo

import (
	"context"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/tank"
)

func TestDemoBehavesLikeADaemon(t *testing.T) {
	ctx := context.Background()
	s := New(42, time.Second)
	list, err := s.List(ctx)
	if err != nil || len(list) != len(homelab) {
		t.Fatalf("list: %d %v", len(list), err)
	}
	species := map[string]bool{}
	for _, c := range list {
		species[tank.ClassifySpecies(c.Name(), c.Image, c.Labels)] = true
		in, err := s.Inspect(ctx, c.ID)
		if err != nil || in.ID != c.ID {
			t.Fatalf("inspect %s: %v", c.Name(), err)
		}
	}
	if len(species) < 7 {
		t.Errorf("the demo should show off most species, got %v", species)
	}
	// Two stats samples give a sensible CPU%.
	id := list[0].ID
	t0 := time.Now()
	s.clock = func() time.Time { return t0 }
	a, _ := s.Stats(ctx, id)
	s.clock = func() time.Time { return t0.Add(10 * time.Second) }
	b, err := s.Stats(ctx, id)
	s.clock = time.Now
	if err != nil {
		t.Fatal(err)
	}
	cpu := tank.CPUPercent(a.CPUStats.CPUUsage.TotalUsage, a.CPUStats.SystemUsage,
		b.CPUStats.CPUUsage.TotalUsage, b.CPUStats.SystemUsage, b.CPUStats.OnlineCPUs)
	if cpu <= 0 || cpu > 400 {
		t.Errorf("demo cpu = %v", cpu)
	}
	if b.MemoryUsed() == 0 {
		t.Error("demo memory should be non-zero")
	}
	// Run the story for a while: something must happen.
	for i := 0; i < 400; i++ {
		s.step()
	}
	if len(s.events) == 0 {
		t.Error("the demo story should emit events")
	}
}

func TestDemoIDsAreStableAcrossRuns(t *testing.T) {
	a, _ := New(1, time.Second).List(context.Background())
	b, _ := New(2, time.Second).List(context.Background())
	for i := range a {
		if a[i].ID != b[i].ID || a[i].ImageID != b[i].ImageID {
			t.Fatalf("%s: IDs differ between runs", a[i].Name())
		}
	}
}
