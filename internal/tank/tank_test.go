package tank

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestClassifySpecies(t *testing.T) {
	cases := []struct {
		name, image string
		labels      map[string]string
		want        string
	}{
		{"plex", "linuxserver/plex:latest", nil, SpeciesAngelfish},
		{"sonarr", "lscr.io/linuxserver/sonarr:latest", nil, SpeciesAngelfish},
		{"immich_server", "ghcr.io/immich-app/immich-server:release", nil, SpeciesAngelfish},
		{"immich_machine_learning", "ghcr.io/immich-app/immich-machine-learning:release", nil, SpeciesSeahorse},
		{"immich_postgres", "ghcr.io/immich-app/postgres:14-vectorchord", nil, SpeciesCrab},
		{"immich_redis", "docker.io/valkey/valkey:9", nil, SpeciesCrab},
		{"cloudflared", "cloudflare/cloudflared:latest", nil, SpeciesJellyfish},
		{"docker-socket-proxy", "tecnativa/docker-socket-proxy", nil, SpeciesJellyfish},
		{"gluetun-proton", "qmcgaw/gluetun:latest", nil, SpeciesJellyfish},
		{"homeassistant", "ghcr.io/home-assistant/home-assistant:stable", nil, SpeciesOctopus},
		{"mosquitto", "eclipse-mosquitto:2.1.4-alpine", nil, SpeciesOctopus},
		{"music-assistant", "ghcr.io/music-assistant/server:latest", nil, SpeciesOctopus},
		{"uptime-kuma", "louislam/uptime-kuma:latest", nil, SpeciesPuffer},
		{"dozzle", "amir20/dozzle:latest", nil, SpeciesPuffer},
		{"syncthing", "syncthing/syncthing", nil, SpeciesTurtle},
		{"my-weird-app", "me/thing:1", nil, SpeciesFish},
		{"my-weird-app", "me/thing:1", map[string]string{"tidepool.species": "Octopus"}, SpeciesOctopus},
		{"plex", "plex", map[string]string{"tidepool.species": "kraken"}, SpeciesAngelfish}, // unknown override ignored
	}
	for _, c := range cases {
		if got := ClassifySpecies(c.name, c.image, c.labels); got != c.want {
			t.Errorf("ClassifySpecies(%q, %q) = %s, want %s", c.name, c.image, got, c.want)
		}
	}
	for _, s := range AllSpecies {
		if Role[s] == "" {
			t.Errorf("species %s has no role", s)
		}
	}
}

func TestHueSchoolsAndOverrides(t *testing.T) {
	a := Hue("immich_server", "immich", nil)
	b := Hue("immich_postgres", "immich", nil)
	d := math.Abs(float64(a - b))
	if d > 180 {
		d = 360 - d
	}
	if d > 40 {
		t.Errorf("same project hues should be within 40°, got %d and %d", a, b)
	}
	if Hue("x", "", map[string]string{"tidepool.hue": "-30"}) != 330 {
		t.Error("hue label override should wrap negatives")
	}
	if Hue("x", "", map[string]string{"tidepool.hue": "725"}) != 5 {
		t.Error("hue label override should wrap > 360")
	}
	for _, n := range []string{"a", "plex", "zzz", "immich"} {
		h := Hue(n, "", nil)
		if h < 0 || h >= 360 {
			t.Errorf("hue out of range: %d", h)
		}
		if h != Hue(n, "", nil) {
			t.Error("hue must be deterministic")
		}
	}
}

func TestNames(t *testing.T) {
	cases := map[string]string{
		"immich_machine_learning": "Immich Machine Learning",
		"fun-homelab-tool-web-1":  "Fun Homelab Tool Web",
		"plex":                    "Plex",
		"1":                       "1",
		"a..b":                    "A B",
	}
	for in, want := range cases {
		if got := PrettyName(in); got != want {
			t.Errorf("PrettyName(%q) = %q, want %q", in, got, want)
		}
	}
	n := Nickname("plex")
	if n != Nickname("plex") || !strings.Contains(n, "Plex") {
		t.Errorf("nickname should be deterministic and contain the name: %q", n)
	}
}

func TestSizeAndSpeed(t *testing.T) {
	if SizeFor(0) != 0.6 {
		t.Errorf("empty container should be the minimum size, got %v", SizeFor(0))
	}
	prev := 0.0
	for _, mb := range []uint64{1, 16, 64, 256, 1024, 2048} {
		s := SizeFor(mb << 20)
		if s < prev {
			t.Errorf("size must grow with memory: %dMB -> %v (prev %v)", mb, s, prev)
		}
		prev = s
	}
	if SizeFor(64<<30) != 2.4 {
		t.Errorf("huge containers should be capped at 2.4, got %v", SizeFor(64<<30))
	}
	if s := SizeFor(32 << 20); s < 0.85 || s > 1.05 {
		t.Errorf("32MB should be about normal size, got %v", s)
	}
	if SpeedFor(0) != 0.4 || SpeedFor(-5) != 0.4 || SpeedFor(math.NaN()) != 0.4 {
		t.Error("idle speed should be 0.4")
	}
	if s := SpeedFor(10000); s > 2.0 || s < 1.99 {
		t.Errorf("speed should saturate near 2.0, got %v", s)
	}
	if SpeedFor(10) >= SpeedFor(50) {
		t.Error("speed must grow with CPU")
	}
}

