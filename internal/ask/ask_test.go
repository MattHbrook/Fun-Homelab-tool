package ask

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

var loc = time.FixedZone("X", -6*3600)
var now = time.Date(2026, 12, 24, 14, 0, 0, 0, loc) // a Thursday afternoon

func ago(d time.Duration) time.Time { return now.Add(-d) }

func world() World {
	gb := uint64(1 << 30)
	return World{
		Now: now, Loc: loc,
		Fish: []tank.Fish{
			{Key: "plex", Name: "plex", Nickname: "Plex the Wise", State: "running", Condition: "thriving", CPU: 12, MemBytes: gb, StartedAt: ago(72 * time.Hour), FirstSeen: ago(400 * 24 * time.Hour)},
			{Key: "immich_ml", Name: "immich_ml", Nickname: "Chef Immich", Service: "immich-machine-learning", State: "running", Condition: "busy", CPU: 80, MemBytes: 2 * gb, MemCap: 4 * gb, StartedAt: ago(5 * time.Hour), FirstSeen: ago(30 * 24 * time.Hour)},
			{Key: "tautulli", Name: "tautulli", Nickname: "Tautulli", State: "running", Condition: "thriving", CPU: 0.5, MemBytes: gb / 8, StartedAt: ago(11 * time.Hour), FirstSeen: ago(90 * 24 * time.Hour)},
			{Key: "old-wiki", Name: "old-wiki", Nickname: "Old Wiki", State: "exited", Condition: "ghost", Status: "Exited (1) 2 days ago", FirstSeen: ago(700 * 24 * time.Hour)},
			{Key: "backup", Name: "backup", Nickname: "Backup", State: "exited", Condition: "sleeping", Status: "Exited (0) 3 hours ago", FirstSeen: ago(2 * time.Hour)},
		},
		Journal: []tank.Entry{
			{Time: ago(20 * time.Hour), Key: "plex", Nickname: "Plex", Kind: tank.KindDied, Severity: tank.SevBad, Title: "Plex the Wise went belly-up"}, // 18:00 yesterday
			{Time: time.Date(2026, 12, 24, 3, 10, 0, 0, loc), Key: "tautulli", Kind: tank.KindRestarted, Severity: tank.SevWarn, Title: "Tautulli did a backflip", Detail: "Container restarted"},
			{Time: time.Date(2026, 12, 23, 3, 9, 0, 0, loc), Key: "tautulli", Kind: tank.KindRestarted, Severity: tank.SevWarn, Title: "Tautulli did a backflip"},
			{Time: time.Date(2026, 12, 20, 3, 11, 0, 0, loc), Key: "tautulli", Kind: tank.KindRestarted, Severity: tank.SevWarn, Title: "Tautulli did a backflip"},
			{Time: time.Date(2026, 12, 24, 6, 0, 0, 0, loc), Key: "immich_ml", Kind: tank.KindMolted, Severity: tank.SevGood, Title: "Chef Immich molted into shiny new scales", Detail: "Image updated"},
			{Time: time.Date(2026, 12, 24, 12, 0, 0, 0, loc), Key: "backup", Kind: tank.KindHatched, Severity: tank.SevGood, Title: "Backup hatched"},
			{Time: time.Date(2026, 12, 1, 12, 0, 0, 0, loc), Key: "plex", Kind: tank.KindRestarted, Severity: tank.SevWarn, Title: "Plex did a backflip"}, // weeks ago
		},
		Days: map[string][]store.Day{
			"plex":      {{Day: "2026-12-23", CPUAvg: 30, MemPeak: 3 * gb}, {Day: "2026-12-10", CPUAvg: 90, MemPeak: 9 * gb}},
			"immich_ml": {{Day: "2026-12-23", CPUAvg: 10, MemPeak: 2 * gb}},
		},
		Clinic: []keeper.Diagnosis{
			{Key: "tautulli", Nickname: "Tautulli", Code: "ritual", Severity: "info", Title: "Restarts every night around 03:10"},
			{Key: "immich_ml", Nickname: "Chef Immich", Code: "leak", Severity: "warn", Title: "Slow memory leak", Summary: "Up 14 MB an hour."},
		},
	}
}

