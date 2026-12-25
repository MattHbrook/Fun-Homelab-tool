package keeper

import (
	"strings"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

var now = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

const mb, gb = 1 << 20, 1 << 30

func running(key string) tank.Fish {
	return tank.Fish{Key: key, Name: key, Nickname: "Sir " + key, State: "running", Condition: tank.CondThriving,
		Image: "ghcr.io/example/" + key + ":latest", StartedAt: now.Add(-48 * time.Hour), RestartPolicy: "unless-stopped"}
}

func entry(kind string, at time.Time, detail string) tank.Entry {
	return tank.Entry{Kind: kind, Time: at, Detail: detail}
}

func world(fish ...tank.Fish) World {
	return World{Now: now, HostMem: 16 * gb, Fish: fish, Loc: time.UTC}
}

func codes(ds []Diagnosis) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Code)
	}
	return out
}

func find(t *testing.T, ds []Diagnosis, code string) Diagnosis {
	t.Helper()
	for _, d := range ds {
		if d.Code == code {
			return d
		}
	}
	t.Fatalf("no %s diagnosis in %v", code, codes(ds))
	return Diagnosis{}
}

func TestHealthyCreatureIsLeftAlone(t *testing.T) {
	f := running("plex")
	f.MemBytes, f.MemCap, f.CPU = 500*mb, 2*gb, 5
	if ds := Examine(Patient{Fish: f}, world(f)); len(ds) != 0 {
		t.Fatalf("expected nothing, got %v", codes(ds))
	}
}

func TestOOMWithLimit(t *testing.T) {
	f := running("immich_ml")
	f.Service = "immich-machine-learning"
	f.MemCap = 4 * gb
	f.MemBytes = 1 * gb
	p := Patient{Fish: f,
		Journal: []tank.Entry{entry(tank.KindOverate, now.Add(-2*time.Hour), "Killed by the kernel: out of memory")},
		Day:     []store.Sample{{Time: now.Add(-3 * time.Hour), Mem: 3900 * mb}},
	}
	d := find(t, Examine(p, world(f)), CodeOOM)
	if d.Severity != SevBad {
		t.Errorf("recent OOM should be bad, got %s", d.Severity)
	}
	if !strings.Contains(d.Advice, "6.0 GB") || !strings.Contains(d.Fix, "mem_limit: 6g") || !strings.Contains(d.Fix, "immich-machine-learning:") {
		t.Errorf("advice %q fix %q", d.Advice, d.Fix)
	}
	if !strings.Contains(d.FixNote, "docker update --memory 6g --memory-swap 6g immich_ml") {
		t.Errorf("fix note %q", d.FixNote)
	}
	if !d.Since.Equal(now.Add(-2 * time.Hour)) {
		t.Errorf("since %v", d.Since)
	}
}

func TestOOMWithoutLimitNamesNeighbours(t *testing.T) {
	f := running("jellyfin")
	f.Condition, f.State, f.OOMKilled, f.ExitCode = tank.CondGhost, "exited", true, 137
	big := running("plex")
	big.MemBytes = 6 * gb
	d := find(t, Examine(Patient{Fish: f}, world(f, big)), CodeOOM)
	if !strings.Contains(d.Summary, "no memory limit") || !strings.Contains(strings.Join(d.Evidence, "|"), "Sir plex (6.0 GB)") {
		t.Errorf("%+v", d)
	}
}

func TestOldOOMIsWarnThenGone(t *testing.T) {
	f := running("x")
	p := Patient{Fish: f, Journal: []tank.Entry{entry(tank.KindOverate, now.Add(-40*time.Hour), "")}}
	if d := find(t, Examine(p, world(f)), CodeOOM); d.Severity != SevWarn {
		t.Errorf("severity %s", d.Severity)
	}
	p.Journal[0].Time = now.Add(-80 * time.Hour)
	if ds := Examine(p, world(f)); len(ds) != 0 {
		t.Errorf("an OOM three days ago is history: %v", codes(ds))
	}
}

func TestTight(t *testing.T) {
	f := running("ha")
	f.MemCap, f.MemBytes = 1*gb, 950*mb
	d := find(t, Examine(Patient{Fish: f}, world(f)), CodeTight)
	if !strings.Contains(d.Fix, "mem_limit: 1536m") {
		t.Errorf("fix %q", d.Fix)
	}
	// 88% doesn't open a diagnosis, but doesn't close an open one either.
	f.MemBytes = 88 * gb / 100
	for _, x := range Examine(Patient{Fish: f}, world(f)) {
		if x.Code == CodeTight {
			t.Error("opened at 88%")
		}
	}
	find(t, Examine(Patient{Fish: f, Open: map[string]bool{CodeTight: true}}, world(f)), CodeTight)
}