func TestStatusParsing(t *testing.T) {
	h := map[string]string{
		"Up 3 hours (healthy)":            "healthy",
		"Up 3 hours (unhealthy)":          "unhealthy",
		"Up 5 seconds (health: starting)": "starting",
		"Up 2 days":                       "",
		"Exited (0) 2 minutes ago":        "",
	}
	for in, want := range h {
		if got := HealthFromStatus(in); got != want {
			t.Errorf("HealthFromStatus(%q) = %q, want %q", in, got, want)
		}
	}
	if c, ok := ExitCodeFromStatus("Exited (137) 2 minutes ago"); !ok || c != 137 {
		t.Errorf("exit code 137 expected, got %d %v", c, ok)
	}
	if _, ok := ExitCodeFromStatus("Up 2 hours"); ok {
		t.Error("running container has no exit code")
	}
}

func TestConditionOf(t *testing.T) {
	cases := []struct {
		o    Observation
		want string
	}{
		{Observation{State: "running"}, CondThriving},
		{Observation{State: "running", Health: "healthy"}, CondThriving},
		{Observation{State: "running", Health: "unhealthy"}, CondSick},
		{Observation{State: "running", Health: "starting"}, CondHatching},
		{Observation{State: "running", CPU: 150}, CondBusy},
		{Observation{State: "restarting"}, CondFrantic},
		{Observation{State: "paused"}, CondFrozen},
		{Observation{State: "created"}, CondHatching},
		{Observation{State: "exited", ExitCode: 0}, CondSleeping},
		{Observation{State: "exited", ExitCode: 143}, CondSleeping},
		{Observation{State: "exited", ExitCode: 1}, CondGhost},
		{Observation{State: "exited", ExitCode: 0, OOMKilled: true}, CondGhost},
		{Observation{State: "dead"}, CondGhost},
		{Observation{State: "created", Created: time.Now()}, CondHatching},
		{Observation{State: "created", Created: time.Now().Add(-time.Hour)}, CondSleeping},
		// Judged against when it was seen, not the wall clock.
		{Observation{State: "created", Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Seen: time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)}, CondHatching},
		{Observation{State: "created", Created: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Seen: time.Date(2026, 1, 1, 0, 11, 0, 0, time.UTC)}, CondSleeping},
		{Observation{State: "created"}, CondHatching},
	}
	for _, c := range cases {
		if got := ConditionOf(c.o); got != c.want {
			t.Errorf("ConditionOf(%+v) = %s, want %s", c.o, got, c.want)
		}
	}
}

func TestDeriveStoppedFishDontSwim(t *testing.T) {
	f := Derive(Observation{Name: "x", State: "exited", MemBytes: 1 << 30, CPU: 50}, "", time.Time{}, 0, 0)
	if f.Speed != 0 || f.Size != 0.8 {
		t.Errorf("stopped fish: speed=%v size=%v", f.Speed, f.Size)
	}
	g := Derive(Observation{Name: "x", State: "running", Labels: map[string]string{"tidepool.nickname": "Bubbles"}}, "", time.Time{}, 0, 0)
	if g.Nickname != "Bubbles" {
		t.Errorf("label nickname ignored: %q", g.Nickname)
	}
	h := Derive(Observation{Name: "x", State: "running", Labels: map[string]string{"tidepool.nickname": "Bubbles"}}, "Mine", time.Time{}, 0, 0)
	if h.Nickname != "Mine" {
		t.Errorf("user nickname should beat label: %q", h.Nickname)
	}
}

func TestCPUPercentAndRate(t *testing.T) {
	// 0.5s of CPU over 1s wall on a 4-core box: system delta = 4s.
	got := CPUPercent(1_000_000_000, 10_000_000_000, 1_500_000_000, 14_000_000_000, 4)
	if math.Abs(got-50) > 0.001 {
		t.Errorf("CPUPercent = %v, want 50", got)
	}
	if CPUPercent(10, 10, 5, 20, 4) != 0 {
		t.Error("counter reset should give 0")
	}
	if CPUPercent(0, 10, 5, 10, 4) != 0 {
		t.Error("no system delta should give 0")
	}
	if Rate(100, 1100, 2*time.Second) != 500 {
		t.Error("rate should be 500 B/s")
	}
	if Rate(100, 50, time.Second) != 0 || Rate(0, 10, 0) != 0 {
		t.Error("bad rate inputs should be 0")
	}
}

