package tank

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Severity of a journal entry; drives colour in the UI and notifications.
const (
	SevGood = "good"
	SevInfo = "info"
	SevWarn = "warn"
	SevBad  = "bad"
)

// Journal entry kinds.
const (
	KindFilled    = "filled"
	KindHatched   = "hatched"
	KindMolted    = "molted"
	KindReborn    = "reborn"
	KindReturned  = "returned"
	KindNapping   = "napping"
	KindDied      = "died"
	KindOverate   = "overate"
	KindWoke      = "woke"
	KindRestarted = "restarted"
	KindFrantic   = "frantic"
	KindSick      = "sick"
	KindRecovered = "recovered"
	KindFrozen    = "frozen"
	KindThawed    = "thawed"
	KindVanished  = "vanished"
)

// Entry is one line in the tank journal.
type Entry struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Key      string    `json:"key"`
	Nickname string    `json:"nickname"`
	Species  string    `json:"species"`
	Kind     string    `json:"kind"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail"`
}

// Memory is what the tank remembers about a fish between observations.
// It is persisted so Tidepool can tell what happened while it was offline.
type Memory struct {
	Key       string
	ID        string
	ImageID   string
	Image     string
	State     string
	Health    string
	ExitCode  int
	OOMKilled bool
	StartedAt time.Time
	Nickname  string // display name at the time (for "swam away" lines)
	Species   string
	Gone      bool // removed from Docker
}

// MemoryOf captures the comparable state of an observation.
func MemoryOf(o Observation, nickname, species string) Memory {
	return Memory{
		Key: o.Name, ID: o.ID, ImageID: o.ImageID, Image: o.Image, State: o.State,
		Health: o.Health, ExitCode: o.ExitCode, OOMKilled: o.OOMKilled,
		StartedAt: o.StartedAt, Nickname: nickname, Species: species,
	}
}

// CleanExit reports whether an exit code means "stopped on purpose".
// 0 is a clean exit; 143 is SIGTERM, what `docker stop` sends.
func CleanExit(code int, oom bool) bool {
	return !oom && (code == 0 || code == 143)
}

// ExitMeaning explains common exit codes in plain words.
func ExitMeaning(code int) string {
	switch code {
	case 0:
		return "clean exit"
	case 1:
		return "application error"
	case 2:
		return "misuse / bad arguments"
	case 125:
		return "docker could not run it"
	case 126:
		return "command not executable"
	case 127:
		return "command not found"
	case 130:
		return "interrupted (SIGINT)"
	case 134:
		return "aborted (SIGABRT)"
	case 137:
		return "killed (SIGKILL)"
	case 139:
		return "segfault (SIGSEGV)"
	case 143:
		return "terminated (SIGTERM)"
	}
	if code > 128 && code < 160 {
		return fmt.Sprintf("killed by signal %d", code-128)
	}
	return "error"
}

// Namer returns the display name and species for an observation.
type Namer func(o Observation) (nickname, species string)

// Diff compares what we remembered with what Docker shows now and narrates
// the differences as journal entries. prev is keyed by container name.
// When bootstrap is true (very first run, empty memory), new containers are
// not announced one by one.
func Diff(prev map[string]Memory, cur []Observation, now time.Time, bootstrap bool, name Namer) []Entry {
	var out []Entry
	add := func(o Observation, nick, species, kind, sev, title, detail string) {
		out = append(out, Entry{
			Time: now, Key: o.Name, Nickname: nick, Species: species,
			Kind: kind, Severity: sev, Title: title, Detail: detail,
		})
	}
	seen := make(map[string]bool, len(cur))
	for _, o := range cur {
		seen[o.Name] = true
		nick, species := name(o)
		p, known := prev[o.Name]
		switch {
		case !known:
			if !bootstrap {
				add(o, nick, species, KindHatched, SevGood,
					nick+" hatched",
					fmt.Sprintf("New %s creature from %s", Role[species], o.Image))
			}
			continue
		case p.Gone:
			add(o, nick, species, KindReturned, SevGood,
				nick+" swam back", "Container is back in the tank")
			continue
		case p.ID != o.ID:
			if p.ImageID != "" && o.ImageID != "" && p.ImageID != o.ImageID {
				add(o, nick, species, KindMolted, SevGood,
					nick+" molted into shiny new scales",
					fmt.Sprintf("Image updated: %s (%s → %s)", o.Image, ShortImageID(p.ImageID), ShortImageID(o.ImageID)))
			} else {
				add(o, nick, species, KindReborn, SevInfo,
					nick+" was reborn", "Container recreated from the same image")
			}
			// A recreate resets state; still report if it came back broken.
			out = append(out, stateChange(Memory{State: "running", Health: ""}, o, nick, species, now)...)
			continue
		}
		out = append(out, stateChange(p, o, nick, species, now)...)
	}
	// Anything we knew about that Docker no longer lists has swum away.
	keys := make([]string, 0, len(prev))
	for k := range prev {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := prev[k]
		if seen[k] || p.Gone {
			continue
		}
		nick := p.Nickname
		if nick == "" {
			nick = Nickname(k)
		}
		out = append(out, Entry{
			Time: now, Key: k, Nickname: nick, Species: p.Species,
			Kind: KindVanished, Severity: SevInfo,
			Title: nick + " swam away", Detail: "Container removed",
		})
	}
	return out
}

