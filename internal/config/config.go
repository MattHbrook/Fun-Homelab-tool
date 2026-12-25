// Package config reads Tidepool's settings from environment variables.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config holds every setting. See the README for the reference table.
type Config struct {
	Listen           string
	DataDir          string
	DockerHost       string
	Hosts            []HostSpec // extra Docker hosts (TIDEPOOL_HOSTS)
	Demo             bool
	TankName         string
	PollInterval     time.Duration
	StatsInterval    time.Duration
	StatsConcurrency int
	ShowStopped      bool
	Hide             []string
	SampleRetention  time.Duration
	JournalRetention time.Duration
	BasicAuthUser    string
	BasicAuthPass    string
	NotifyURL        string
	NotifyFormat     string // json | ntfy
	NotifyKinds      []string
	NotifyCooldown   time.Duration
	TZ               string
	LogLevel         string
	BaseURL          string        // public URL, used in notification links
	AllowedHosts     []string      // extra Host names the UI answers to without auth; "*" = any
	Seasons          bool          // seasonal decorations in the UI
	Logs             bool          // show container logs on creature cards
	Doctor           bool          // Dr. Tidepool's diagnoses
	Digest           string        // HH:MM to send the Tidepool Times through the notifier; "" = off
	HAURL            string        // Home Assistant base URL
	HAToken          string        // long-lived access token (secret)
	HAPlayers        []string      // media_player ids or globs to follow; empty = all
	HADecor          []string      // entity ids or globs to show as reef scenery
	HAPoll           time.Duration // how often to read Home Assistant
}

// HostSpec is one extra Docker host: a short name and a DOCKER_HOST-style URL.
type HostSpec struct {
	Name string
	URL  string
}

