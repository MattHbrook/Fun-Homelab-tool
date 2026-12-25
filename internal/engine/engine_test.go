package engine

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/docker"
	"github.com/MattHbrook/Tidepool/internal/ha"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// fake is a scriptable docker.Source.
type fake struct {
	mu       sync.Mutex
	list     []docker.Container
	inspects map[string]docker.Inspect
	stats    map[string]docker.Stats
	listErr  error
}

func (f *fake) List(context.Context) ([]docker.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]docker.Container(nil), f.list...), f.listErr
}
func (f *fake) Inspect(_ context.Context, id string) (docker.Inspect, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inspects[id], nil
}
func (f *fake) Stats(_ context.Context, id string) (docker.Stats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats[id], nil
}
func (f *fake) Info(context.Context) (docker.Info, error) {
	return docker.Info{Name: "nas", NCPU: 4}, nil
}
func (f *fake) Events(ctx context.Context) (<-chan docker.Event, <-chan error) {
	ch := make(chan docker.Event)
	errs := make(chan error, 1)
	go func() { <-ctx.Done(); close(ch); errs <- ctx.Err() }()
	return ch, errs
}
func (f *fake) Ping(context.Context) error { return nil }

func (f *fake) set(cs ...docker.Container) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = cs
}

func ctr(id, name, state, status string) docker.Container {
	return docker.Container{ID: id, Names: []string{"/" + name}, Image: name + ":latest", ImageID: "img-" + name,
		State: state, Status: status, Labels: map[string]string{}}
}

func newEngine(t *testing.T, path string, src docker.Source, cfg Config) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := New(src, st, cfg, log, nil)
	recs, err := st.LoadFish(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e.records = recs
	e.bootstrap = len(recs) == 0
	return e, st
}

func journalKinds(t *testing.T, st *store.Store) []string {
	es, err := st.Journal(context.Background(), store.JournalQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(es) - 1; i >= 0; i-- {
		out = append(out, es[i].Kind+":"+es[i].Key)
	}
	return out
}

func TestEngineLifecycle(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "plex", "running", "Up 2 hours"), ctr("2", "db", "running", "Up 2 hours (healthy)"),
		ctr("3", "hidden-thing", "running", "Up"))
	e, st := newEngine(t, path, f, Config{Hide: []string{"hidden-*"}, ShowStopped: true, TankName: "Reef"})

	updates, cancel := e.Subscribe()
	defer cancel()

	e.refresh(ctx, nil)
	snap := e.Snapshot()
	if len(snap.Fish) != 2 || snap.Counts.Running != 2 || !snap.Connected || snap.TankName != "Reef" {
		t.Fatalf("first snapshot: %+v", snap)
	}
	if got := journalKinds(t, st); len(got) != 1 || got[0] != "filled:" {
		t.Fatalf("bootstrap journal: %v", got)
	}
	select {
	case u := <-updates:
		if u.Snapshot == nil || len(u.Entries) != 1 {
			t.Fatalf("update: %+v", u)
		}
	default:
		t.Fatal("subscriber got nothing")
	}

	// db gets sick, plex crashes, a new container hatches.
	f.set(ctr("1", "plex", "exited", "Exited (139) 1 second ago"), ctr("2", "db", "running", "Up 2 hours (unhealthy)"),
		ctr("4", "newbie", "running", "Up 1 second"))
	f.inspects["1"] = func() docker.Inspect { var in docker.Inspect; in.State.ExitCode = 139; return in }()
	e.refresh(ctx, map[string]bool{"1": true})
	snap = e.Snapshot()
	byKey := map[string]tank.Fish{}
	for _, fi := range snap.Fish {
		byKey[fi.Key] = fi
	}
	if byKey["plex"].Condition != tank.CondGhost || byKey["db"].Condition != tank.CondSick {
		t.Fatalf("conditions: plex=%s db=%s", byKey["plex"].Condition, byKey["db"].Condition)
	}
	if byKey["plex"].Restarts != 1 {
		t.Errorf("a crash should count as an incident: %d", byKey["plex"].Restarts)
	}
	if snap.Mood.Score >= 90 {
		t.Errorf("mood should drop: %+v", snap.Mood)
	}
	want := []string{"filled:", "died:plex", "sick:db", "hatched:newbie"}
	got := journalKinds(t, st)
	if len(got) != len(want) {
		t.Fatalf("journal = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("journal = %v, want %v", got, want)
		}
	}

	// Rename sticks across a restart of Tidepool itself.
	if err := e.SetNickname(ctx, "db", "Crabby"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := e.Fish("db"); fi.Nickname != "Crabby" {
		t.Fatalf("nickname: %q", fi.Nickname)
	}
	// newbie is removed while Tidepool is "offline".
	f.set(ctr("1", "plex", "exited", "Exited (139) 1 second ago"), ctr("2", "db", "running", "Up 2 hours (unhealthy)"))
	e2, st2 := newEngine(t, path+"", f, Config{ShowStopped: true})
	_ = st2
	e2.refresh(ctx, nil)
	if fi, _ := e2.Fish("db"); fi.Nickname != "Crabby" {
		t.Fatalf("nickname lost after restart: %q", fi.Nickname)
	}
	got = journalKinds(t, st2)
	if got[len(got)-1] != "vanished:newbie" {
		t.Fatalf("expected the removal to be noticed after restart: %v", got)
	}
}