func TestIntents(t *testing.T) {
	cases := []struct {
		q, intent, text string
		fish            []string
	}{
		{"", IntentHelp, "plain words", nil},
		{"What happened last night?", IntentEvents, "Last night the tank logged two events, none of them trouble.", []string{"tautulli", "immich_ml"}},
		{"what happened yesterday", IntentEvents, "one of them trouble: Plex the Wise went belly-up at 18:00", nil},
		{"Who restarted the most this week?", IntentIncidents, "Tautulli had the most trouble this week: 3 times.", []string{"tautulli", "plex"}},
		{"how many times did tautulli restart today", IntentIncidents, "Tautulli had trouble once today, most recently today at 03:10.", []string{"tautulli"}},
		{"Who's using the most memory?", IntentMemory, "Chef Immich is the hungriest right now, using 2.0 GB of its 4.0 GB limit.", nil},
		{"who ate the most ram yesterday", IntentMemory, "Plex the Wise ate the most yesterday, peaking at 3.0 GB.", nil},
		{"who used the most memory this month", IntentMemory, "peaking at 9.0 GB", nil},
		{"who's busiest?", IntentCPU, "Chef Immich is the busiest right now, using 80% of a core.", nil},
		{"is anyone down?", IntentCondition, "Two creatures are not running: one stopped after an error and one stopped cleanly.", []string{"old-wiki", "backup"}},
		{"anyone sick", IntentCondition, "Nobody is sick", nil},
		{"Is anything wrong?", IntentClinic, "Dr. Tidepool has two open notes. The worst: Chef Immich, slow memory leak.", []string{"immich_ml", "tautulli", "old-wiki"}},
		{"what updated this week", IntentUpdates, "One creature got a new image this week.", []string{"immich_ml"}},
		{"anything new?", IntentArrivals, "This week: one arrival, one update.", nil},
		{"who has been here longest", IntentAge, "Old Wiki has been in the tank the longest", nil},
		{"who's the newest", IntentAge, "Backup is the newest, here for 2 hours.", nil},
		{"who has the longest uptime", IntentAge, "Plex the Wise has been up the longest: 3 days without a break.", nil},
		{"how many containers are there", IntentCount, "There are five creatures in the tank, 3 running.", nil},
		{"is plex ok?", IntentStatus, "Plex the Wise is thriving: up 3 days, using 12% of a core and 1.0 GB. Dr. Tidepool has no notes. It had one incident this week.", []string{"plex"}},
		{"How's the immich machine learning one doing", IntentStatus, "Chef Immich is busy", []string{"immich_ml"}},
		{"tell me about Old Wiki", IntentStatus, "Old Wiki is ghost (exited (1) 2 days ago).", nil},
		{"when did tautulli last restart?", IntentLast, "Tautulli last restarted today, at 03:10. Container restarted.", nil},
		{"when was plex last updated", IntentLast, "Plex the Wise hasn't got a new image in the last month", nil},
		{"what's the weather like", IntentUnknown, "I didn't catch that", nil},
	}
	for _, c := range cases {
		a := Ask(c.q, world())
		if a.Intent != c.intent || !strings.Contains(a.Text, c.text) {
			t.Errorf("%q: %s %q\n   want %s %q", c.q, a.Intent, a.Text, c.intent, c.text)
		}
		if c.fish != nil && strings.Join(a.Fish, ",") != strings.Join(c.fish, ",") {
			t.Errorf("%q: fish %v, want %v", c.q, a.Fish, c.fish)
		}
	}
}

