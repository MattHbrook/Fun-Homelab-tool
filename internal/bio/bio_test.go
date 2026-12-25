package bio

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

var now = time.Date(2026, 6, 15, 14, 0, 0, 0, time.UTC)

func days(n int, fill func(i int, d *store.Day)) []store.Day {
	var out []store.Day
	for i := n - 1; i >= 0; i-- {
		d := store.Day{Day: now.AddDate(0, 0, -i).Format(store.DayFormat), UpMin: 1440, CPUAvg: 3, CPUNight: 3, CPUDay: 3, MemAvg: 200 << 20, MemPeak: 250 << 20}
		if fill != nil {
			fill(i, &d)
		}
		out = append(out, d)
	}
	return out
}

func names(ts []Trait) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.Name)
	}
	return strings.Join(s, ",")
}

func TestTraits(t *testing.T) {
	w := World{Now: now, Loc: time.UTC, Heaviest: "plex"}
	run := tank.Fish{Key: "x", State: "running", FirstSeen: now.AddDate(0, -2, 0)}

	if got := names(Traits(run, days(20, nil), nil, w)); got != "Rock solid" {
		t.Errorf("steady: %s", got)
	}
	trouble := days(20, func(i int, d *store.Day) {
		if i < 6 {
			d.Incidents = 1
		}
	})
	if got := names(Traits(run, trouble, nil, w)); got != "Escape artist" {
		t.Errorf("trouble: %s", got)
	}
	owl := days(5, func(_ int, d *store.Day) { d.CPUNight, d.CPUDay = 12, 2 })
	if got := names(Traits(run, owl, nil, w)); got != "Night owl" {
		t.Errorf("owl: %s", got)
	}
	office := days(5, func(_ int, d *store.Day) { d.CPUNight, d.CPUDay = 0.5, 6 })
	if got := names(Traits(run, office, nil, w)); got != "Nine-to-fiver" {
		t.Errorf("office: %s", got)
	}
	plex := run
	plex.Key = "plex"
	heavy := days(5, func(_ int, d *store.Day) { d.MemAvg = 2 << 30; d.CPUAvg = 30 })
	if got := names(Traits(plex, heavy, nil, w)); got != "Glutton,Workhorse" {
		t.Errorf("heavy: %s", got)
	}
	lazy := days(8, func(_ int, d *store.Day) { d.MemAvg = 10 << 20; d.CPUAvg, d.CPUNight, d.CPUDay = 0.1, 0.1, 0.1 })
	if got := names(Traits(run, lazy, nil, w)); got != "Featherweight,Couch potato" {
		t.Errorf("lazy: %s", got)
	}
	var j []tank.Entry
	for i := 0; i < 3; i++ {
		j = append(j, tank.Entry{Kind: tank.KindMolted, Time: now.Add(-time.Duration(i+1) * 72 * time.Hour)})
	}
	old := run
	old.FirstSeen = now.AddDate(-1, 0, -3)
	if got := names(Traits(old, nil, j, w)); got != "Fashionista,Old soul" {
		t.Errorf("old: %s", got)
	}
	young := run
	young.FirstSeen = now.Add(-5 * time.Hour)
	if tr := Traits(young, nil, nil, w); names(tr) != "Newcomer" || !strings.Contains(tr[0].Why, "5 hours") {
		t.Errorf("young: %+v", tr)
	}
	// Never more than MaxTraits.
	busy := days(20, func(i int, d *store.Day) { d.CPUNight, d.CPUDay, d.CPUAvg, d.MemAvg = 40, 5, 30, 2<<30 })
	if tr := Traits(tank.Fish{Key: "plex", State: "running", FirstSeen: old.FirstSeen}, busy, j, w); len(tr) != MaxTraits {
		t.Errorf("capped: %s", names(tr))
	}
}

func TestAnniversary(t *testing.T) {
	loc := time.FixedZone("X", -6*3600)
	cases := []struct {
		first time.Time
		want  string
	}{
		{now, ""},
		{now.AddDate(0, 0, -7), "one week"},
		{now.AddDate(0, 0, -30), "one month"},
		{now.AddDate(0, 0, -100), "100 days"},
		{now.AddDate(-1, 0, 0), "1 year"},
		{now.AddDate(-3, 0, 0), "3 years"},
		{now.AddDate(-1, 0, -1), ""},
		{time.Time{}, ""},
	}
	for _, c := range cases {
		if got := Anniversary(c.first, now, loc); got != c.want {
			t.Errorf("%v: %q, want %q", c.first, got, c.want)
		}
	}
	leapDay := time.Date(2024, 2, 29, 10, 0, 0, 0, time.UTC)
	if got := Anniversary(leapDay, time.Date(2025, 2, 28, 10, 0, 0, 0, time.UTC), time.UTC); got != "1 year" {
		t.Errorf("leap day: %q", got)
	}
	title, detail := Toast("Plex", "1 year")
	if title != "Plex has been in the tank for a year today" || !strings.Contains(detail, "birthday") {
		t.Errorf("toast: %q %q", title, detail)
	}
}

func TestLifetime(t *testing.T) {
	ds := days(4, func(i int, d *store.Day) {
		d.CPUAvg = float64(i) // 3,2,1,0
		d.UpMin = 720
		d.Incidents = 1
	})
	b := Write(tank.Fish{Key: "x"}, ds, nil, World{Now: now, Loc: time.UTC})
	l := b.Lifetime
	if l.Days != 4 || l.Incidents != 4 || l.AvgCPU != 1.5 || math.Abs(l.Uptime-2880.0/5160) > 1e-9 || l.PeakMem != 250<<20 {
		t.Errorf("lifetime: %+v", l)
	}
	if len(b.Days) != 4 || b.Traits == nil {
		t.Errorf("bio: %+v", b)
	}
}

// Seen on the NAS: Plex up for 8 days showed "up 46%" because the day
// Tidepool was installed (watching for 37 minutes) counted as 24 hours.
func TestLifetimeCountsOnlyWatchedTime(t *testing.T) {
	today := now.Format(store.DayFormat)
	yesterday := now.AddDate(0, 0, -1).Format(store.DayFormat)
	ds := []store.Day{{Day: yesterday, UpMin: 37}, {Day: today, UpMin: 600}}
	w := World{Now: now, Loc: time.UTC, Watched: map[string]int{yesterday: 37, today: 600}}
	if u := Write(tank.Fish{Key: "plex"}, ds, nil, w).Lifetime.Uptime; u != 1 {
		t.Errorf("up whenever watched, uptime = %v", u)
	}
	// Down for half of what was watched.
	ds[1].UpMin = 300
	if u := Write(tank.Fish{Key: "plex"}, ds, nil, w).Lifetime.Uptime; math.Abs(u-337.0/637) > 1e-9 {
		t.Errorf("uptime = %v", u)
	}
}
