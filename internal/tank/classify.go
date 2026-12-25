package tank

import (
	"hash/fnv"
	"math"
	"strings"
)

// Species are the creature types the UI knows how to draw.
const (
	SpeciesFish      = "fish"      // general purpose apps
	SpeciesAngelfish = "angelfish" // media servers and the *arr family
	SpeciesCrab      = "crab"      // databases & caches: they live on the bottom
	SpeciesJellyfish = "jellyfish" // proxies, tunnels, VPNs: they drift and connect
	SpeciesOctopus   = "octopus"   // home automation: many arms in many things
	SpeciesPuffer    = "puffer"    // monitoring: always watching, a bit puffed up
	SpeciesSeahorse  = "seahorse"  // AI / ML workloads
	SpeciesTurtle    = "turtle"    // backups & sync: slow, steady, ancient
)

// AllSpecies lists every species in display order.
var AllSpecies = []string{
	SpeciesFish, SpeciesAngelfish, SpeciesCrab, SpeciesJellyfish,
	SpeciesOctopus, SpeciesPuffer, SpeciesSeahorse, SpeciesTurtle,
}

// Role is a human description of each species' job in the tank.
var Role = map[string]string{
	SpeciesFish:      "App",
	SpeciesAngelfish: "Media",
	SpeciesCrab:      "Database",
	SpeciesJellyfish: "Network",
	SpeciesOctopus:   "Home automation",
	SpeciesPuffer:    "Monitoring",
	SpeciesSeahorse:  "AI / ML",
	SpeciesTurtle:    "Backup & sync",
}

// keyword rules, checked in order; first match wins. Order matters:
// "immich_machine_learning" must be a seahorse before "immich" makes it media,
// and "immich_postgres" must be a crab.
var speciesRules = []struct {
	species  string
	keywords []string
}{
	{SpeciesCrab, []string{
		"postgres", "mysql", "mariadb", "redis", "valkey", "mongo", "influx", "clickhouse",
		"elasticsearch", "opensearch", "meilisearch", "etcd", "couchdb", "cassandra", "keydb",
		"dragonfly", "memcached", "timescale", "questdb", "pgvector", "-db", "_db", "database",
	}},
	{SpeciesSeahorse, []string{
		"machine-learning", "machine_learning", "ollama", "whisper", "llama", "openwebui",
		"open-webui", "stable-diffusion", "comfyui", "localai", "frigate", "piper", "vllm",
	}},
	{SpeciesTurtle, []string{
		"backup", "restic", "borg", "borgmatic", "borgbackup", "duplicati", "kopia", "syncthing", "rclone", "nextcloud",
		"seafile", "resilio", "urbackup", "rsync",
	}},
	{SpeciesJellyfish, []string{
		"cloudflared", "traefik", "nginx", "caddy", "gluetun", "wireguard", "wg-easy",
		"tailscale", "headscale", "proxy", "vpn", "haproxy", "pihole", "pi-hole", "adguard",
		"unbound", "authelia", "authentik", "envoy", "ddns", "netbird", "zerotier",
	}},
	{SpeciesOctopus, []string{
		"home-assistant", "homeassistant", "mosquitto", "mqtt", "zigbee", "zwave", "z-wave",
		"node-red", "nodered", "esphome", "govee", "matter", "homebridge", "hass", "deconz",
		"music-assistant", "shark2mqtt", "frigate-hass", "scrypted",
	}},
	{SpeciesPuffer, []string{
		"netdata", "prometheus", "grafana", "uptime-kuma", "uptime", "dozzle", "glances",
		"loki", "promtail", "scrutiny", "portainer", "watchtower", "diun", "cadvisor",
		"node-exporter", "exporter", "beszel", "gotify", "ntfy", "healthchecks", "mcp",
		"tidepool",
	}},
	{SpeciesAngelfish, []string{
		"plex", "jellyfin", "emby", "sonarr", "radarr", "prowlarr", "lidarr", "readarr",
		"bazarr", "whisparr", "qbittorrent", "transmission", "sabnzbd", "nzbget", "deluge",
		"tautulli", "overseerr", "jellyseerr", "seerr", "ombi", "immich", "photoprism",
		"audiobookshelf", "navidrome", "maintainerr", "unpackerr", "agregarr", "kavita",
		"komga", "calibre", "tdarr", "handbrake", "recyclarr", "flaresolverr", "jackett",
	}},
}

