// Package demo is a pretend Docker daemon. It lets you explore Tidepool (or
// take screenshots) without giving it any Docker access: a believable homelab
// whose creatures get busy, catch colds, crash, update and recover.
package demo

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/MattHbrook/Tidepool/internal/docker"
	"github.com/MattHbrook/Tidepool/internal/ha"
)

type box struct {
	c         docker.Container
	health    string // "", healthy, unhealthy, starting
	baseCPU   float64
	baseMem   float64 // MB
	cpuTotal  uint64
	exitCode  int
	oom       bool
	startedAt time.Time
	restarts  int
	rx, tx    uint64
	until     time.Time // when a temporary condition ends
	lastStat  time.Time
	limitMB   float64 // configured memory limit; 0 = none
	leakMBh   float64 // memory growth per hour of uptime (a slow leak)
	policy    string  // restart policy
	healthOut string  // last healthcheck output
	finished  time.Time
}

// healthFailures are realistic outputs of failing healthchecks.
var healthFailures = []string{
	"curl: (7) Failed to connect to localhost port 2283 after 0 ms: Connection refused",
	"wget: server returned error: HTTP/1.1 503 Service Unavailable",
	"Health check exceeded timeout (30s)",
	"OCI runtime exec failed: exec failed: unable to start container process: exec: \"curl\": executable file not found in $PATH",
}

// limits gives a few creatures memory limits, and one a slow leak, so the
// doctor has something to say in demo mode.
var limits = map[string]struct{ limitMB, leakMBh float64 }{
	"immich_machine_learning": {2048, 14},
	"plex":                    {2048, 0},
	"homeassistant":           {1024, 0},
	"recipes":                 {192, 0}, // sits just over 90%: tight
}

// Source implements docker.Source with simulated containers.
type Source struct {
	mu     sync.Mutex
	boxes  []*box
	rng    *rand.Rand
	events chan docker.Event
	seq    int
	tick   time.Duration
	clock  func() time.Time // stats clock; tests can step it
	born   time.Time        // when this pretend homelab was created
}

type spec struct {
	name, image, project string
	cpu, mem             float64
	health               bool
	state                string
}

var homelab = []spec{
	{"plex", "linuxserver/plex:latest", "media", 18, 900, false, "running"},
	{"jellyfin", "lscr.io/linuxserver/jellyfin:latest", "media", 6, 520, false, "running"},
	{"sonarr", "lscr.io/linuxserver/sonarr:latest", "arr", 2, 260, false, "running"},
	{"radarr", "lscr.io/linuxserver/radarr:latest", "arr", 2, 240, false, "running"},
	{"prowlarr", "lscr.io/linuxserver/prowlarr:latest", "arr", 1, 150, false, "running"},
	{"qbittorrent", "lscr.io/linuxserver/qbittorrent:latest", "arr", 9, 380, false, "running"},
	{"immich_server", "ghcr.io/immich-app/immich-server:release", "immich", 4, 700, true, "running"},
	{"immich_machine_learning", "ghcr.io/immich-app/immich-machine-learning:release", "immich", 3, 1400, true, "running"},
	{"immich_postgres", "ghcr.io/immich-app/postgres:14", "immich", 1.5, 300, true, "running"},
	{"immich_redis", "docker.io/valkey/valkey:9", "immich", 0.4, 20, true, "running"},
	{"homeassistant", "ghcr.io/home-assistant/home-assistant:stable", "home", 5, 620, false, "running"},
	{"mosquitto", "eclipse-mosquitto:2-alpine", "home", 0.3, 12, false, "running"},
	{"govee2mqtt", "ghcr.io/wez/govee2mqtt:latest", "home", 0.5, 30, false, "running"},
	{"music-assistant", "ghcr.io/music-assistant/server:latest", "home", 2, 310, false, "running"},
	{"cloudflared", "cloudflare/cloudflared:latest", "", 0.8, 35, false, "running"},
	{"gluetun", "qmcgaw/gluetun:latest", "arr", 1.2, 45, true, "running"},
	{"uptime-kuma", "louislam/uptime-kuma:latest", "", 1.5, 140, true, "running"},
	{"dozzle", "amir20/dozzle:latest", "", 0.2, 25, true, "running"},
	{"audiobookshelf", "ghcr.io/advplyr/audiobookshelf:latest", "", 0.6, 160, false, "running"},
	{"syncthing", "syncthing/syncthing:latest", "", 1, 90, true, "running"},
	{"recipes", "vabene1111/recipes:latest", "", 0.4, 210, false, "running"},
	{"tautulli", "lscr.io/linuxserver/tautulli:latest", "media", 0.7, 110, false, "running"},
	{"pihole", "pihole/pihole:latest", "", 0.9, 80, true, "running"},
	{"old-wiki", "requarks/wiki:2", "", 0, 0, false, "exited"},
	{"nightly-backup", "restic/restic:latest", "", 0, 0, false, "exited"},
}

