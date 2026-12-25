// Package engine keeps the tank alive: it polls Docker, listens to its event
// stream, samples stats, narrates changes into the journal and fans snapshots
// out to every connected browser.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/docker"
	"github.com/MattHbrook/Tidepool/internal/ha"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Config tunes the engine.
type Config struct {
	PollInterval     time.Duration // how often to list containers
	StatsInterval    time.Duration // how often to sample CPU/memory
	StatsConcurrency int
	Hide             []string // glob patterns of container names to leave out
	ShowStopped      bool     // include stopped containers (sleeping fish, ghosts)
	SampleRetention  time.Duration
	JournalRetention time.Duration
	TankName         string
	Demo             bool
	NoDoctor         bool // don't run Dr. Tidepool's rounds
	QuoteHealth      bool // let diagnoses quote healthcheck output (TIDEPOOL_LOGS)
	// FirstSeen, if set, backdates creatures the tank meets for the first
	// time (demo mode gives its pretend homelab a history).
	FirstSeen func(name string) time.Time
}

// Host describes the machine the tank lives on.
type Host struct {
	Name          string `json:"name"`
	NCPU          int    `json:"ncpu"`
	MemTotal      int64  `json:"memTotal"`
	DockerVersion string `json:"dockerVersion"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
}

// Zone is one Docker host's part of the tank.
type Zone struct {
	Host   string    `json:"host"`  // "" for the main host
	Label  string    `json:"label"` // display name
	Up     bool      `json:"up"`
	Error  string    `json:"error,omitempty"`
	Mood   tank.Mood `json:"mood"`
	Counts Counts    `json:"counts"`
}

// hosted is implemented by sources that span several Docker hosts.
type hosted interface{ HostStates() []docker.HostState }

// Counts summarise the tank population.
type Counts struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Sick     int `json:"sick"`
	Sleeping int `json:"sleeping"`
	Ghosts   int `json:"ghosts"`
}

// Snapshot is the complete state the UI renders.
type Snapshot struct {
	TankName  string      `json:"tankName"`
	Host      Host        `json:"host"`
	Mood      tank.Mood   `json:"mood"`
	Counts    Counts      `json:"counts"`
	Fish      []tank.Fish `json:"fish"`
	UpdatedAt time.Time   `json:"updatedAt"`
	Connected bool        `json:"connected"`
	Error     string      `json:"error,omitempty"`
	Demo      bool        `json:"demo"`
	CPUTotal  float64     `json:"cpuTotal"`        // sum of all creatures' CPU%
	MemTotal  uint64      `json:"memTotal"`        // sum of working sets
	Music     *ha.Track   `json:"music,omitempty"` // what's playing, if Home Assistant is set up
	Decor     []ha.Decor  `json:"decor,omitempty"` // Home Assistant entities shown as scenery
	Zones     []Zone      `json:"zones,omitempty"` // one per Docker host, when there are several
}

// Update is pushed to subscribers.
type Update struct {
	Snapshot *Snapshot
	Entries  []tank.Entry
}

type statState struct {
	total, system uint64
	rx, tx        uint64
	at            time.Time
	cpu           float64
	mem, limit    uint64
	rxRate        float64
	txRate        float64
	pids          uint64
}

type listState struct {
	state, health string
}

// Engine is safe for concurrent use.
type Engine struct {
	src    docker.Source
	st     *store.Store
	cfg    Config
	log    *slog.Logger
	notify func(tank.Entry)
	now    func() time.Time

	mu         sync.RWMutex
	host       Host
	records    map[string]store.FishRecord
	inspects   map[string]docker.Inspect // by container ID
	lastList   map[string]listState      // by container ID
	lastUp     map[string]time.Duration  // approximate uptime from the list, by container ID
	containers []docker.Container
	stats      map[string]*statState // by container ID
	snap       Snapshot
	connected  bool
	lastErr    string
	bootstrap  bool
	filled     bool
	lastSample time.Time
	lastMood   time.Time // last water clarity reading saved (for the Times)
	music      *ha.Track
	decor      []ha.Decor

	refreshMu sync.Mutex  // serialises refresh passes
	infoBusy  atomic.Bool // an info refresh is in flight

	subMu sync.Mutex
	subs  map[chan Update]struct{}

	kick chan string

	diags      map[string]*openDiag // open diagnoses by key+code
	doctorAt   time.Time
	doctorKick chan struct{}
	roundsMu   sync.Mutex // one round at a time
	heaviest   string     // most memory on average over 30 days
}

// New creates an engine. notify may be nil.
func New(src docker.Source, st *store.Store, cfg Config, log *slog.Logger, notify func(tank.Entry)) *Engine {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	if cfg.StatsInterval <= 0 {
		cfg.StatsInterval = 10 * time.Second
	}
	if cfg.StatsConcurrency <= 0 {
		cfg.StatsConcurrency = 6
	}
	if cfg.TankName == "" {
		cfg.TankName = "Tidepool"
	}
	if log == nil {
		log = slog.Default()
	}
	return &Engine{
		src: src, st: st, cfg: cfg, log: log, notify: notify, now: time.Now,
		inspects: map[string]docker.Inspect{},
		lastList: map[string]listState{},
		lastUp:   map[string]time.Duration{},
		stats:    map[string]*statState{},
		subs:     map[chan Update]struct{}{},
		kick:     make(chan string, 256),

		diags:      map[string]*openDiag{},
		doctorKick: make(chan struct{}, 1),
	}
}

// Snapshot returns the current tank state.
func (e *Engine) Snapshot() Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s := e.snap
	s.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	return s
}

// Fish returns one creature by key.
func (e *Engine) Fish(key string) (tank.Fish, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, f := range e.snap.Fish {
		if f.Key == key {
			return f, true
		}
	}
	return tank.Fish{}, false
}

// Connected reports whether the last Docker call succeeded.
func (e *Engine) Connected() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.connected
}

// Subscribe returns a channel of updates; call cancel when done.
func (e *Engine) Subscribe() (<-chan Update, func()) {
	ch := make(chan Update, 16)
	e.subMu.Lock()
	e.subs[ch] = struct{}{}
	e.subMu.Unlock()
	return ch, func() {
		e.subMu.Lock()
		if _, ok := e.subs[ch]; ok {
			delete(e.subs, ch)
			close(ch)
		}
		e.subMu.Unlock()
	}
}

func (e *Engine) publish(u Update) {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	for ch := range e.subs {
		select {
		case ch <- u:
		default: // slow client: drop; it will catch up on the next snapshot
		}
	}
}

// Run blocks until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	recs, err := e.st.LoadFish(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.records = recs
	e.bootstrap = len(recs) == 0
	e.mu.Unlock()

	e.loadDiagnoses(ctx)
	e.refreshInfo(ctx)
	e.refresh(ctx, nil)
	e.sampleStats(ctx)

	go e.watchEvents(ctx)
	if !e.cfg.NoDoctor {
		go e.runDoctor(ctx)
	}
	go e.runBio(ctx)

	poll := time.NewTicker(e.cfg.PollInterval)
	defer poll.Stop()
	statsT := time.NewTicker(e.cfg.StatsInterval)
	defer statsT.Stop()
	infoT := time.NewTicker(5 * time.Minute)
	defer infoT.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	e.prune(ctx)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
			e.refresh(ctx, nil)
		case <-statsT.C:
			e.sampleStats(ctx)
		case <-infoT.C:
			// Off the main loop: a slow host must not hold up polling.
			if e.infoBusy.CompareAndSwap(false, true) {
				go func() { defer e.infoBusy.Store(false); e.refreshInfo(ctx) }()
			}
		case <-prune.C:
			e.prune(ctx)
		case id := <-e.kick:
			// Debounce: gather everything that arrives in a short window.
			dirty := map[string]bool{id: true}
			timer := time.NewTimer(400 * time.Millisecond)
		gather:
			for {
				select {
				case more := <-e.kick:
					dirty[more] = true
				case <-timer.C:
					break gather
				case <-ctx.Done():
					timer.Stop()
					return nil
				}
			}
			e.refresh(ctx, dirty)
		}
	}
}

func (e *Engine) prune(ctx context.Context) {
	if err := e.st.Prune(ctx, e.now(), e.cfg.SampleRetention, e.cfg.JournalRetention); err != nil {
		e.log.Warn("prune failed", "err", err)
	}
}

func (e *Engine) refreshInfo(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := e.src.Info(cctx)
	if err != nil {
		e.log.Warn("docker info failed", "err", err)
		return
	}
	e.mu.Lock()
	e.host = Host{
		Name: info.Name, NCPU: info.NCPU, MemTotal: info.MemTotal,
		DockerVersion: info.ServerVersion, OS: info.OperatingSystem, Arch: info.Architecture,
	}
	e.mu.Unlock()
}

func (e *Engine) watchEvents(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		events, errs := e.src.Events(ctx)
		started := time.Now()
		for ev := range events {
			switch ev.Action {
			case "exec_create", "exec_start", "exec_die", "top", "attach", "resize", "export", "commit", "archive-path", "extract-to-dir", "copy":
				continue // noise
			}
			if strings.HasPrefix(ev.Action, "exec_") {
				continue
			}
			select {
			case e.kick <- ev.Actor.ID:
			default:
			}
		}
		err := <-errs
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			// A long-lived stream ending is routine: socket proxies such as
			// tecnativa's HAProxy recycle idle connections every 10 minutes.
			// Polling covers the moment it takes to reconnect.
			backoff = time.Second
			e.log.Debug("docker event stream recycled; reconnecting", "err", err)
		} else {
			e.log.Warn("docker event stream ended; reconnecting", "err", err, "in", backoff)
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// composeTemp matches the name Compose gives the old container for a moment
// while it recreates a service ("3f2a9c1b7d4e_plex").
var composeTemp = regexp.MustCompile(`^([a-z0-9][a-z0-9_-]*:)?[0-9a-f]{12}_(.+)$`)

// undoComposeRename hides Compose's recreate dance. While it recreates a
// service it renames the old container "<id>_name", starts the new one, then
// removes the old. Taken literally that's a stranger hatching, the creature
// vanishing and coming back, and the stranger swimming away. Instead the old
// container keeps its real name until the new one appears, and then quietly
// steps aside.
func undoComposeRename(list []docker.Container) []docker.Container {
	names := make(map[string]bool, len(list))
	for _, c := range list {
		names[c.Name()] = true
	}
	out := list[:0:0]
	for _, c := range list {
		if m := composeTemp.FindStringSubmatch(c.Name()); m != nil {
			real := m[1] + m[2]
			if names[real] {
				continue // the new container is here: the old one is leaving
			}
			c.Names = append([]string{"/" + real}, c.Names...)
			names[real] = true
		}
		out = append(out, c)
	}
	return out
}

func (e *Engine) hidden(c docker.Container) bool {
	if strings.EqualFold(c.Labels["tidepool.hide"], "true") {
		return true
	}

	name := c.Name()
	_, bare := tank.SplitHost(name)
	for _, pat := range e.cfg.Hide {
		if ok, _ := path.Match(pat, name); ok {
			return true
		}
		// "plex" hides plex on every host; "mac:*" hides a whole host.
		if ok, _ := path.Match(pat, bare); ok && bare != name {
			return true
		}
	}
	return false
}

// refresh lists containers, inspects the ones that changed, narrates
// differences into the journal and publishes a new snapshot.
func (e *Engine) refresh(ctx context.Context, dirty map[string]bool) {
	e.refreshMu.Lock()
	defer e.refreshMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := e.src.List(cctx)
	if err != nil {
		e.setError(err)
		return
	}
	visible := list[:0:0]
	for _, c := range undoComposeRename(list) {
		if !e.hidden(c) {
			visible = append(visible, c)
		}
	}

	// Decide which containers need a (cheap, per-container) inspect.
	e.mu.RLock()
	var need []string
	for _, c := range visible {
		ls := listState{c.State, tank.HealthFromStatus(c.Status)}
		_, have := e.inspects[c.ID]
		// An uptime that went backwards means Docker restarted it between
		// two polls; catch that even when the event stream missed it. Best
		// effort: Docker's text is coarse ("Up 2 hours"), so a restart that
		// gets back to the same wording by the next poll still slips through.
		up, upOK := tank.UptimeFromStatus(c.Status)
		prevUp, hadUp := e.lastUp[c.ID]
		restarted := upOK && hadUp && up < prevUp
		if !have || dirty[c.ID] || e.lastList[c.ID] != ls || restarted {
			need = append(need, c.ID)
		}
	}
	e.mu.RUnlock()

	fresh := e.inspectMany(cctx, need)

	rc := e.loadRecent(e.now())
	e.mu.Lock()
	for id, in := range fresh {
		e.inspects[id] = in
	}
	alive := map[string]bool{}
	for _, c := range visible {
		alive[c.ID] = true
		e.lastList[c.ID] = listState{c.State, tank.HealthFromStatus(c.Status)}
		if up, ok := tank.UptimeFromStatus(c.Status); ok {
			e.lastUp[c.ID] = up
		} else {
			delete(e.lastUp, c.ID)
		}
	}
	for id := range e.inspects {
		if !alive[id] {
			delete(e.inspects, id)
			delete(e.lastList, id)
			delete(e.lastUp, id)
			delete(e.stats, id)
		}
	}
	e.containers = visible
	e.connected, e.lastErr = true, ""

	now := e.now()
	obs := e.observationsLocked(false)
	prev := make(map[string]tank.Memory, len(e.records))
	for k, r := range e.records {
		prev[k] = r.Memory
	}
	namer := e.namerLocked()
	entries := tank.Diff(prev, obs, now, e.bootstrap && !e.filled, namer)
	if e.bootstrap && !e.filled {
		entries = append([]tank.Entry{{
			Time: now, Key: "", Nickname: e.cfg.TankName, Kind: tank.KindFilled, Severity: tank.SevGood,
			Title: "The tank was filled", Detail: pluralize(len(obs), "creature moved in", "creatures moved in"),
		}}, entries...)
	}
	e.filled = true

	// Update remembered records.
	changed := []store.FishRecord{}
	seen := map[string]bool{}
	for _, o := range obs {
		seen[o.Name] = true
		nick, species := namer(o)
		r, ok := e.records[o.Name]
		if !ok {
			r.FirstSeen = now
			if e.cfg.FirstSeen != nil {
				if t := e.cfg.FirstSeen(o.Name); !t.IsZero() && t.Before(now) {
					r.FirstSeen = t // demo mode: creatures with a past
				}
			}
		}
		// A creature has lived here at least since Docker created it, even
		// if Tidepool only met it today.
		backdated := false
		if !o.Created.IsZero() && o.Created.Before(r.FirstSeen) {
			r.FirstSeen, backdated = o.Created, true
		}
		mem := tank.MemoryOf(o, nick, species)
		dirtyRec := !ok || backdated || r.Memory != mem || now.Sub(r.LastSeen) > 10*time.Minute
		r.Memory = mem
		for _, en := range entries {
			if en.Key != o.Name {
				continue
			}
			switch en.Kind {
			case tank.KindRestarted, tank.KindDied, tank.KindOverate:
				r.Restarts++
				dirtyRec = true
			case tank.KindMolted:
				r.Molts++
				dirtyRec = true
			}
		}
		if dirtyRec {
			r.LastSeen = now
			changed = append(changed, r)
		}
		e.records[o.Name] = r
	}
	for k, r := range e.records {
		if !seen[k] && !r.Memory.Gone {
			r.Memory.Gone = true
			r.LastSeen = now
			e.records[k] = r
			changed = append(changed, r)
		}
	}
	e.rebuildLocked(now, rc)
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()

	if err := e.st.SaveFish(ctx, changed); err != nil {
		e.log.Error("save fish", "err", err)
	}
	if err := e.st.AddEntries(ctx, entries); err != nil {
		e.log.Error("save journal", "err", err)
	}
	if len(entries) > 0 {
		// Mood depends on recent journal entries, so rebuild once more.
		rc = e.loadRecent(now)
		e.mu.Lock()
		e.rebuildLocked(now, rc)
		snap = e.snap
		snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
		e.mu.Unlock()
		for _, en := range entries {
			e.log.Info("journal", "fish", en.Key, "kind", en.Kind, "title", en.Title)
			if e.notify != nil {
				e.notify(en)
			}
		}
		select { // something happened: the doctor should take a look
		case e.doctorKick <- struct{}{}:
		default:
		}
	}
	e.publish(Update{Snapshot: &snap, Entries: entries})
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func (e *Engine) inspectMany(ctx context.Context, ids []string) map[string]docker.Inspect {
	out := map[string]docker.Inspect{}
	if len(ids) == 0 {
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, e.cfg.StatsConcurrency)
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			in, err := e.src.Inspect(ctx, id)
			if err != nil {
				e.log.Debug("inspect failed", "id", id, "err", err)
				return
			}
			mu.Lock()
			out[id] = in
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return out
}

func (e *Engine) setError(err error) {
	e.log.Warn("docker unreachable", "err", err)
	e.mu.Lock()
	e.connected, e.lastErr = false, err.Error()
	e.snap.Connected, e.snap.Error = false, err.Error()
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()
	e.publish(Update{Snapshot: &snap})
}

func (e *Engine) namerLocked() tank.Namer {
	return func(o tank.Observation) (string, string) {
		r := e.records[o.Name]
		f := tank.Derive(o, r.Nickname, r.FirstSeen, r.Restarts, r.Molts)
		if f.Host != "" {
			return f.Nickname + " (" + f.Host + ")", f.Species
		}
		return f.Nickname, f.Species
	}
}

// observationsLocked merges list, inspect and stats data. With visibleOnly,
// stopped containers are dropped when ShowStopped is off; the journal always
// sees everything so a stop is narrated as a stop, not a disappearance.
func (e *Engine) observationsLocked(visibleOnly bool) []tank.Observation {
	obs := make([]tank.Observation, 0, len(e.containers))
	now := e.now()
	for _, c := range e.containers {
		if visibleOnly && !e.cfg.ShowStopped && c.State != "running" && c.State != "restarting" && c.State != "paused" {
			continue
		}
		o := tank.Observation{
			ID: c.ID, Name: c.Name(), Image: c.Image, ImageID: c.ImageID,
			State: c.State, Status: c.Status, Labels: c.Labels,
			Health: tank.HealthFromStatus(c.Status), Seen: now,
		}
		if c.Created > 0 {
			o.Created = time.Unix(c.Created, 0)
		}
		if code, ok := tank.ExitCodeFromStatus(c.Status); ok {
			o.ExitCode = code
		}
		if in, ok := e.inspects[c.ID]; ok {
			if in.State.Health != nil {
				o.Health = in.State.Health.Status
			}
			if c.State == "exited" || c.State == "dead" {
				o.ExitCode = in.State.ExitCode
			}
			o.OOMKilled = in.State.OOMKilled
			o.StartedAt = in.StartedAt().Truncate(time.Millisecond)
			o.Restarts = in.RestartCount
			if in.HostConfig.Memory > 0 {
				o.MemCap = uint64(in.HostConfig.Memory)
			}
			o.RestartPolicy = in.HostConfig.RestartPolicy.Name
			o.FinishedAt = in.FinishedAt().Truncate(time.Millisecond)
			o.HealthOutput = in.HealthOutput()
		}
		if s, ok := e.stats[c.ID]; ok && c.State == "running" {
			o.CPU, o.MemBytes, o.MemLimit = s.cpu, s.mem, s.limit
			o.NetRx, o.NetTx, o.Pids = s.rxRate, s.txRate, s.pids
		}
		obs = append(obs, o)
	}
	return obs
}

// recent holds journal counts from the last hour, which feed the mood.
// They are read from the database before the engine lock is taken, so a busy
// database never blocks readers of the snapshot.
type recent struct {
	bad, warn     int
	badBy, warnBy map[string]int // per creature key, only with several hosts
}

func (e *Engine) loadRecent(now time.Time) recent {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	since := now.Add(-time.Hour)
	var r recent
	r.bad, _ = e.st.CountSince(ctx, tank.SevBad, since)
	r.warn, _ = e.st.CountSince(ctx, tank.SevWarn, since)
	if _, ok := e.src.(hosted); ok {
		r.badBy, _ = e.st.CountSinceByKey(ctx, tank.SevBad, since)
		r.warnBy, _ = e.st.CountSinceByKey(ctx, tank.SevWarn, since)
	}
	return r
}

// rebuildLocked recomputes the snapshot from current state. Caller holds mu.
func (e *Engine) rebuildLocked(now time.Time, rc recent) {
	obs := e.observationsLocked(true)
	fish := make([]tank.Fish, 0, len(obs))
	var counts Counts
	var cpu float64
	var mem uint64
	for _, o := range obs {
		r := e.records[o.Name]
		f := tank.Derive(o, r.Nickname, r.FirstSeen, r.Restarts, r.Molts)
		fish = append(fish, f)
		counts.Total++
		switch f.Condition {
		case tank.CondSick:
			counts.Sick++
		case tank.CondSleeping, tank.CondFrozen:
			counts.Sleeping++
		case tank.CondGhost:
			counts.Ghosts++
		}
		if f.State == "running" {
			counts.Running++
			cpu += f.CPU
			mem += f.MemBytes
		}
	}
	sort.Slice(fish, func(i, j int) bool { return fish[i].Key < fish[j].Key })
	tank.SpreadHues(fish)
	e.applyDiagsLocked(fish)
	for i := range fish {
		fish[i].Birthday = bio.Anniversary(fish[i].FirstSeen, now, time.Local)
	}
	e.snap = Snapshot{
		TankName: e.cfg.TankName, Host: e.host, Mood: tank.MoodOf(fish, rc.bad, rc.warn),
		Counts: counts, Fish: fish, UpdatedAt: now, Connected: e.connected, Error: e.lastErr,
		Demo: e.cfg.Demo, CPUTotal: float64(int(cpu*10)) / 10, MemTotal: mem,
		Music: e.music, Decor: e.decor,
	}
	if h, ok := e.src.(hosted); ok {
		e.snap.Zones = e.zonesLocked(h.HostStates(), fish, rc)
	}
}

// sampleStats takes one stats sample of every running container.
func (e *Engine) sampleStats(ctx context.Context) {
	e.mu.RLock()
	var ids []string
	for _, c := range e.containers {
		if c.State == "running" {
			ids = append(ids, c.ID)
		}
	}
	e.mu.RUnlock()
	if len(ids) == 0 {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.StatsInterval+5*time.Second)
	defer cancel()

	type result struct {
		id string
		s  docker.Stats
	}
	results := make(chan result, len(ids))
	var wg sync.WaitGroup
	sem := make(chan struct{}, e.cfg.StatsConcurrency)
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			s, err := e.src.Stats(cctx, id)
			if err != nil {
				e.log.Debug("stats failed", "id", id, "err", err)
				return
			}
			results <- result{id, s}
		}(id)
	}
	wg.Wait()
	close(results)

	now := e.now()
	rc := e.loadRecent(now)
	e.mu.Lock()
	for r := range results {
		at := r.s.Read
		if at.IsZero() || at.Year() < 2000 {
			at = now
		}
		rx, tx := r.s.NetTotals()
		cur := &statState{
			total: r.s.CPUStats.CPUUsage.TotalUsage, system: r.s.CPUStats.SystemUsage,
			rx: rx, tx: tx, at: at, mem: r.s.MemoryUsed(), limit: r.s.MemoryStats.Limit,
			pids: r.s.PidsStats.Current,
		}
		if prev, ok := e.stats[r.id]; ok {
			online := r.s.CPUStats.OnlineCPUs
			if online == 0 {
				online = e.host.NCPU
			}
			cur.cpu = tank.CPUPercent(prev.total, prev.system, cur.total, cur.system, online)
			dt := cur.at.Sub(prev.at)
			cur.rxRate = tank.Rate(prev.rx, cur.rx, dt)
			cur.txRate = tank.Rate(prev.tx, cur.tx, dt)
		}
		e.stats[r.id] = cur
	}
	e.rebuildLocked(now, rc)
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	doSample := now.Sub(e.lastSample) >= time.Minute
	if doSample {
		e.lastSample = now
	}
	// Water clarity is only recorded with creatures in the tank: an empty
	// tank (or Docker being away) leaves a gap in the chart, not a false low.
	doMood := doSample && now.Sub(e.lastMood) >= 5*time.Minute && len(snap.Fish) > 0
	if doMood {
		e.lastMood = now
	}
	e.mu.Unlock()

	if doSample {
		pts := map[string]store.Sample{}
		for _, f := range snap.Fish {
			if f.State == "running" {
				pts[f.Key] = store.Sample{CPU: f.CPU, Mem: f.MemBytes}
			}
		}
		if err := e.st.AddSamples(ctx, now, pts); err != nil {
			e.log.Warn("save samples", "err", err)
		}
		if doMood {
			if err := e.st.AddMood(ctx, now, snap.Mood.Score); err != nil {
				e.log.Warn("save mood", "err", err)
			}
		}
	}
	e.publish(Update{Snapshot: &snap})
}

// SetNickname renames a creature (empty resets to its automatic name).
func (e *Engine) SetNickname(ctx context.Context, key, nickname string) error {
	if err := e.st.SetNickname(ctx, key, nickname); err != nil {
		return err
	}
	now := e.now()
	rc := e.loadRecent(now)
	e.mu.Lock()
	if r, ok := e.records[key]; ok {
		r.Nickname = nickname
		e.records[key] = r
	}
	e.rebuildLocked(now, rc)
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()
	e.publish(Update{Snapshot: &snap})
	return nil
}

// ErrNoFish is returned for a key that isn't in the tank (or is hidden).
var ErrNoFish = errors.New("no such creature")

// ErrLogsUnsupported is returned when the Docker source can't read logs.
var ErrLogsUnsupported = errors.New("this tank can't read logs")

// Logs tails a creature's container output: the last `tail` lines, then new
// ones until ctx ends or the container stops. Hidden containers are not in the
// tank, so they can't be read here either.
func (e *Engine) Logs(ctx context.Context, key string, tail int) (<-chan docker.LogLine, <-chan error, error) {
	f, ok := e.Fish(key)
	if !ok || f.ID == "" {
		return nil, nil, ErrNoFish
	}
	ls, ok := e.src.(docker.LogSource)
	if !ok {
		return nil, nil, ErrLogsUnsupported
	}
	lines, errs := ls.Logs(ctx, f.ID, tail, true)
	return lines, errs, nil
}

// SetMusic updates what's playing (nil for nothing) and pushes a snapshot.
func (e *Engine) SetMusic(t *ha.Track) {
	e.mu.Lock()
	e.music = t
	e.snap.Music = t
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()
	e.publish(Update{Snapshot: &snap})
}

// SetDecor replaces the Home Assistant scenery and pushes a snapshot.
func (e *Engine) SetDecor(d []ha.Decor) {
	e.mu.Lock()
	e.decor = d
	e.snap.Decor = d
	snap := e.snap
	snap.Fish = append([]tank.Fish(nil), e.snap.Fish...)
	e.mu.Unlock()
	e.publish(Update{Snapshot: &snap})
}

// zonesLocked splits the tank by Docker host, each with its own mood.
func (e *Engine) zonesLocked(hosts []docker.HostState, fish []tank.Fish, rc recent) []Zone {
	bad, warn := rc.badBy, rc.warnBy
	zones := make([]Zone, 0, len(hosts))
	for _, h := range hosts {
		var zf []tank.Fish
		var c Counts
		for _, f := range fish {
			if f.Host != h.Name {
				continue
			}
			zf = append(zf, f)
			c.Total++
			switch f.Condition {
			case tank.CondSick:
				c.Sick++
			case tank.CondSleeping, tank.CondFrozen:
				c.Sleeping++
			case tank.CondGhost:
				c.Ghosts++
			}
			if f.State == "running" {
				c.Running++
			}
		}
		nb, nw := 0, 0
		for k, n := range bad {
			if hk, _ := tank.SplitHost(k); hk == h.Name && k != "" {
				nb += n
			}
		}
		for k, n := range warn {
			if hk, _ := tank.SplitHost(k); hk == h.Name && k != "" {
				nw += n
			}
		}
		label := h.Label
		if label == "" {
			label = e.host.Name
		}
		zones = append(zones, Zone{Host: h.Name, Label: label, Up: h.Up, Error: h.Error, Mood: tank.MoodOf(zf, nb, nw), Counts: c})
	}
	return zones
}