func dayRamp(start time.Time, from, perHour float64, n int) []store.Sample {
	var out []store.Sample
	for i := 0; i < n; i++ {
		t := start.Add(time.Duration(i) * 10 * time.Minute)
		out = append(out, store.Sample{Time: t, Mem: uint64(from + perHour*t.Sub(start).Hours())})
	}
	return out
}

func TestLeakForecast(t *testing.T) {
	f := running("ml")
	f.StartedAt = now.Add(-24 * time.Hour)
	f.MemCap = 2 * gb
	day := dayRamp(now.Add(-23*time.Hour), 1200*mb, 30*mb, 138)
	f.MemBytes = day[len(day)-1].Mem
	d := find(t, Examine(Patient{Fish: f, Day: day}, world(f)), CodeLeak)
	ev := strings.Join(d.Evidence, "|")
	if !strings.Contains(ev, "30 MB per hour") || !strings.Contains(ev, "reaches its 2.0 GB limit in about") {
		t.Errorf("evidence %q", ev)
	}
	if d.Severity != SevBad { // ~1.9 GB now, 30 MB/h → a few hours left
		t.Errorf("severity %s", d.Severity)
	}
	for _, x := range Examine(Patient{Fish: f, Day: day}, world(f)) {
		if x.Code == CodeTight {
			t.Error("a leak diagnosis replaces the near-limit one")
		}
	}
}

func TestNoLeakWhenFlatOrNoisy(t *testing.T) {
	f := running("db")
	f.StartedAt = now.Add(-24 * time.Hour)
	flat := dayRamp(now.Add(-23*time.Hour), 400*mb, 0, 138)
	if ds := Examine(Patient{Fish: f, Day: flat}, world(f)); len(ds) != 0 {
		t.Errorf("flat memory: %v", codes(ds))
	}
	// A saw-tooth (a cache filling and emptying) is not a leak.
	var saw []store.Sample
	for i := 0; i < 138; i++ {
		saw = append(saw, store.Sample{Time: now.Add(-23*time.Hour + time.Duration(i)*10*time.Minute), Mem: uint64(400*mb + (i%12)*40*mb)})
	}
	if ds := Examine(Patient{Fish: f, Day: saw}, world(f)); len(ds) != 0 {
		t.Errorf("saw-tooth memory: %v", codes(ds))
	}
	// Only points since the last start count: a ramp from before a restart is ignored.
	f.StartedAt = now.Add(-2 * time.Hour)
	ramp := dayRamp(now.Add(-23*time.Hour), 400*mb, 30*mb, 138)
	if ds := Examine(Patient{Fish: f, Day: ramp}, world(f)); len(ds) != 0 {
		t.Errorf("ramp before restart: %v", codes(ds))
	}
}

func TestCrashLoopExplainsExitCode(t *testing.T) {
	f := running("app")
	f.State, f.Condition, f.Status = "restarting", tank.CondFrantic, "Restarting (127) 2 seconds ago"
	p := Patient{Fish: f, Journal: []tank.Entry{
		entry(tank.KindFrantic, now.Add(-5*time.Minute), ""),
		entry(tank.KindDied, now.Add(-6*time.Minute), "Exited with code 127 (command not found)"),
	}}
	d := find(t, Examine(p, world(f)), CodeCrashLoop)
	if !strings.Contains(d.Summary, "isn't in the image") || !strings.Contains(strings.Join(d.Evidence, "|"), "Last exit code 127") {
		t.Errorf("%+v", d)
	}
	if d.Fix != "docker logs --tail 50 app" {
		t.Errorf("fix %q", d.Fix)
	}
}

func TestCrashLoopFromJournalCount(t *testing.T) {
	f := running("app")
	var j []tank.Entry
	for i := 0; i < 3; i++ {
		j = append(j, entry(tank.KindRestarted, now.Add(-time.Duration(10+i*10)*time.Minute), "Container restarted"))
	}
	d := find(t, Examine(Patient{Fish: f, Journal: j}, world(f)), CodeCrashLoop)
	if !strings.Contains(d.Evidence[0], "3 times") {
		t.Errorf("%v", d.Evidence)
	}
	// Two restarts is not a loop.
	if ds := Examine(Patient{Fish: f, Journal: j[:2]}, world(f)); len(ds) != 0 {
		t.Errorf("two restarts: %v", codes(ds))
	}
}