func namer(o Observation) (string, string) {
	return "Fishy " + o.Name, ClassifySpecies(o.Name, o.Image, o.Labels)
}

func kinds(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Kind)
	}
	return out
}

func TestDiffNarratesChanges(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := t0.Add(time.Hour)
	base := Memory{Key: "plex", ID: "a", ImageID: "img1", State: "running", StartedAt: t0}
	run := Observation{Name: "plex", ID: "a", ImageID: "img1", State: "running", StartedAt: t0}

	type tc struct {
		name string
		prev map[string]Memory
		cur  []Observation
		want []string
	}
	with := func(f func(*Observation)) []Observation { o := run; f(&o); return []Observation{o} }
	withMem := func(f func(*Memory)) map[string]Memory { m := base; f(&m); return map[string]Memory{"plex": m} }
	prev := map[string]Memory{"plex": base}

	cases := []tc{
		{"no change", prev, []Observation{run}, nil},
		{"hatched", map[string]Memory{}, []Observation{run}, []string{KindHatched}},
		{"molted", prev, with(func(o *Observation) { o.ID, o.ImageID = "b", "img2" }), []string{KindMolted}},
		{"reborn", prev, with(func(o *Observation) { o.ID = "b" }), []string{KindReborn}},
		{"reborn but broken", prev, with(func(o *Observation) { o.ID, o.State, o.ExitCode = "b", "exited", 1 }), []string{KindReborn, KindDied}},
		{"nap", prev, with(func(o *Observation) { o.State = "exited" }), []string{KindNapping}},
		{"sigterm nap", prev, with(func(o *Observation) { o.State, o.ExitCode = "exited", 143 }), []string{KindNapping}},
		{"died", prev, with(func(o *Observation) { o.State, o.ExitCode = "exited", 2 }), []string{KindDied}},
		{"overate", prev, with(func(o *Observation) { o.State, o.ExitCode, o.OOMKilled = "exited", 137, true }), []string{KindOverate}},
		{"woke", withMem(func(m *Memory) { m.State = "exited" }), []Observation{run}, []string{KindWoke}},
		{"restarted", prev, with(func(o *Observation) { o.StartedAt = t0.Add(10 * time.Minute) }), []string{KindRestarted}},
		{"sub-second jitter is not a restart", prev, with(func(o *Observation) { o.StartedAt = t0.Add(300 * time.Millisecond) }), nil},
		{"frantic", prev, with(func(o *Observation) { o.State = "restarting" }), []string{KindFrantic}},
		{"frozen", prev, with(func(o *Observation) { o.State = "paused" }), []string{KindFrozen}},
		{"thawed", withMem(func(m *Memory) { m.State = "paused" }), []Observation{run}, []string{KindThawed}},
		{"sick", prev, with(func(o *Observation) { o.Health = "unhealthy" }), []string{KindSick}},
		{"recovered", withMem(func(m *Memory) { m.Health = "unhealthy" }), with(func(o *Observation) { o.Health = "healthy" }), []string{KindRecovered}},
		{"vanished", prev, nil, []string{KindVanished}},
		{"gone stays quiet", withMem(func(m *Memory) { m.Gone = true }), nil, nil},
		{"returned", withMem(func(m *Memory) { m.Gone = true }), []Observation{run}, []string{KindReturned}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Diff(c.prev, c.cur, now, false, namer)
			if strings.Join(kinds(got), ",") != strings.Join(c.want, ",") {
				t.Fatalf("got %v, want %v", kinds(got), c.want)
			}
			for _, e := range got {
				if e.Title == "" || e.Severity == "" || !e.Time.Equal(now) || e.Key != "plex" {
					t.Errorf("incomplete entry: %+v", e)
				}
			}
		})
	}
}

func TestDiffBootstrapIsQuiet(t *testing.T) {
	cur := []Observation{{Name: "a", State: "running"}, {Name: "b", State: "running"}}
	if got := Diff(map[string]Memory{}, cur, time.Now(), true, namer); len(got) != 0 {
		t.Errorf("bootstrap should not announce every fish, got %v", kinds(got))
	}
	if got := Diff(map[string]Memory{}, cur, time.Now(), false, namer); len(got) != 2 {
		t.Errorf("after bootstrap new fish hatch, got %v", kinds(got))
	}
}

func TestExitMeaning(t *testing.T) {
	if ExitMeaning(137) != "killed (SIGKILL)" || ExitMeaning(139) != "segfault (SIGSEGV)" {
		t.Error("known codes")
	}
	if ExitMeaning(129) != "killed by signal 1" {
		t.Errorf("signal code: %s", ExitMeaning(129))
	}
	if ExitMeaning(42) != "error" {
		t.Error("unknown code")
	}
}