func TestEngineHidesStoppedWhenAsked(t *testing.T) {
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "a", "running", "Up"), ctr("2", "b", "exited", "Exited (0) 1 hour ago"))
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{ShowStopped: false})
	e.refresh(context.Background(), nil)
	if n := len(e.Snapshot().Fish); n != 1 {
		t.Fatalf("stopped containers should be hidden, got %d fish", n)
	}
	// Stopping a visible container is a nap, not a disappearance.
	f.set(ctr("1", "a", "exited", "Exited (0) 1 second ago"), ctr("2", "b", "exited", "Exited (0) 1 hour ago"))
	e.refresh(context.Background(), nil)
	if n := len(e.Snapshot().Fish); n != 0 {
		t.Fatalf("now both are stopped and hidden, got %d fish", n)
	}
	got := journalKinds(t, st)
	if got[len(got)-1] != "napping:a" {
		t.Fatalf("a hidden stop should still be journaled as a nap: %v", got)
	}
}

func TestEngineStatsComputeCPU(t *testing.T) {
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "busy", "running", "Up"))
	e, _ := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{})
	e.refreshInfo(context.Background())
	e.refresh(context.Background(), nil)

	sample := func(total, system uint64, mem uint64, at time.Time) docker.Stats {
		var s docker.Stats
		s.Read = at
		s.CPUStats.CPUUsage.TotalUsage = total
		s.CPUStats.SystemUsage = system
		s.CPUStats.OnlineCPUs = 4
		s.MemoryStats.Usage = mem
		s.MemoryStats.Stats = map[string]uint64{"inactive_file": mem / 4}
		return s
	}
	t0 := time.Now()
	f.mu.Lock()
	f.stats["1"] = sample(0, 0, 400<<20, t0)
	f.mu.Unlock()
	e.sampleStats(context.Background())
	f.mu.Lock()
	// 3.6s of CPU over 1s wall on 4 cores => 360%: busy.
	f.stats["1"] = sample(3_600_000_000, 4_000_000_000, 400<<20, t0.Add(time.Second))
	f.mu.Unlock()
	e.sampleStats(context.Background())

	fi, ok := e.Fish("busy")
	if !ok {
		t.Fatal("fish missing")
	}
	if fi.CPU < 359 || fi.CPU > 361 || fi.Condition != tank.CondBusy {
		t.Errorf("cpu=%v condition=%s", fi.CPU, fi.Condition)
	}
	if fi.MemBytes != 300<<20 {
		t.Errorf("working set should exclude inactive_file: %d", fi.MemBytes)
	}
	if fi.Speed < 1.9 {
		t.Errorf("busy fish should be fast: %v", fi.Speed)
	}
}

func TestEngineDockerDown(t *testing.T) {
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}, listErr: io.ErrUnexpectedEOF}
	e, _ := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{})
	e.refresh(context.Background(), nil)
	s := e.Snapshot()
	if s.Connected || s.Error == "" {
		t.Fatalf("should report disconnected: %+v", s)
	}
}

