package tank

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Conditions a creature can be in. The UI draws each one differently.
const (
	CondThriving = "thriving" // running, healthy or no healthcheck
	CondBusy     = "busy"     // running hot (high CPU)
	CondHatching = "hatching" // created / health: starting
	CondSick     = "sick"     // healthcheck failing
	CondFrantic  = "frantic"  // restarting loop
	CondFrozen   = "frozen"   // paused
	CondSleeping = "sleeping" // exited cleanly (code 0)
	CondGhost    = "ghost"    // exited with an error, OOM, or dead
)

// Fish is one container as seen by the tank. It is what the UI renders.
type Fish struct {
	Key       string    `json:"key"`            // container name: stable across recreates
	Host      string    `json:"host,omitempty"` // extra Docker host ("" = the main one)
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Nickname  string    `json:"nickname"`
	Image     string    `json:"image"`
	ImageID   string    `json:"-"`
	Project   string    `json:"project,omitempty"`
	Service   string    `json:"service,omitempty"`
	Species   string    `json:"species"`
	Variant   string    `json:"variant"` // body shape within the species
	Role      string    `json:"role"`
	Hue       int       `json:"hue"`
	HueFixed  bool      `json:"-"`    // set by a tidepool.hue label
	Tone      int       `json:"tone"` // -1..1 lightness nudge
	Pattern   int       `json:"pattern"`
	Size      float64   `json:"size"`
	Speed     float64   `json:"speed"`
	Condition string    `json:"condition"`
	State     string    `json:"state"`  // docker state: running, exited...
	Status    string    `json:"status"` // docker human status: "Up 2 hours (healthy)"
	Health    string    `json:"health,omitempty"`
	ExitCode  int       `json:"exitCode"`
	OOMKilled bool      `json:"oomKilled,omitempty"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	FirstSeen time.Time `json:"firstSeen,omitzero"`
	Restarts  int       `json:"restarts"`
	Molts     int       `json:"molts"` // image updates observed

	MemCap        uint64    `json:"memCap,omitempty"`        // configured memory limit (0 = none)
	RestartPolicy string    `json:"restartPolicy,omitempty"` // no, always, unless-stopped, on-failure
	FinishedAt    time.Time `json:"finishedAt,omitzero"`     // when it last stopped
	DockerRestart int       `json:"dockerRestarts,omitempty"`
	HealthOutput  string    `json:"-"`                  // last healthcheck output; only the doctor sees it
	Diag          string    `json:"diag,omitempty"`     // worst open diagnosis code
	DiagSev       string    `json:"diagSev,omitempty"`  // its severity
	Birthday      string    `json:"birthday,omitempty"` // today's anniversary in the tank, like "1 year"

	CPU      float64 `json:"cpu"`      // percent of one core
	MemBytes uint64  `json:"memBytes"` // working set
	MemLimit uint64  `json:"memLimit"`
	NetRx    float64 `json:"netRx"` // bytes/sec
	NetTx    float64 `json:"netTx"`
	Pids     uint64  `json:"pids"`
}

// Observation is the raw, merged Docker view of one container at one moment.
// The engine builds these; Derive turns them into Fish.
type Observation struct {
	ID        string
	Name      string
	Image     string
	ImageID   string
	State     string
	Status    string
	Labels    map[string]string
	Health    string // healthy / unhealthy / starting / ""
	ExitCode  int
	OOMKilled bool
	StartedAt time.Time
	Created   time.Time // when Docker created this container instance
	Seen      time.Time // when this was observed; zero means now
	Restarts  int       // docker's RestartCount for this container instance

	MemCap        uint64
	RestartPolicy string
	FinishedAt    time.Time
	HealthOutput  string

	CPU      float64
	MemBytes uint64
	MemLimit uint64
	NetRx    float64
	NetTx    float64
	Pids     uint64
}

// HealthFromStatus extracts the health state from the list API's Status text,
// e.g. "Up 3 hours (healthy)" or "Up 5 seconds (health: starting)".
func HealthFromStatus(status string) string {
	s := strings.ToLower(status)
	switch {
	case strings.Contains(s, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s, "(healthy)"):
		return "healthy"
	case strings.Contains(s, "health: starting"):
		return "starting"
	}
	return ""
}

// ExitCodeFromStatus parses "Exited (137) 2 minutes ago" → 137.
func ExitCodeFromStatus(status string) (int, bool) {
	i := strings.Index(status, "(")
	j := strings.Index(status, ")")
	if !strings.HasPrefix(status, "Exited") || i < 0 || j < i {
		return 0, false
	}
	return parseInt(status[i+1 : j])
}

// NeverStartedAfter is how long a created container may wait to start before
// it counts as asleep rather than hatching.
const NeverStartedAfter = 10 * time.Minute

// BusyCPU is the CPU% (of one core) above which a creature counts as busy.
const BusyCPU = 85.0

// ConditionOf decides how a creature looks from its docker state.
func ConditionOf(o Observation) string {
	switch o.State {
	case "running":
		switch o.Health {
		case "unhealthy":
			return CondSick
		case "starting":
			return CondHatching
		}
		if o.CPU >= BusyCPU {
			return CondBusy
		}
		return CondThriving
	case "restarting":
		return CondFrantic
	case "paused":
		return CondFrozen
	case "created":
		// Just created: about to start. Created long ago and never started
		// (a spare, or a compose service you only run by hand): asleep, not
		// an egg that never hatches.
		now := o.Seen
		if now.IsZero() {
			now = time.Now()
		}
		if !o.Created.IsZero() && now.Sub(o.Created) > NeverStartedAfter {
			return CondSleeping
		}
		return CondHatching
	case "exited":
		if CleanExit(o.ExitCode, o.OOMKilled) {
			return CondSleeping
		}
		return CondGhost
	case "dead", "removing":
		return CondGhost
	}
	return CondSleeping
}

// MaxNickname is the longest nickname, in characters, whether set from the
// UI or a tidepool.nickname label.
const MaxNickname = 40

// CleanLabel makes text from a container label safe to show and to send:
// control characters (newlines included) and bidirectional overrides, which
// can make a name display as something else, are dropped, runs of spaces
// collapse, and it's cut to max characters. Labels are written by whoever
// made the container, so they're untrusted input.
func CleanLabel(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069,
			r == 0x200E, r == 0x200F, r == 0x061C, r == 0xFEFF:
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max]))
	}
	return s
}

// Derive builds the renderable Fish from an observation plus remembered facts.
func Derive(o Observation, nickname string, firstSeen time.Time, restarts, molts int) Fish {
	project := CleanLabel(o.Labels["com.docker.compose.project"], 64)
	service := CleanLabel(o.Labels["com.docker.compose.service"], 64)
	host, bare := SplitHost(o.Name)
	species := ClassifySpecies(bare, o.Image, o.Labels)
	if nickname == "" {
		nickname = CleanLabel(o.Labels["tidepool.nickname"], MaxNickname)
	}
	if nickname == "" {
		nickname = Nickname(bare)
	}
	f := Fish{
		Key:       o.Name,
		Host:      host,
		ID:        o.ID,
		Name:      o.Name,
		Nickname:  nickname,
		Image:     o.Image,
		ImageID:   o.ImageID,
		Project:   project,
		Service:   service,
		Species:   species,
		Role:      Role[species],
		Variant:   ClassifyVariant(species, bare, o.Image, o.Labels),
		Hue:       Hue(o.Name, project, o.Labels),
		HueFixed:  strings.TrimSpace(o.Labels["tidepool.hue"]) != "",
		Tone:      Tone(o.Name),
		Pattern:   Pattern(o.Name),
		Condition: ConditionOf(o),
		State:     o.State,
		Status:    o.Status,
		Health:    o.Health,
		ExitCode:  o.ExitCode,
		OOMKilled: o.OOMKilled,
		StartedAt: o.StartedAt,
		FirstSeen: firstSeen,
		Restarts:  restarts,
		Molts:     molts,

		MemCap:        o.MemCap,
		RestartPolicy: o.RestartPolicy,
		FinishedAt:    o.FinishedAt,
		DockerRestart: o.Restarts,
		HealthOutput:  o.HealthOutput,
		CPU:           round2(o.CPU),
		MemBytes:      o.MemBytes,
		MemLimit:      o.MemLimit,
		NetRx:         math.Round(o.NetRx),
		NetTx:         math.Round(o.NetTx),
		Pids:          o.Pids,
	}
	if o.State == "running" {
		f.Size = round2(SizeFor(o.MemBytes))
		f.Speed = round2(SpeedFor(o.CPU))
	} else {
		// Stopped creatures keep a modest size and don't swim.
		f.Size = 0.8
		f.Speed = 0
	}
	return f
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// CPUPercent computes CPU usage between two cumulative samples, as a
// percentage of a single core (so 4 busy cores = 400%), like `docker stats`.
func CPUPercent(prevTotal, prevSystem, curTotal, curSystem uint64, onlineCPUs int) float64 {
	if curTotal < prevTotal || curSystem <= prevSystem || onlineCPUs <= 0 {
		return 0
	}
	cpuDelta := float64(curTotal - prevTotal)
	sysDelta := float64(curSystem - prevSystem)
	return cpuDelta / sysDelta * float64(onlineCPUs) * 100
}

// Rate turns two cumulative counters into a per-second rate.
func Rate(prev, cur uint64, dt time.Duration) float64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return float64(cur-prev) / dt.Seconds()
}

// SplitHost splits a creature key "host:name" (a container on an extra Docker
// host) into its parts. Keys on the main host have no prefix.
func SplitHost(key string) (host, name string) {
	if i := strings.IndexByte(key, ':'); i > 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}

// UptimeFromStatus reads the approximate uptime from the list API's Status
// text ("Up 2 hours (healthy)", "Up About a minute", "Up Less than a second").
// Docker's human durations only ever grow while a container keeps running, so
// a smaller value than last time means it restarted in between.
func UptimeFromStatus(status string) (time.Duration, bool) {
	s, ok := strings.CutPrefix(status, "Up ")
	if !ok {
		return 0, false
	}
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = s[:i]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.HasPrefix(s, "less than a second"):
		return 0, true
	case strings.HasPrefix(s, "about a minute"):
		return time.Minute, true
	case strings.HasPrefix(s, "about an hour"):
		return time.Hour, true
	}
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, false
	}
	n, ok := parseInt(f[0])
	if !ok {
		return 0, false
	}
	unit := map[string]time.Duration{
		"second": time.Second, "minute": time.Minute, "hour": time.Hour,
		"day": 24 * time.Hour, "week": 7 * 24 * time.Hour,
		"month": 30 * 24 * time.Hour, "year": 365 * 24 * time.Hour,
	}[strings.TrimSuffix(f[1], "s")]
	if unit == 0 {
		return 0, false
	}
	return time.Duration(n) * unit, true
}