// New creates a simulated daemon. tick controls how fast the story moves.
func New(seed uint64, tick time.Duration) *Source {
	if tick <= 0 {
		tick = 4 * time.Second
	}
	s := &Source{
		rng:    rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		events: make(chan docker.Event, 64),
		tick:   tick,
		clock:  time.Now,
	}
	now := time.Now()
	s.born = now
	for i, sp := range homelab {
		b := &box{
			c: docker.Container{
				// Stable IDs, so restarting Tidepool doesn't look like every
				// container was recreated.
				ID:      stableID("container:" + sp.name),
				Names:   []string{"/" + sp.name},
				Image:   sp.image,
				ImageID: "sha256:" + stableID("image:" + sp.image)[:32],
				State:   sp.state,
				Created: now.Add(-time.Duration(i+3) * 24 * time.Hour).Unix(),
				Labels:  map[string]string{},
			},
			baseCPU:   sp.cpu,
			baseMem:   sp.mem,
			startedAt: now.Add(-time.Duration(1+s.rng.IntN(400)) * time.Hour),
		}
		if sp.project != "" {
			b.c.Labels["com.docker.compose.project"] = sp.project
			b.c.Labels["com.docker.compose.service"] = sp.name
		}
		if sp.health {
			b.health = "healthy"
		}
		b.policy = "unless-stopped"
		if l, ok := limits[sp.name]; ok {
			b.limitMB, b.leakMBh = l.limitMB, l.leakMBh
		}
		switch sp.name {
		case "old-wiki":
			b.exitCode = 1
			b.policy = "no"
			b.finished = now.Add(-41 * 24 * time.Hour)
		case "nightly-backup":
			b.policy = "no"
			b.finished = now.Add(-5 * time.Hour)
		case "immich_machine_learning":
			// Long enough ago for the leak to show.
			b.startedAt = now.Add(-30 * time.Hour)
		}
		s.boxes = append(s.boxes, b)
	}
	return s
}

func stableID(seed string) string {
	h := fnv.New64a()
	out := ""
	for i := 0; i < 4; i++ {
		_, _ = h.Write([]byte(seed))
		out += fmt.Sprintf("%016x", h.Sum64())
	}
	return out
}

func (s *Source) newID() string {
	s.seq++
	return fmt.Sprintf("%016x%016x%016x%016x", s.rng.Uint64(), s.rng.Uint64(), s.rng.Uint64(), uint64(s.seq))
}

func (s *Source) newImageID() string {
	return fmt.Sprintf("sha256:%016x%016x", s.rng.Uint64(), s.rng.Uint64())
}

// Run drives the story until ctx is cancelled.
func (s *Source) Run(ctx context.Context) {
	t := time.NewTicker(s.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.step()
		}
	}
}

func (s *Source) emit(b *box, action string) {
	select {
	case s.events <- docker.Event{Type: "container", Action: action, Actor: struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	}{ID: b.c.ID, Attributes: map[string]string{"name": b.c.Name()}}, TimeNano: time.Now().UnixNano()}:
	default:
	}
}