func TestPluralize(t *testing.T) {
	if pluralize(1, "fish", "fishes") != "1 fish" || pluralize(12, "fish", "fishes") != "12 fishes" || itoa(-7) != "-7" || itoa(0) != "0" {
		t.Error("pluralize/itoa")
	}
}

// logFake is a source that can also tail logs.
type logFake struct {
	*fake
	gotID string
}

func (l *logFake) Logs(_ context.Context, id string, tail int, follow bool) (<-chan docker.LogLine, <-chan error) {
	l.gotID = id
	ch := make(chan docker.LogLine, 1)
	errs := make(chan error, 1)
	ch <- docker.LogLine{Text: "hi"}
	close(ch)
	errs <- nil
	return ch, errs
}

func TestEngineLogs(t *testing.T) {
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("id-a", "a", "running", "Up"), ctr("id-secret", "secret", "running", "Up"))
	ctx := context.Background()

	// A source without log support says so.
	e, _ := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{ShowStopped: true})
	e.refresh(ctx, nil)
	if _, _, err := e.Logs(ctx, "a", 10); !errors.Is(err, ErrLogsUnsupported) {
		t.Fatalf("err = %v", err)
	}

	lf := &logFake{fake: f}
	e2, _ := newEngine(t, filepath.Join(t.TempDir(), "t2.db"), lf, Config{ShowStopped: true, Hide: []string{"sec*"}})
	e2.refresh(ctx, nil)
	lines, errs, err := e2.Logs(ctx, "a", 10)
	if err != nil {
		t.Fatal(err)
	}
	if l := <-lines; l.Text != "hi" || <-errs != nil || lf.gotID != "id-a" {
		t.Fatalf("got %+v, id %q", l, lf.gotID)
	}
	// Hidden and unknown creatures can't be read.
	for _, key := range []string{"secret", "nobody"} {
		if _, _, err := e2.Logs(ctx, key, 10); !errors.Is(err, ErrNoFish) {
			t.Errorf("%s: err = %v", key, err)
		}
	}
}

func TestEngineMusicSurvivesRefresh(t *testing.T) {
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "a", "running", "Up"))
	e, _ := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{ShowStopped: true})
	updates, cancel := e.Subscribe()
	defer cancel()
	e.SetMusic(&ha.Track{Title: "Song", BPM: 100})
	select {
	case u := <-updates:
		if u.Snapshot == nil || u.Snapshot.Music == nil || u.Snapshot.Music.Title != "Song" {
			t.Fatalf("update %+v", u)
		}
	case <-time.After(time.Second):
		t.Fatal("no update published")
	}
	e.refresh(context.Background(), nil)
	if m := e.Snapshot().Music; m == nil || m.Title != "Song" {
		t.Fatalf("music lost on refresh: %+v", m)
	}
	e.SetMusic(nil)
	if e.Snapshot().Music != nil {
		t.Fatal("music should clear")
	}
}

func TestEngineMultiHostZones(t *testing.T) {
	nas := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	nas.set(ctr("n1", "plex", "running", "Up"), ctr("n2", "db", "running", "Up (unhealthy)"))
	mac := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	mac.set(ctr("m1", "plex", "running", "Up"), ctr("m2", "scratch", "running", "Up"))
	pi := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	pi.set(ctr("p1", "pihole", "running", "Up"))
	src := docker.NewMulti(nas, []docker.Named{{Name: "mac", Src: mac}, {Name: "pi", Src: pi}})
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), src, Config{ShowStopped: true, Hide: []string{"scratch", "pi:*"}})
	ctx := context.Background()
	e.refreshInfo(ctx)
	e.refresh(ctx, nil)

	snap := e.Snapshot()
	keys := map[string]string{}
	for _, f := range snap.Fish {
		keys[f.Key] = f.Host
	}
	if len(keys) != 3 || keys["plex"] != "" || keys["db"] != "" || keys["mac:plex"] != "mac" {
		t.Fatalf("fish %v", keys)
	}
	if len(snap.Zones) != 3 {
		t.Fatalf("zones %+v", snap.Zones)
	}
	z := map[string]Zone{}
	for _, x := range snap.Zones {
		z[x.Host] = x
	}
	if z[""].Counts.Total != 2 || z[""].Counts.Sick != 1 || z[""].Label != "nas" {
		t.Errorf("main zone %+v", z[""])
	}
	if z["mac"].Counts.Total != 1 || z["mac"].Mood.Score <= z[""].Mood.Score {
		t.Errorf("mac zone should be calmer than the one with a sick db: %+v vs %+v", z["mac"], z[""])
	}
	if z["pi"].Counts.Total != 0 {
		t.Errorf("pi is hidden: %+v", z["pi"])
	}

	// Journal names say which host a creature lives on.
	mac.set(ctr("m1", "plex", "exited", "Exited (1) 1 second ago"), ctr("m2", "scratch", "running", "Up"))
	e.refresh(ctx, nil)
	entries, _ := st.Journal(ctx, store.JournalQuery{Key: "mac:plex", Limit: 5})
	if len(entries) == 0 || !strings.Contains(entries[0].Nickname, "(mac)") {
		t.Fatalf("entries %+v", entries)
	}
}