func TestBrokeAfterMolt(t *testing.T) {
	f := running("sonarr")
	f.Image = "lscr.io/linuxserver/sonarr:latest"
	f.State, f.Condition, f.ExitCode = "exited", tank.CondGhost, 1
	p := Patient{Fish: f, Journal: []tank.Entry{
		entry(tank.KindDied, now.Add(-50*time.Minute), "Exited with code 1 (application error)"),
		entry(tank.KindMolted, now.Add(-time.Hour), "Image updated: lscr.io/linuxserver/sonarr:latest (aaaaaaaaaaaa → bbbbbbbbbbbb)"),
	}}
	ds := Examine(p, world(f))
	d := find(t, ds, CodeMolt)
	if !strings.Contains(d.Summary, "10 minutes after") {
		t.Errorf("summary %q", d.Summary)
	}
	if !strings.Contains(d.Fix, "docker tag aaaaaaaaaaaa lscr.io/linuxserver/sonarr:rollback") {
		t.Errorf("fix %q", d.Fix)
	}
	for _, x := range ds {
		if x.Code == CodeCrashLoop {
			t.Error("broke-after-molt replaces the crash loop diagnosis")
		}
	}
	// A creature that hiccupped once after an update and is fine now: no diagnosis.
	f.State, f.Condition = "running", tank.CondThriving
	p.Fish = f
	for _, x := range Examine(p, world(f)) {
		if x.Code == CodeMolt {
			t.Error("one hiccup after an update, now healthy, is not a diagnosis")
		}
	}
}

func TestUnhealthyAdvice(t *testing.T) {
	cases := map[string]string{
		"curl: (7) Failed to connect to localhost port 2283: Connection refused": "Nothing is listening",
		`exec: "curl": executable file not found in $PATH`:                       "isn't in the image",
		"Health check exceeded timeout (30s)":                                    "too slow",
		"wget: server returned error: HTTP/1.1 503 Service Unavailable":          "says it's broken",
		"":                                     "Check what its healthcheck tests",
		"curl: (6) Could not resolve host: db": "resolve a hostname",
		"HTTP/1.1 401 Unauthorized":            "needs a login",
		"something odd":                        "Read what the healthcheck said",
	}
	for out, want := range cases {
		f := running("web")
		f.Condition, f.Health, f.HealthOutput = tank.CondSick, "unhealthy", out
		w := world(f)
		d := find(t, Examine(Patient{Fish: f}, w), CodeUnhealthy)
		if !strings.Contains(d.Advice, want) {
			t.Errorf("%q: advice %q, want %q", out, d.Advice, want)
		}
		if out != "" && strings.Contains(strings.Join(d.Evidence, "|"), "Healthcheck said") {
			t.Errorf("%q: quoted output without TIDEPOOL_LOGS: %v", out, d.Evidence)
		}
		w.Quote = true
		d = find(t, Examine(Patient{Fish: f}, w), CodeUnhealthy)
		if out != "" && !strings.Contains(strings.Join(d.Evidence, "|"), "Healthcheck said") {
			t.Errorf("%q: evidence %v", out, d.Evidence)
		}
	}
}

func TestNoRestartPolicy(t *testing.T) {
	f := running("wiki")
	f.State, f.Condition, f.ExitCode, f.RestartPolicy, f.Service = "exited", tank.CondGhost, 1, "no", "wiki"
	d := find(t, Examine(Patient{Fish: f}, world(f)), CodeNoRestart)
	if !strings.Contains(d.Fix, "restart: unless-stopped") {
		t.Errorf("fix %q", d.Fix)
	}
	f.RestartPolicy = "unless-stopped"
	for _, x := range Examine(Patient{Fish: f}, world(f)) {
		if x.Code == CodeNoRestart {
			t.Error("has a policy")
		}
	}
}