// ClassifySpecies picks a species for a container. An explicit
// `tidepool.species` label always wins.
func ClassifySpecies(name, image string, labels map[string]string) string {
	if s := strings.ToLower(strings.TrimSpace(labels["tidepool.species"])); s != "" {
		for _, known := range AllSpecies {
			if s == known {
				return s
			}
		}
	}
	hay := strings.ToLower(name + " " + image + " " + labels["com.docker.compose.service"])
	var words map[string]bool
	for _, rule := range speciesRules {
		for _, kw := range rule.keywords {
			if wholeWord[kw] {
				if words == nil {
					words = wordsOf(hay)
				}
				if words[kw] {
					return rule.species
				}
				continue
			}
			if strings.Contains(hay, kw) {
				return rule.species
			}
		}
	}
	return SpeciesFish
}

// wholeWord keywords are short or common enough to appear inside unrelated
// names ("matter" in Mattermost, "hass" in chassis), so they only count as a
// whole word of the name or image.
var wholeWord = map[string]bool{
	"matter": true, "hass": true, "mcp": true, "borg": true, "piper": true,
	"uptime": true, "proxy": true, "llama": true, "mqtt": true,
}

// wordsOf splits a name or image reference into lowercase words.
func wordsOf(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		out[w] = true
	}
	return out
}

func hash32(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// Hue gives a stable colour (0-359). Containers from the same Compose project
// share a hue family so they read as a "school"; each service is nudged a bit
// so they stay distinguishable. A `tidepool.hue` label overrides it.
func Hue(name, project string, labels map[string]string) int {
	if v, ok := parseInt(labels["tidepool.hue"]); ok {
		return ((v % 360) + 360) % 360
	}
	if project == "" {
		return int(hash32(name) % 360)
	}
	base := int(hash32("project:"+project) % 360)
	nudge := int(hash32(name)%41) - 20 // -20..+20
	return ((base+nudge)%360 + 360) % 360
}

// Pattern picks a stable body pattern (stripes, spots...) index 0-3.
func Pattern(name string) int { return int(hash32("pattern:"+name) % 4) }

func parseInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, neg := 0, false
	for i, r := range s {
		if i == 0 && r == '-' {
			neg = true
			continue
		}
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

// SizeFor maps working-set memory to a body scale. Logarithmic, so a 4 GB
// Plex is big but doesn't swallow the tank: ~32 MB ≈ 0.95, ~600 MB ≈ 1.9,
// and anything past ~2 GB hits the 2.4 ceiling.
func SizeFor(memBytes uint64) float64 {
	mb := float64(memBytes) / (1024 * 1024)
	s := 0.6 + 0.28*math.Log2(1+mb/24)
	return clamp(s, 0.6, 2.4)
}

// SpeedFor maps CPU% (100 = one full core) to a swim-speed multiplier.
// Saturating curve: idle fish drift, busy ones dart, nothing goes ballistic.
func SpeedFor(cpuPct float64) float64 {
	if cpuPct < 0 || math.IsNaN(cpuPct) {
		cpuPct = 0
	}
	return 0.4 + 1.6*(1-math.Exp(-cpuPct/25))
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var titles = []string{
	"Captain", "Sir", "Lady", "Little", "Old", "Professor", "Admiral", "Doctor",
	"Baron", "Lil'", "Big", "Duchess", "Count", "Agent", "Chef", "Saint",
}

var epithets = []string{
	"the Bold", "the Shimmering", "the Sleepy", "the Swift", "of the Deep",
	"the Curious", "the Wise", "the Bubbly", "the Glimmering", "the Stoic",
	"the Unbothered", "the Magnificent", "the Snacky", "the Patient", "the Sparkly",
	"the Dramatic",
}

// Nickname gives a stable, silly name. Labels or a user-set nickname override
// this at a higher level.
func Nickname(name string) string {
	h := hash32("nick:" + name)
	pretty := PrettyName(name)
	if t := titles[(h>>1)%uint32(len(titles))]; h%2 == 0 && !strings.HasPrefix(pretty, t+" ") {
		return t + " " + pretty // not "Old Old Wiki"
	}
	return pretty + " " + epithets[(h>>1)%uint32(len(epithets))]
}

// PrettyName turns "immich_machine_learning" or "fun-homelab-tool-web-1" into
// "Immich Machine Learning" / "Fun Homelab Tool Web".
func PrettyName(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	// Drop a trailing Compose replica number ("-1").
	if len(parts) > 1 {
		if _, ok := parseInt(parts[len(parts)-1]); ok {
			parts = parts[:len(parts)-1]
		}
	}
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	if len(parts) == 0 {
		return name
	}
	return strings.Join(parts, " ")
}