// A restart that happens between two polls, with no Docker event to say so,
// is still noticed: the list's uptime went backwards.
func TestEngineRestartWithoutEvent(t *testing.T) {
	ctx := context.Background()
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	in := func(started string) docker.Inspect {
		var i docker.Inspect
		i.ID = "1"
		i.State.Status = "running"
		i.State.Running = true
		i.State.StartedAt = started
		return i
	}
	f.inspects["1"] = in("2026-12-24T08:00:00Z")
	f.set(ctr("1", "immich", "running", "Up 2 hours"))
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{ShowStopped: true})
	e.refresh(ctx, nil)

	f.mu.Lock()
	f.inspects["1"] = in("2026-12-24T10:00:03Z")
	f.mu.Unlock()
	f.set(ctr("1", "immich", "running", "Up 4 seconds"))
	e.refresh(ctx, nil)

	got := journalKinds(t, st)
	if len(got) != 2 || got[1] != "restarted:immich" {
		t.Fatalf("journal: %v", got)
	}
}

func TestDoctorRounds(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	var dead docker.Inspect
	dead.ID = "1"
	dead.State.Status = "exited"
	dead.State.ExitCode = 1
	dead.State.FinishedAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	dead.HostConfig.RestartPolicy.Name = "no"
	f.inspects["1"] = dead
	f.set(ctr("1", "wiki", "exited", "Exited (1) 1 hour ago"), ctr("2", "plex", "running", "Up 2 hours"))
	e, st := newEngine(t, path, f, Config{ShowStopped: true})
	e.refresh(ctx, nil)
	e.Rounds(ctx)

	clinic := e.Clinic()
	if len(clinic) != 1 || clinic[0].Code != "norestart" || clinic[0].Key != "wiki" {
		t.Fatalf("clinic: %+v", clinic)
	}
	if w, _ := e.Fish("wiki"); w.Diag != "norestart" || w.DiagSev != "warn" {
		t.Errorf("fish not marked: %+v", w)
	}
	if got := journalKinds(t, st); got[len(got)-1] != "diagnosed:wiki" {
		t.Fatalf("journal: %v", got)
	}
	// Doctor's notes don't cloud the water twice.
	if n, _ := st.CountSince(ctx, "warn", time.Now().Add(-time.Hour)); n != 0 {
		t.Errorf("diagnosed entries counted toward mood: %d", n)
	}

	// A second round with nothing new journals nothing.
	e.Rounds(ctx)
	if got := journalKinds(t, st); len(got) != 2 {
		t.Fatalf("repeat round journaled: %v", got)
	}

	// Restarting Tidepool remembers the diagnosis instead of re-announcing it.
	e2, _ := newEngine(t, path, f, Config{ShowStopped: true})
	e2.loadDiagnoses(ctx)
	e2.refresh(ctx, nil)
	e2.Rounds(ctx)
	if got := journalKinds(t, st); len(got) != 2 {
		t.Fatalf("restart re-announced: %v", got)
	}

	// Fixed: it takes two clean rounds to sign the bill of health.
	f.mu.Lock()
	f.inspects["1"] = docker.Inspect{ID: "1"}
	f.mu.Unlock()
	f.set(ctr("1", "wiki", "running", "Up 1 second"), ctr("2", "plex", "running", "Up 2 hours"))
	e2.refresh(ctx, nil)
	e2.Rounds(ctx)
	if len(e2.Clinic()) != 1 {
		t.Fatal("cured after one clean round")
	}
	e2.Rounds(ctx)
	if len(e2.Clinic()) != 0 {
		t.Fatalf("still open: %+v", e2.Clinic())
	}
	got := journalKinds(t, st)
	if got[len(got)-1] != "cured:wiki" {
		t.Fatalf("journal: %v", got)
	}
}