var hostName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,19}$`)

// parseHosts reads "mac=tcp://192.168.1.50:2375, pi=tcp://pi.local:2375".
func parseHosts(v string) ([]HostSpec, []string) {
	var out []HostSpec
	var errs []string
	seen := map[string]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, url, ok := strings.Cut(part, "=")
		name, url = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(url)
		switch {
		case !ok || url == "":
			errs = append(errs, fmt.Sprintf("TIDEPOOL_HOSTS: %q should look like name=tcp://host:2375", part))
		case !hostName.MatchString(name):
			errs = append(errs, fmt.Sprintf("TIDEPOOL_HOSTS: host name %q: use up to 20 lowercase letters, digits, - or _", name))
		case seen[name]:
			errs = append(errs, fmt.Sprintf("TIDEPOOL_HOSTS: host %q listed twice", name))
		default:
			seen[name] = true
			out = append(out, HostSpec{Name: name, URL: url})
		}
	}
	return out, errs
}

// Getenv abstracts os.Getenv for tests.
type Getenv func(string) string

// Load reads the environment.
func Load(get Getenv) (Config, error) {
	if get == nil {
		get = os.Getenv
	}
	var errs []string
	str := func(k, def string) string {
		if v := strings.TrimSpace(get(k)); v != "" {
			return v
		}
		return def
	}
	dur := func(k string, def time.Duration) time.Duration {
		v := strings.TrimSpace(get(k))
		if v == "" {
			return def
		}
		d, err := parseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Sprintf("%s: invalid duration %q", k, v))
			return def
		}
		return d
	}
	boolean := func(k string, def bool) bool {
		v := strings.TrimSpace(get(k))
		if v == "" {
			return def
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			switch strings.ToLower(v) {
			case "yes", "on":
				return true
			case "no", "off":
				return false
			}
			errs = append(errs, fmt.Sprintf("%s: invalid boolean %q", k, v))
			return def
		}
		return b
	}
	integer := func(k string, def int) int {
		v := strings.TrimSpace(get(k))
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Sprintf("%s: invalid number %q", k, v))
			return def
		}
		return n
	}
	list := func(k, def string) []string {
		var out []string
		for _, p := range strings.Split(str(k, def), ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}

	c := Config{
		Listen:           str("TIDEPOOL_LISTEN", ":8765"),
		DataDir:          str("TIDEPOOL_DATA_DIR", "/data"),
		DockerHost:       str("DOCKER_HOST", "unix:///var/run/docker.sock"),
		Demo:             boolean("TIDEPOOL_DEMO", false),
		TankName:         str("TIDEPOOL_TANK_NAME", "Tidepool"),
		PollInterval:     dur("TIDEPOOL_POLL_INTERVAL", 5*time.Second),
		StatsInterval:    dur("TIDEPOOL_STATS_INTERVAL", 10*time.Second),
		StatsConcurrency: integer("TIDEPOOL_STATS_CONCURRENCY", 6),
		ShowStopped:      boolean("TIDEPOOL_SHOW_STOPPED", true),
		Hide:             list("TIDEPOOL_HIDE", ""),
		SampleRetention:  dur("TIDEPOOL_HISTORY_RETENTION", 7*24*time.Hour),
		JournalRetention: dur("TIDEPOOL_JOURNAL_RETENTION", 90*24*time.Hour),
		BasicAuthUser:    str("TIDEPOOL_AUTH_USER", ""),
		BasicAuthPass:    str("TIDEPOOL_AUTH_PASSWORD", ""),
		NotifyURL:        str("TIDEPOOL_NOTIFY_URL", ""),
		NotifyFormat:     strings.ToLower(str("TIDEPOOL_NOTIFY_FORMAT", "json")),
		NotifyKinds:      list("TIDEPOOL_NOTIFY_EVENTS", "sick,died,overate,frantic"),
		NotifyCooldown:   dur("TIDEPOOL_NOTIFY_COOLDOWN", 15*time.Minute),
		TZ:               str("TZ", ""),
		LogLevel:         strings.ToLower(str("TIDEPOOL_LOG_LEVEL", "info")),
		BaseURL:          strings.TrimRight(str("TIDEPOOL_BASE_URL", ""), "/"),
		AllowedHosts:     list("TIDEPOOL_ALLOWED_HOSTS", ""),
		Seasons:          boolean("TIDEPOOL_SEASONS", true),
		Logs:             boolean("TIDEPOOL_LOGS", false),
		Doctor:           boolean("TIDEPOOL_DOCTOR", true),
		Digest:           strings.TrimSpace(str("TIDEPOOL_DIGEST", "")),
		HAURL:            strings.TrimRight(str("TIDEPOOL_HA_URL", ""), "/"),
		HAToken:          strings.TrimSpace(str("TIDEPOOL_HA_TOKEN", "")),
		HAPlayers:        list("TIDEPOOL_HA_PLAYERS", ""),
		HADecor:          list("TIDEPOOL_HA_DECOR", ""),
		HAPoll:           dur("TIDEPOOL_HA_POLL", 5*time.Second),
	}
	hosts, herrs := parseHosts(get("TIDEPOOL_HOSTS"))
	c.Hosts = hosts
	errs = append(errs, herrs...)
	if c.Digest != "" {
		if _, err := time.Parse("15:04", c.Digest); err != nil {
			errs = append(errs, fmt.Sprintf("TIDEPOOL_DIGEST: want a time like 08:00, got %q", c.Digest))
		} else if c.NotifyURL == "" {
			errs = append(errs, "TIDEPOOL_DIGEST needs TIDEPOOL_NOTIFY_URL to send the paper to")
		}
	}
	if c.NotifyFormat != "json" && c.NotifyFormat != "ntfy" {
		errs = append(errs, fmt.Sprintf("TIDEPOOL_NOTIFY_FORMAT: must be json or ntfy, got %q", c.NotifyFormat))
	}
	if (c.BasicAuthUser == "") != (c.BasicAuthPass == "") {
		errs = append(errs, "TIDEPOOL_AUTH_USER and TIDEPOOL_AUTH_PASSWORD must be set together")
	}
	if strings.IndexFunc(c.HAToken, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		// Usually a stray key press (an arrow key's escape code) pasted along
		// with it. Never echo the token itself.
		errs = append(errs, "TIDEPOOL_HA_TOKEN contains hidden or non-ASCII characters; paste it again")
	}
	if (c.HAURL == "") != (c.HAToken == "") {
		errs = append(errs, "TIDEPOOL_HA_URL and TIDEPOOL_HA_TOKEN must be set together")
	}
	if len(c.HADecor) > 0 && c.HAURL == "" && !c.Demo {
		errs = append(errs, "TIDEPOOL_HA_DECOR needs TIDEPOOL_HA_URL and TIDEPOOL_HA_TOKEN")
	}
	if c.HAPoll < time.Second {
		errs = append(errs, "TIDEPOOL_HA_POLL: must be at least 1s")
	}
	if c.StatsInterval < 2*time.Second {
		errs = append(errs, "TIDEPOOL_STATS_INTERVAL: must be at least 2s")
	}
	if len(errs) > 0 {
		return c, fmt.Errorf("config: %s", strings.Join(errs, "; "))
	}
	return c, nil
}

// parseDuration accepts Go durations plus a "d" (days) suffix: "7d", "36h", "90s".
func parseDuration(v string) (time.Duration, error) {
	if strings.HasSuffix(v, "d") {
		n, err := strconv.ParseFloat(strings.TrimSuffix(v, "d"), 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	return time.ParseDuration(v)
}