// step advances the simulation: settles temporary conditions and, now and
// then, starts a new little drama.
func (s *Source) step() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, b := range s.boxes {
		if b.until.IsZero() || now.Before(b.until) {
			continue
		}
		b.until = time.Time{}
		switch {
		case b.c.State == "running" && b.health == "unhealthy":
			b.health = "healthy"
			s.emit(b, "health_status: healthy")
		case b.c.State == "running" && b.health == "starting":
			b.health = "healthy"
			s.emit(b, "health_status: healthy")
		case b.c.State == "exited":
			b.c.State = "running"
			b.startedAt = now
			b.oom = false
			b.exitCode = 0
			s.emit(b, "start")
		case b.c.State == "restarting":
			b.c.State = "running"
			b.startedAt = now
			s.emit(b, "start")
		}
	}
	if s.rng.Float64() > 0.18 {
		return
	}
	// Pick a running, non-busy victim.
	var cands []*box
	for _, b := range s.boxes {
		// The leaker keeps leaking: a restart would hide the story.
		if b.c.State == "running" && b.until.IsZero() && b.leakMBh == 0 {
			cands = append(cands, b)
		}
	}
	if len(cands) == 0 {
		return
	}
	b := cands[s.rng.IntN(len(cands))]
	switch r := s.rng.Float64(); {
	case r < 0.25 && b.health != "":
		b.health = "unhealthy"
		b.healthOut = healthFailures[s.rng.IntN(len(healthFailures))]
		b.until = now.Add(time.Duration(20+s.rng.IntN(40)) * time.Second)
		s.emit(b, "health_status: unhealthy")
	case r < 0.45:
		b.startedAt = now
		b.restarts++
		s.emit(b, "restart")
	case r < 0.6:
		// Image update: recreate with a new ID and image.
		b.c.ID = s.newID()
		b.c.ImageID = s.newImageID()
		b.startedAt = now
		if b.health != "" {
			b.health = "starting"
			b.until = now.Add(15 * time.Second)
		}
		s.emit(b, "create")
	case r < 0.72:
		b.c.State = "exited"
		b.exitCode = 137
		b.oom = s.rng.IntN(2) == 0
		b.finished = now
		b.until = now.Add(time.Duration(15+s.rng.IntN(30)) * time.Second)
		s.emit(b, "die")
	case r < 0.8:
		b.c.State = "restarting"
		b.until = now.Add(12 * time.Second)
		s.emit(b, "die")
	default:
		// A burst of work: transcode, library scan, ML job...
		b.until = now.Add(30 * time.Second)
		b.baseCPU *= 6
		go func(b *box, base float64) {
			time.Sleep(30 * time.Second)
			s.mu.Lock()
			b.baseCPU = base
			s.mu.Unlock()
		}(b, b.baseCPU/6)
	}
}

func (b *box) status(now time.Time) string {
	switch b.c.State {
	case "running":
		up := "Up " + humanDur(now.Sub(b.startedAt))
		switch b.health {
		case "healthy":
			return up + " (healthy)"
		case "unhealthy":
			return up + " (unhealthy)"
		case "starting":
			return up + " (health: starting)"
		}
		return up
	case "exited":
		ago := time.Hour
		if !b.finished.IsZero() {
			ago = now.Sub(b.finished)
		}
		return fmt.Sprintf("Exited (%d) %s ago", b.exitCode, humanDur(ago))
	case "restarting":
		return fmt.Sprintf("Restarting (%d) 1 second ago", b.exitCode)
	}
	return b.c.State
}

func humanDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "a few seconds"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

// List implements docker.Source.
func (s *Source) List(context.Context) ([]docker.Container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	out := make([]docker.Container, 0, len(s.boxes))
	for _, b := range s.boxes {
		c := b.c
		c.Status = b.status(now)
		out = append(out, c)
	}
	return out, nil
}

func (s *Source) find(id string) *box {
	for _, b := range s.boxes {
		if b.c.ID == id {
			return b
		}
	}
	return nil
}

// Inspect implements docker.Source.
func (s *Source) Inspect(_ context.Context, id string) (docker.Inspect, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.find(id)
	if b == nil {
		return docker.Inspect{}, fmt.Errorf("no such container: %s", id)
	}
	var in docker.Inspect
	in.ID = b.c.ID
	in.RestartCount = b.restarts
	in.State.Status = b.c.State
	in.State.Running = b.c.State == "running"
	in.State.Restarting = b.c.State == "restarting"
	in.State.ExitCode = b.exitCode
	in.State.OOMKilled = b.oom
	in.State.StartedAt = b.startedAt.UTC().Format(time.RFC3339Nano)
	if !b.finished.IsZero() {
		in.State.FinishedAt = b.finished.UTC().Format(time.RFC3339Nano)
	}
	in.HostConfig.Memory = int64(b.limitMB * 1024 * 1024)
	in.HostConfig.RestartPolicy.Name = b.policy
	if b.health != "" {
		in.State.Health = &docker.Health{Status: b.health}
		out := "OK"
		if b.health == "unhealthy" {
			out = b.healthOut
			in.State.Health.FailingStreak = 3
		}
		in.State.Health.Log = []docker.HealthRun{{ExitCode: map[bool]int{true: 1, false: 0}[b.health == "unhealthy"], Output: out}}
	}
	return in, nil
}