func TestPeriods(t *testing.T) {
	// Asked at 02:00, "last night" is the night so far.
	early := time.Date(2026, 12, 24, 2, 0, 0, 0, loc)
	p := parsePeriod(" what happened last night ", early)
	if !p.from.Equal(time.Date(2026, 12, 23, 20, 0, 0, 0, loc)) || !p.to.Equal(early) {
		t.Errorf("night: %v – %v", p.from, p.to)
	}
	p = parsePeriod(" in the last 3 days ", now)
	if !p.from.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, loc)) || !p.days {
		t.Errorf("3 days: %v", p.from)
	}
	if p := parsePeriod(" who is up ", now); p.set {
		t.Errorf("no period named: %+v", p)
	}
}

func TestQuietAndLimits(t *testing.T) {
	w := world()
	w.Journal, w.Clinic = nil, nil
	if a := Ask("what happened today", w); a.Text != "Nothing happened today. A quiet reef." {
		t.Errorf("quiet: %q", a.Text)
	}
	if a := Ask("who restarted the most", w); !strings.HasPrefix(a.Text, "Nobody restarted") {
		t.Errorf("no incidents: %q", a.Text)
	}
	for i := 0; i < 40; i++ {
		w.Journal = append(w.Journal, tank.Entry{Time: ago(time.Duration(i) * time.Minute), Key: "plex", Kind: tank.KindWoke, Severity: tank.SevGood, Title: "woke"})
	}
	w.Journal = append(w.Journal, tank.Entry{Time: ago(39 * time.Minute), Key: "plex", Kind: tank.KindDied, Severity: tank.SevBad, Title: "died"})
	a := Ask("what happened today", w)
	if len(a.Lines) != MaxLines || a.Lines[0].Text != "died" {
		t.Errorf("lines: %d, first %+v", len(a.Lines), a.Lines[0])
	}
	if a := Ask(strings.Repeat("plex ", 100), w); len(a.Question) != MaxQuestion {
		t.Errorf("question not capped: %d", len(a.Question))
	}
	// A container called "who" doesn't hijack every question.
	w.Fish = append(w.Fish, tank.Fish{Key: "who", Name: "who", Nickname: "Who", State: "running"})
	if a := Ask("who is using the most memory", w); a.Intent != IntentMemory {
		t.Errorf("stop word matched a creature: %s", a.Intent)
	}
}

func TestEveryoneUp(t *testing.T) {
	w := world()
	w.Fish = w.Fish[:3]
	if a := Ask("is anyone down", w); a.Text != "Everyone is up: all three creatures are running." {
		t.Errorf("%q", a.Text)
	}
}