func stateChange(p Memory, o Observation, nick, species string, now time.Time) []Entry {
	var out []Entry
	add := func(kind, sev, title, detail string) {
		out = append(out, Entry{
			Time: now, Key: o.Name, Nickname: nick, Species: species,
			Kind: kind, Severity: sev, Title: title, Detail: detail,
		})
	}
	wasUp := p.State == "running"
	isUp := o.State == "running"
	switch {
	case wasUp && o.State == "exited":
		switch {
		case o.OOMKilled:
			add(KindOverate, SevBad, nick+" ate too much and burst",
				"Killed by the kernel: out of memory")
		case CleanExit(o.ExitCode, false):
			add(KindNapping, SevInfo, nick+" curled up for a nap",
				fmt.Sprintf("Stopped (exit %d, %s)", o.ExitCode, ExitMeaning(o.ExitCode)))
		default:
			add(KindDied, SevBad, nick+" went belly-up",
				fmt.Sprintf("Exited with code %d (%s)", o.ExitCode, ExitMeaning(o.ExitCode)))
		}
	// "dead" (and "removing") is what Docker reports while it removes a
	// container, so it's not a death: the next poll says it swam away.
	case !wasUp && p.State != "paused" && isUp:
		add(KindWoke, SevGood, nick+" woke up", "Container started")
	case p.State == "paused" && isUp:
		add(KindThawed, SevInfo, nick+" thawed out", "Container unpaused")
	case wasUp && isUp && !p.StartedAt.IsZero() && !o.StartedAt.IsZero() && o.StartedAt.Sub(p.StartedAt) > time.Second:
		detail := "Container restarted"
		if o.OOMKilled {
			detail = "Restarted after running out of memory"
		}
		add(KindRestarted, SevWarn, nick+" did a backflip", detail)
	}
	if o.State == "restarting" && p.State != "restarting" {
		add(KindFrantic, SevBad, nick+" is thrashing about", "Stuck restarting; check its logs")
	}
	if o.State == "paused" && p.State != "paused" {
		add(KindFrozen, SevInfo, nick+" froze in place", "Container paused")
	}
	if isUp {
		switch {
		case o.Health == "unhealthy" && p.Health != "unhealthy":
			add(KindSick, SevBad, nick+" looks green around the gills", "Healthcheck failing")
		case o.Health == "healthy" && p.Health == "unhealthy":
			add(KindRecovered, SevGood, nick+" perked up", "Healthcheck passing again")
		}
	}
	return out
}

// Mood summarises tank health as water clarity.
type Mood struct {
	Score   int      `json:"score"`
	Label   string   `json:"label"`
	Color   string   `json:"color"`
	Reasons []string `json:"reasons"`
}

// MoodOf scores the tank 0-100. recentBad/recentWarn are journal entries of
// that severity in the last hour.
func MoodOf(fish []Fish, recentBad, recentWarn int) Mood {
	var sick, frantic, ghost, busy int
	for _, f := range fish {
		switch f.Condition {
		case CondSick:
			sick++
		case CondFrantic:
			frantic++
		case CondGhost:
			ghost++
		case CondBusy:
			busy++
		}
	}
	score := 100.0
	score -= 15 * float64(sick)
	score -= 20 * float64(frantic)
	score -= 8 * float64(ghost)
	score -= 2 * float64(busy)
	score -= 4 * float64(min(recentBad, 5))
	score -= 2 * float64(min(recentWarn, 5))
	s := int(clamp(score, 0, 100))

	var reasons []string
	plural := func(n int, one, many string) {
		if n == 1 {
			reasons = append(reasons, "1 "+one)
		} else if n > 1 {
			reasons = append(reasons, fmt.Sprintf("%d %s", n, many))
		}
	}
	plural(frantic, "creature thrashing", "creatures thrashing")
	plural(sick, "sick creature", "sick creatures")
	plural(ghost, "ghost", "ghosts")
	plural(busy, "creature working hard", "creatures working hard")
	plural(recentBad, "bad event in the last hour", "bad events in the last hour")
	if len(reasons) == 0 {
		reasons = []string{"All creatures are content"}
	}

	m := Mood{Score: s, Reasons: reasons}
	switch {
	case len(fish) == 0:
		m.Label, m.Color, m.Reasons = "Empty", "#94a3b8", []string{"No creatures yet"}
	case s >= 90:
		m.Label, m.Color = "Crystal clear", "#5eead4"
	case s >= 70:
		m.Label, m.Color = "Calm", "#60a5fa"
	case s >= 45:
		m.Label, m.Color = "Murky", "#fbbf24"
	case s >= 20:
		m.Label, m.Color = "Choppy", "#fb923c"
	default:
		m.Label, m.Color = "Stormy", "#f87171"
	}
	return m
}

// ShortImageID shortens "sha256:0123456789ab..." to "0123456789ab".
func ShortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}

// MoltedFrom reads the previous image ID back out of a molt entry's detail.
func MoltedFrom(detail string) string {
	i := strings.LastIndex(detail, "(")
	j := strings.Index(detail[max(i, 0):], " → ")
	if i < 0 || j < 0 {
		return ""
	}
	return detail[i+1 : i+j]
}