// Stats implements docker.Source. CPU counters advance according to each
// container's base load plus a gentle, per-container wobble.
func (s *Source) Stats(_ context.Context, id string) (docker.Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.find(id)
	if b == nil || b.c.State != "running" {
		return docker.Stats{}, fmt.Errorf("not running")
	}
	now := s.clock()
	const ncpu = 4
	t := float64(now.UnixMilli()) / 1000
	phase := float64(len(b.c.Names[0]))
	wobble := 0.6 + 0.4*math.Sin(t/7+phase) + 0.3*s.rng.Float64()
	cpu := b.baseCPU * wobble // percent of one core
	// System CPU time is wall-clock time × cores; container usage advances
	// by its simulated load over the time since its last sample.
	dt := time.Second
	if !b.lastStat.IsZero() {
		dt = now.Sub(b.lastStat)
	}
	b.lastStat = now
	sys := uint64(now.UnixNano()) * ncpu
	b.cpuTotal += uint64(cpu / 100 * float64(dt))
	memMB := b.baseMem*(0.92+0.08*math.Sin(t/30+phase)) + b.leakMBh*now.Sub(b.startedAt).Hours()
	if b.limitMB > 0 {
		memMB = math.Min(memMB, b.limitMB*0.97)
	}
	mem := memMB * 1024 * 1024
	b.rx += uint64((b.baseCPU + 1) * 9000 * (0.5 + s.rng.Float64()))
	b.tx += uint64((b.baseCPU + 1) * 4000 * (0.5 + s.rng.Float64()))

	var st docker.Stats
	st.Read = now
	st.CPUStats.CPUUsage.TotalUsage = b.cpuTotal
	st.CPUStats.SystemUsage = sys
	st.CPUStats.OnlineCPUs = ncpu
	st.MemoryStats.Usage = uint64(mem)
	st.MemoryStats.Limit = 16 << 30
	if b.limitMB > 0 {
		st.MemoryStats.Limit = uint64(b.limitMB * 1024 * 1024)
	}
	st.PidsStats.Current = uint64(5 + len(b.c.Image)%40)
	st.Networks = map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	}{"eth0": {RxBytes: b.rx, TxBytes: b.tx}}
	return st, nil
}

// Info implements docker.Source.
func (s *Source) Info(context.Context) (docker.Info, error) {
	return docker.Info{
		Name: "demo-nas", NCPU: 4, MemTotal: 16 << 30, ServerVersion: "29.0.0-demo",
		OperatingSystem: "Tidepool demo reef", Architecture: "x86_64",
	}, nil
}

// Ping implements docker.Source.
func (s *Source) Ping(context.Context) error { return nil }

// Events implements docker.Source.
func (s *Source) Events(ctx context.Context) (<-chan docker.Event, <-chan error) {
	out := make(chan docker.Event)
	errs := make(chan error, 1)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			case ev := <-s.events:
				select {
				case out <- ev:
				case <-ctx.Done():
					errs <- ctx.Err()
					return
				}
			}
		}
	}()
	return out, errs
}

var demoLogLines = []string{
	"GET /api/v1/status 200 3ms",
	"health check passed",
	"scheduled job finished in %dms",
	"cache hit ratio %d%%",
	"worker %d picked up a task",
	"refreshing library: %d items scanned",
	"connection from 172.18.0.%d accepted",
	"WARN slow request: %dms",
}