func TestMood(t *testing.T) {
	healthy := []Fish{{Condition: CondThriving}, {Condition: CondSleeping}}
	m := MoodOf(healthy, 0, 0)
	if m.Score != 100 || m.Label != "Crystal clear" {
		t.Errorf("healthy tank: %+v", m)
	}
	sick := []Fish{{Condition: CondSick}, {Condition: CondSick}, {Condition: CondGhost}}
	m = MoodOf(sick, 1, 0)
	// 100 - 30 - 8 - 4 = 58
	if m.Score != 58 || m.Label != "Murky" {
		t.Errorf("sick tank: %+v", m)
	}
	if len(m.Reasons) != 3 || m.Reasons[0] != "2 sick creatures" {
		t.Errorf("reasons: %v", m.Reasons)
	}
	var storm []Fish
	for i := 0; i < 10; i++ {
		storm = append(storm, Fish{Condition: CondFrantic})
	}
	m = MoodOf(storm, 50, 50)
	if m.Score != 0 || m.Label != "Stormy" {
		t.Errorf("storm: %+v", m)
	}
	if MoodOf(nil, 0, 0).Label != "Empty" {
		t.Error("empty tank")
	}
}

func TestUptimeFromStatus(t *testing.T) {
	cases := map[string]time.Duration{
		"Up 2 hours (healthy)":         2 * time.Hour,
		"Up Less than a second":        0,
		"Up About a minute":            time.Minute,
		"Up About an hour (unhealthy)": time.Hour,
		"Up 3 days":                    72 * time.Hour,
		"Up 1 second":                  time.Second,
		"Up 5 weeks (Paused)":          35 * 24 * time.Hour,
	}
	for in, want := range cases {
		if got, ok := UptimeFromStatus(in); !ok || got != want {
			t.Errorf("%q: got %v %v, want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"Exited (0) 2 minutes ago", "Created", "", "Up", "Up soon"} {
		if _, ok := UptimeFromStatus(in); ok {
			t.Errorf("%q should not parse", in)
		}
	}
}

func TestClassifyWholeWords(t *testing.T) {
	cases := []struct{ name, image, want string }{
		{"mattermost", "mattermost/mattermost-team-edition", SpeciesFish},
		{"matter-server", "ghcr.io/home-assistant-libs/python-matter-server", SpeciesOctopus},
		{"socket-proxy", "tecnativa/docker-socket-proxy", SpeciesJellyfish},
		{"cyborg-app", "example/cyborg", SpeciesFish},
		{"borgmatic", "ghcr.io/borgmatic-collective/borgmatic", SpeciesTurtle},
		{"backup", "b3vis/borgmatic", SpeciesTurtle},
		{"zigbee2mqtt", "koenkk/zigbee2mqtt", SpeciesOctopus},
	}
	for _, c := range cases {
		if got := ClassifySpecies(c.name, c.image, nil); got != c.want {
			t.Errorf("%s (%s) = %s, want %s", c.name, c.image, got, c.want)
		}
	}
}

func TestCleanLabel(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"  Sir   Plex ", 40, "Sir Plex"},
		{"Plex\u202egnp.exe", 40, "Plexgnp.exe"},
		{"a\r\nX-Injected: yes", 40, "a X-Injected: yes"},
		{"zero\u200fwidth\u2066marks\u2069", 40, "zerowidthmarks"},
		{"<img src=x onerror=alert(1)>", 40, "<img src=x onerror=alert(1)>"}, // escaping is the renderer's job
		{strings.Repeat("A", 200000), 40, strings.Repeat("A", 40)},
		{"Ünïcödé fïsh 🐠", 40, "Ünïcödé fïsh 🐠"},
		{"emoji🐠🐠🐠", 6, "emoji🐠"},
	} {
		if got := CleanLabel(c.in, c.max); got != c.want {
			t.Errorf("CleanLabel(%.30q) = %.60q, want %.60q", c.in, got, c.want)
		}
	}
}

func TestDeriveCapsLabelNickname(t *testing.T) {
	o := Observation{Name: "evil", Labels: map[string]string{
		"tidepool.nickname":          strings.Repeat("x", 5000),
		"com.docker.compose.project": "proj\u202e" + strings.Repeat("p", 500),
	}}
	f := Derive(o, "", time.Time{}, 0, 0)
	if len([]rune(f.Nickname)) != MaxNickname || len([]rune(f.Project)) != 64 || strings.ContainsRune(f.Project, 0x202e) {
		t.Fatalf("nickname %d runes, project %q", len([]rune(f.Nickname)), f.Project)
	}
}