func TestBiographyAndBirthday(t *testing.T) {
	ctx := context.Background()
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "plex", "running", "Up 2 hours"), ctr("2", "db", "running", "Up 2 hours"))
	born := time.Now().AddDate(-1, 0, 0)
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{
		StatsInterval: 10 * time.Second,
		FirstSeen: func(name string) time.Time {
			if name == "plex" {
				return born
			}
			return time.Time{}
		},
	})
	e.refresh(ctx, nil)
	p, _ := e.Fish("plex")
	if !p.FirstSeen.Equal(born) || p.Birthday != "1 year" {
		t.Fatalf("plex: first seen %v, birthday %q", p.FirstSeen, p.Birthday)
	}
	if d, _ := e.Fish("db"); d.Birthday != "" {
		t.Errorf("db has a birthday on its first day: %q", d.Birthday)
	}
	e.Birthdays(ctx)
	e.Birthdays(ctx) // once a day only
	n := 0
	for _, k := range journalKinds(t, st) {
		if k == "birthday:plex" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("birthday entries: %d (%v)", n, journalKinds(t, st))
	}

	// A biography from rollups: today's samples become a daily row.
	st.AddSamples(ctx, time.Now().Add(-2*time.Minute), map[string]store.Sample{"plex": {CPU: 30, Mem: 3 << 30}, "db": {CPU: 1, Mem: 64 << 20}})
	e.rollup(ctx, 1)
	b, ok, err := e.Bio(ctx, "plex")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if len(b.Days) == 0 || b.Birthday != "1 year" || b.Lifetime.PeakMem != 3<<30 {
		t.Errorf("bio: %+v", b)
	}
	if _, ok, _ := e.Bio(ctx, "nobody"); ok {
		t.Error("bio for a stranger")
	}
}

func TestEditionAndAsk(t *testing.T) {
	ctx := context.Background()
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "plex", "running", "Up 2 hours"))
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{StatsInterval: 10 * time.Second, ShowStopped: true})
	e.refresh(ctx, nil)
	f.set(ctr("1", "plex", "exited", "Exited (0) 1 second ago"))
	e.refresh(ctx, nil)
	if err := st.AddMood(ctx, time.Now(), 77); err != nil {
		t.Fatal(err)
	}

	ed, err := e.Edition(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if !ed.Today || ed.Events != 1 || ed.Clarity.Avg != 77 || len(ed.Daytime)+len(ed.Overnight) != 1 {
		t.Errorf("edition: today %v events %d clarity %+v headline %q", ed.Today, ed.Events, ed.Clarity, ed.Headline)
	}
	if _, err := e.Edition(ctx, "24/12/2026"); err == nil {
		t.Error("bad date accepted")
	}
	if old, err := e.Edition(ctx, "2020-01-01"); err != nil || old.Events != 0 || old.Today {
		t.Errorf("old edition: %+v %v", old, err)
	}

	a, err := e.Ask(ctx, "is anyone down?")
	if err != nil || a.Intent != "condition" || len(a.Fish) != 1 || a.Fish[0] != "plex" {
		t.Errorf("ask: %+v %v", a, err)
	}
}