// Logs implements docker.LogSource with made-up but plausible output: a
// backlog of `tail` lines, then a new line every few seconds while following.
func (s *Source) Logs(ctx context.Context, id string, tail int, follow bool) (<-chan docker.LogLine, <-chan error) {
	lines := make(chan docker.LogLine, 16)
	errs := make(chan error, 1)
	s.mu.Lock()
	b := s.find(id)
	name, running := "", false
	if b != nil {
		name, running = b.c.Name(), b.c.State == "running"
	}
	s.mu.Unlock()
	h := fnv.New64a()
	h.Write([]byte(id))
	rng := rand.New(rand.NewPCG(h.Sum64(), 7))
	line := func(t time.Time) docker.LogLine {
		f := demoLogLines[rng.IntN(len(demoLogLines))]
		text := f
		if n := countVerbs(f); n > 0 {
			text = fmt.Sprintf(f, rng.IntN(240)+2)
		}
		stream := "stdout"
		if text[:4] == "WARN" {
			stream = "stderr"
		}
		return docker.LogLine{Time: t, Stream: stream, Text: name + ": " + text}
	}
	go func() {
		defer close(lines)
		if b == nil {
			errs <- fmt.Errorf("no such container: %s", id)
			return
		}
		now := time.Now()
		for i := tail; i > 0; i-- {
			select {
			case lines <- line(now.Add(-time.Duration(i) * 7 * time.Second)):
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			}
		}
		if !follow || !running {
			errs <- nil
			return
		}
		for {
			select {
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			case <-time.After(time.Duration(1500+rng.IntN(4000)) * time.Millisecond):
				select {
				case lines <- line(time.Now()):
				case <-ctx.Done():
					errs <- ctx.Err()
					return
				}
			}
		}
	}()
	return lines, errs
}

func countVerbs(f string) int {
	n := 0
	for i := 0; i < len(f)-1; i++ {
		if f[i] == '%' && f[i+1] == 'd' {
			n++
		}
	}
	return n
}

// Music pretends a speaker is playing: a few minutes of each track, with a
// short quiet spell between them, so the demo tank shows the music feature.
func Music(ctx context.Context, set func(*ha.Track)) {
	tracks := []ha.Track{
		{Title: "Tidal Drift", Artist: "The Kelp Collective", Album: "Low Tide"},
		{Title: "Bioluminescence", Artist: "Coral Static", Album: "Night Dive"},
		{Title: "Bubble Logic", Artist: "Anemone & Friends"},
		{Title: "Undertow Waltz", Artist: "Saltwater Strings", Album: "Fathoms"},
	}
	for i := 0; ; i++ {
		t := tracks[i%len(tracks)]
		t.Entity, t.Player = "media_player.demo_kitchen", "Kitchen speaker"
		t.BPM = ha.GuessBPM(t.Title, t.Artist)
		set(&t)
		if !sleep(ctx, 3*time.Minute) {
			return
		}
		set(nil)
		if !sleep(ctx, 40*time.Second) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Decor pretends a few Home Assistant entities live on the reef: lights that
// switch, a door that opens now and then, people coming and going.
func Decor(ctx context.Context, set func([]ha.Decor)) {
	items := []ha.Decor{
		{Entity: "light.kitchen", Name: "Kitchen lights", Kind: ha.DecorAnemone, Color: []int{255, 170, 90}},
		{Entity: "light.office_strip", Name: "Office strip", Kind: ha.DecorAnemone, Color: []int{120, 90, 255}},
		{Entity: "binary_sensor.front_door", Name: "Front door", Kind: ha.DecorClam},
		{Entity: "lock.back_door", Name: "Back door lock", Kind: ha.DecorClam},
		{Entity: "person.alex", Name: "Alex", Kind: ha.DecorHermit},
		{Entity: "person.sam", Name: "Sam", Kind: ha.DecorHermit},
		{Entity: "sensor.living_room_temperature", Name: "Living room", Kind: ha.DecorWater},
		{Entity: "switch.aquarium_pump", Name: "Aquarium pump", Kind: ha.DecorGlass},
	}
	for i := 0; ; i++ {
		out := make([]ha.Decor, len(items))
		for j, d := range items {
			on := (i/(j+2))%2 == 0
			d.Active = on
			switch d.Kind {
			case ha.DecorAnemone:
				d.State = map[bool]string{true: "on", false: "off"}[on]
			case ha.DecorClam:
				if d.Entity == "lock.back_door" {
					d.State = map[bool]string{true: "unlocked", false: "locked"}[on]
				} else {
					d.State = map[bool]string{true: "open", false: "closed"}[on]
				}
			case ha.DecorHermit:
				d.State = map[bool]string{true: "home", false: "away"}[on]
			case ha.DecorWater:
				d.Value = 19 + float64(i%6)
				d.Active = true
				d.State = fmt.Sprintf("%.1f °C", d.Value)
			default:
				d.State = map[bool]string{true: "on", false: "off"}[on]
			}
			out[j] = d
		}
		set(out)
		if !sleep(ctx, 20*time.Second) {
			return
		}
	}
}