func TestSpan(t *testing.T) {
	day := 24 * time.Hour
	for d, want := range map[time.Duration]string{90 * time.Minute: "an hour", 3 * day: "3 days", 100 * day: "3 months", 366 * day: "a year", 460 * day: "a year and three months", 800 * day: "2 years"} {
		if got := span(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

func TestHistoryWindowAndRunes(t *testing.T) {
	w := world()
	w.Since = now.AddDate(0, 0, -31)
	if a := Ask("who restarted the most ever", w); !strings.Contains(a.Text, "in the last month") {
		t.Errorf("ever: %q", a.Text)
	}
	q := strings.Repeat("é", 250)
	if a := Ask(q, w); len([]rune(a.Question)) != MaxQuestion || !utf8.ValidString(a.Question) {
		t.Errorf("rune cap: %d runes, valid %v", len([]rune(a.Question)), utf8.ValidString(a.Question))
	}
}

// Questions asked of the real tank that came back wrong in v3.0.0.
func TestRealTankQuestions(t *testing.T) {
	mb := uint64(1 << 20)
	w := World{Now: now, Loc: loc, Fish: []tank.Fish{
		{Key: "homeassistant", Name: "homeassistant", Nickname: "Homeassistant the Helper", Project: "homeassistant", State: "running", Condition: "thriving", MemBytes: 756 * mb, MemCap: 2048 * mb},
		{Key: "immich_server", Name: "immich_server", Nickname: "Immich Server the Bubbly", Project: "immich", State: "running", Condition: "thriving", CPU: 1, MemBytes: 498 * mb, MemCap: 3072 * mb},
		{Key: "immich_postgres", Name: "immich_postgres", Nickname: "Immich Postgres", Project: "immich", State: "running", Condition: "thriving", CPU: 0.5, MemBytes: 221 * mb, MemCap: 1024 * mb},
		{Key: "immich_machine_learning", Name: "immich_machine_learning", Nickname: "Chef Immich Machine Learning", Project: "immich", State: "running", Condition: "thriving", MemBytes: 44 * mb, MemCap: 1500 * mb},
		{Key: "netdata", Name: "netdata", Nickname: "Netdata the Noisy", Project: "docker-monitoring", State: "running", Condition: "thriving", MemBytes: 327 * mb, MemCap: 400 * mb},
		{Key: "plex", Name: "plex", Nickname: "Plex the Entertainer", Project: "plex-server", State: "running", Condition: "thriving", MemBytes: 913 * mb},
		{Key: "uptime-kuma", Name: "uptime-kuma", Nickname: "Uptime Kuma the Snacky", Project: "docker-monitoring", State: "running", Condition: "thriving", MemBytes: 135 * mb},
	}}
	cases := []struct{ q, intent, text, first string }{
		{"is home assistant ok?", IntentStatus, "Homeassistant the Helper is thriving", "homeassistant"},
		{"how much memory is immich using", IntentStatus, "Immich is three creatures, 3 running, all of them fine. Together they use 1.5% of a core and 763 MB.", "immich_server"},
		{"why is immich sick?", IntentStatus, "Immich is three creatures", "immich_server"},
		{"how is immich server", IntentStatus, "Immich Server the Bubbly is thriving", "immich_server"},
		{"what's near its memory limit", IntentMemory, "Netdata the Noisy is closest to its limit: 327 MB of 400 MB (82%).", "netdata"},
		{"which containers have no memory limit", IntentMemory, "Two creatures have no memory limit", "plex"},
		{"how is the nas?", IntentClinic, "All seven creatures are running, using 2.8 GB between them. All good.", ""},
		{"how is uptimekuma", IntentStatus, "Uptime Kuma the Snacky", "uptime-kuma"},
	}
	for _, c := range cases {
		a := Ask(c.q, w)
		if a.Intent != c.intent || !strings.Contains(a.Text, c.text) {
			t.Errorf("%q: [%s] %s\n  want [%s] containing %q", c.q, a.Intent, a.Text, c.intent, c.text)
			continue
		}
		if c.first != "" && (len(a.Fish) == 0 || a.Fish[0] != c.first) {
			t.Errorf("%q: fish %v, want %s first", c.q, a.Fish, c.first)
		}
	}
}

// A project named like one of its containers asks about that container.
func TestProjectNamedLikeItsContainer(t *testing.T) {
	w := World{Now: now, Loc: loc, Fish: []tank.Fish{
		{Key: "jellyfin", Name: "jellyfin", Nickname: "Jellyfin the Glowing", Project: "jellyfin", State: "running", Condition: "thriving"},
		{Key: "jellyfin-vue", Name: "jellyfin-vue", Nickname: "Jellyfin Vue", Project: "jellyfin", State: "running", Condition: "thriving"},
	}}
	a := Ask("how is jellyfin?", w)
	if a.Intent != IntentStatus || !strings.Contains(a.Text, "Jellyfin the Glowing is thriving") || len(a.Fish) != 1 {
		t.Fatalf("[%s] %s %v", a.Intent, a.Text, a.Fish)
	}
	// "host" is not the NAS: it falls through to the usual suggestions.
	if a := Ask("which host is jellyfin on", w); a.Intent == IntentClinic && strings.Contains(a.Text, "creatures are running") {
		t.Fatalf("host question gave the overview: %s", a.Text)
	}
}