// Seen on the NAS: Docker marks a container "dead" while it removes it, and
// Compose renames the old container "<id>_name" while it recreates a service.
// Neither is news.
func TestEngineRemovalAndRecreateAreQuiet(t *testing.T) {
	ctx := context.Background()
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	f.set(ctr("1", "beaver", "running", "Up 2 hours"), ctr("2", "proxy", "running", "Up 2 hours"))
	e, st := newEngine(t, filepath.Join(t.TempDir(), "t.db"), f, Config{ShowStopped: true})
	e.refresh(ctx, nil)

	// docker rm -f beaver, caught mid-removal; compose recreates proxy: the
	// old one renamed, then the new one beside it, then the old one gone.
	old := func(state, status string) docker.Container {
		c := ctr("2", "cd67feab5039_proxy", state, status)
		c.Image, c.ImageID = "proxy:latest", "img-proxy" // same image, new name
		return c
	}
	f.set(ctr("1", "beaver", "dead", "Dead"), old("running", "Up 2 hours"))
	e.refresh(ctx, nil)
	f.set(old("exited", "Exited (0) 1 second ago"), ctr("3", "proxy", "running", "Up Less than a second"))
	e.refresh(ctx, nil)
	f.set(ctr("3", "proxy", "running", "Up 1 second"))
	e.refresh(ctx, nil)

	got := strings.Join(journalKinds(t, st), " ")
	for _, bad := range []string{"died:beaver", "cd67feab5039"} {
		if strings.Contains(got, bad) {
			t.Errorf("journal has %q: %s", bad, got)
		}
	}
	for _, bad := range []string{"vanished:proxy", "returned:proxy", "napping:proxy"} {
		if strings.Contains(got, bad) {
			t.Errorf("journal has %q: %s", bad, got)
		}
	}
	for _, want := range []string{"vanished:beaver", "reborn:proxy"} {
		if !strings.Contains(got, want) {
			t.Errorf("journal lacks %q: %s", want, got)
		}
	}
	if fi, ok := e.Fish("beaver"); ok && fi.Restarts != 0 {
		t.Errorf("a removal isn't an incident: %d", fi.Restarts)
	}
}

func TestUndoComposeRename(t *testing.T) {
	got := undoComposeRename([]docker.Container{
		ctr("1", "cd67feab5039_plex", "running", ""),  // alone: keeps its real name
		ctr("2", "0123456789ab_sonarr", "exited", ""), // the new sonarr is here: dropped
		ctr("3", "sonarr", "running", ""),
		ctr("4", "pi:fedcba987654_db", "running", ""), // extra hosts too
		ctr("5", "my_app", "running", ""),             // an ordinary underscore
		ctr("6", "deadbeef_short", "running", ""),     // not 12 hex digits
	})
	var names []string
	for _, c := range got {
		names = append(names, c.Name())
	}
	if strings.Join(names, " ") != "plex sonarr pi:db my_app deadbeef_short" {
		t.Fatalf("names = %v", names)
	}
}

func TestEngineFirstSeenIsNoLaterThanCreated(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	f := &fake{inspects: map[string]docker.Inspect{}, stats: map[string]docker.Stats{}}
	created := time.Now().Add(-8 * 24 * time.Hour).Truncate(time.Second)
	plex := ctr("1", "plex", "running", "Up 8 days")
	plex.Created = created.Unix()
	spare := ctr("2", "sonarr-travel", "created", "Created")
	spare.Created = time.Now().Add(-3 * 24 * time.Hour).Unix()
	f.set(plex, spare)
	e, _ := newEngine(t, path, f, Config{ShowStopped: true})
	e.refresh(ctx, nil)
	fi, _ := e.Fish("plex")
	if !fi.FirstSeen.Equal(created) {
		t.Fatalf("firstSeen = %v, want the container's creation %v", fi.FirstSeen, created)
	}
	// It's remembered, so a restart of Tidepool keeps it.
	e2, _ := newEngine(t, path, f, Config{ShowStopped: true})
	e2.refresh(ctx, nil)
	if fi, _ := e2.Fish("plex"); !fi.FirstSeen.Equal(created) {
		t.Fatalf("after restart firstSeen = %v", fi.FirstSeen)
	}
	// Created three days ago and never started: asleep, not hatching.
	if fi, _ := e2.Fish("sonarr-travel"); fi.Condition != tank.CondSleeping {
		t.Fatalf("never-started container: %s", fi.Condition)
	}
	if c := e2.Snapshot().Counts; c.Sleeping != 1 {
		t.Fatalf("it should count as napping: %+v", c)
	}
}