func TestRitual(t *testing.T) {
	f := running("plex")
	var j []tank.Entry
	for d := 1; d <= 5; d++ {
		at := time.Date(2026, 12, 24-d, 3, 8+d, 0, 0, time.UTC)
		j = append(j, entry(tank.KindRestarted, at, "Container restarted"))
	}
	// noise at other hours
	j = append(j, entry(tank.KindRestarted, now.Add(-36*time.Hour), ""))
	d := find(t, Examine(Patient{Fish: f, Journal: j}, world(f)), CodeRitual)
	if !strings.Contains(d.Summary, "around 03:1") || !strings.Contains(d.Evidence[0], "5 of the last 14 days") {
		t.Errorf("%+v", d)
	}
	// Two nights is a coincidence.
	if ds := Examine(Patient{Fish: f, Journal: j[:2]}, world(f)); len(ds) != 0 {
		t.Errorf("two nights: %v", codes(ds))
	}
}

func TestRitualAcrossMidnight(t *testing.T) {
	f := running("x")
	var j []tank.Entry
	for d := 1; d <= 4; d++ {
		m := []int{55, 58, 2, 4}[d-1]
		h := 23
		if m < 30 {
			h = 0
		}
		at := time.Date(2026, 12, 23-d, h, m, 0, 0, time.UTC)
		j = append(j, entry(tank.KindRestarted, at, ""))
	}
	d := find(t, Examine(Patient{Fish: f, Journal: j}, world(f)), CodeRitual)
	if !strings.Contains(d.Summary, "around 23:59") {
		t.Errorf("summary %q", d.Summary)
	}
}

func TestOvertime(t *testing.T) {
	f := running("tdarr")
	f.CPU = 380
	var recent []store.Sample
	for i := 0; i < 40; i++ {
		recent = append(recent, store.Sample{Time: now.Add(-time.Duration(40-i) * time.Minute), CPU: 350})
	}
	var day []store.Sample
	for i := 0; i < 18; i++ {
		day = append(day, store.Sample{Time: now.Add(-time.Duration(18-i) * 10 * time.Minute), CPU: 300})
	}
	d := find(t, Examine(Patient{Fish: f, Recent: recent, Day: day}, world(f)), CodeOvertime)
	if d.Severity != SevWarn || !strings.Contains(d.Summary, "3 hours") {
		t.Errorf("%+v", d)
	}
	recent[30].CPU = 10 // a break: not overtime
	if ds := Examine(Patient{Fish: f, Recent: recent}, world(f)); len(ds) != 0 {
		t.Errorf("with a break: %v", codes(ds))
	}
}

func TestLongNap(t *testing.T) {
	f := running("old-wiki")
	f.State, f.Condition, f.FinishedAt = "exited", tank.CondSleeping, now.Add(-41*24*time.Hour)
	d := find(t, Examine(Patient{Fish: f}, world(f)), CodeLongNap)
	if d.Fix != "docker rm old-wiki" || !strings.Contains(d.Summary, "41 days") {
		t.Errorf("%+v", d)
	}
}

func TestOrderedWorstFirst(t *testing.T) {
	f := running("x")
	f.State, f.Condition, f.FinishedAt, f.ExitCode, f.RestartPolicy = "exited", tank.CondGhost, now.Add(-time.Hour), 1, "no"
	p := Patient{Fish: f, Journal: []tank.Entry{entry(tank.KindOverate, now.Add(-time.Hour), "")}}
	ds := Examine(p, world(f))
	if len(ds) < 2 || ds[0].Severity != SevBad {
		t.Fatalf("%v", codes(ds))
	}
	for _, d := range ds {
		if d.Key != "x" || d.Nickname != "Sir x" || d.Since.IsZero() {
			t.Errorf("identity not filled: %+v", d)
		}
	}
}

func TestHelpers(t *testing.T) {
	if niceLimit(1000*mb) != 1024*mb || niceLimit(2100*mb) != 3*gb || niceLimit(3*gb) != 3*gb {
		t.Error("niceLimit")
	}
	if composeSize(6*gb) != "6g" || composeSize(768*mb) != "768m" {
		t.Error("composeSize")
	}
	for in, want := range map[string]string{
		"ghcr.io/a/b:1.2": "ghcr.io/a/b", "localhost:5000/x": "localhost:5000/x",
		"redis": "redis", "nginx@sha256:abc": "nginx", "localhost:5000/x:tag": "localhost:5000/x",
	} {
		if got := imageRepo(in); got != want {
			t.Errorf("imageRepo(%q) = %q", in, got)
		}
	}
}
