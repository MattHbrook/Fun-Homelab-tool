package tank

import (
	"sort"
	"strings"
)

// Variants are the body shapes within a species. A species is a container's
// role (Media, Database...) and stays what the legend, census and search use;
// the variant only changes how the creature looks, and where it can, says
// what kind of app it is: in Media, players are angelfish, the *arr apps
// butterflyfish, downloaders barracuda.
const (
	VariantButterflyfish = "butterflyfish"
	VariantBarracuda     = "barracuda"
	VariantClownfish     = "clownfish"
	VariantDiscus        = "discus"
	VariantBoxfish       = "boxfish"
	VariantTang          = "tang"
	VariantGuppy         = "guppy"
	VariantShrimp        = "shrimp"
	VariantSquid         = "squid"
)

// SpeciesVariants lists each species' variants; the first is the species'
// own shape. Species not listed have only their own shape.
var SpeciesVariants = map[string][]string{
	SpeciesAngelfish: {SpeciesAngelfish, VariantButterflyfish, VariantBarracuda, VariantClownfish, VariantDiscus},
	SpeciesPuffer:    {SpeciesPuffer, VariantBoxfish},
	SpeciesFish:      {SpeciesFish, VariantTang, VariantGuppy},
	SpeciesCrab:      {SpeciesCrab, VariantShrimp},
	SpeciesOctopus:   {SpeciesOctopus, VariantSquid},
}

// VariantRole says what each variant stands for, for the field guide.
var VariantRole = map[string]string{
	SpeciesAngelfish:     "media servers and players",
	VariantButterflyfish: "the *arr family and indexers",
	VariantBarracuda:     "downloaders and transcoders",
	VariantClownfish:     "requests and watch stats",
	VariantDiscus:        "photo, book and audiobook libraries",
	SpeciesPuffer:        "dashboards, uptime and alerts",
	VariantBoxfish:       "logs, exporters and container managers",
	SpeciesFish:          "apps",
	VariantTang:          "apps",
	VariantGuppy:         "apps",
	SpeciesCrab:          "databases",
	VariantShrimp:        "caches and search indexes",
	SpeciesOctopus:       "home automation hubs",
	VariantSquid:         "MQTT, Zigbee and device bridges",
}

// Keyword rules per species, checked in order; no match means the species'
// own shape. Apps have no meaningful split, so they pick a shape by name.
var variantRules = map[string][]struct {
	variant  string
	keywords []string
}{
	SpeciesAngelfish: {
		{VariantDiscus, []string{"immich", "photoprism", "audiobookshelf", "kavita", "komga", "calibre", "librephotos", "lychee", "booklore"}},
		{VariantClownfish, []string{"seerr", "ombi", "tautulli", "wizarr", "doplarr", "requestrr"}},
		{VariantBarracuda, []string{"qbittorrent", "transmission", "sabnzbd", "nzbget", "deluge", "rtorrent", "rutorrent", "aria2", "jdownloader", "unpackerr", "tdarr", "handbrake", "autobrr", "cross-seed"}},
		{VariantButterflyfish, []string{"arr", "jackett", "flaresolverr", "maintainerr", "recyclarr", "notifiarr", "autoscan"}},
	},
	SpeciesPuffer: {
		{VariantBoxfish, []string{"dozzle", "loki", "promtail", "alloy", "exporter", "cadvisor", "portainer", "watchtower", "diun", "dockge", "komodo", "socket-proxy", "logs"}},
	},
	SpeciesCrab: {
		{VariantShrimp, []string{"redis", "valkey", "memcached", "dragonfly", "keydb", "meilisearch", "elasticsearch", "opensearch", "typesense", "etcd"}},
	},
	SpeciesOctopus: {
		{VariantSquid, []string{"mqtt", "mosquitto", "zigbee", "zwave", "z-wave", "govee", "esphome", "deconz", "matter", "ring-mqtt", "frigate-hass"}},
	},
}

// ClassifyVariant picks the body shape for a container of the given species.
// A `tidepool.variant` label naming one of the species' variants wins.
func ClassifyVariant(species, name, image string, labels map[string]string) string {
	variants := SpeciesVariants[species]
	if len(variants) == 0 {
		return species
	}
	if v := strings.ToLower(strings.TrimSpace(labels["tidepool.variant"])); v != "" {
		for _, known := range variants {
			if v == known {
				return v
			}
		}
	}
	// A species set by label gets its own shape unless a variant is named too.
	if strings.TrimSpace(labels["tidepool.species"]) != "" {
		return species
	}
	if species == SpeciesFish {
		return variants[hash32("variant:"+name)%uint32(len(variants))]
	}
	hay := strings.ToLower(name + " " + image + " " + labels["com.docker.compose.service"])
	for _, rule := range variantRules[species] {
		for _, kw := range rule.keywords {
			if strings.Contains(hay, kw) {
				return rule.variant
			}
		}
	}
	return species
}

// Tone is a stable lightness nudge (-1, 0 or +1) so neighbours in a school
// differ in shade as well as hue.
func Tone(name string) int { return int(hash32("tone:"+name)%3) - 1 }

// SpreadHues gives each Compose project's creatures their own shades. Members
// of a project share a colour family spread across an arc (wider for bigger
// projects), and projects are kept apart on the colour wheel where possible,
// so two big stacks don't end up the same colour. Creatures with a
// `tidepool.hue` label and creatures outside any project keep their hue.
func SpreadHues(fish []Fish) {
	type group struct {
		key     string
		members []int
		base    int
		arc     int
	}
	byKey := map[string]*group{}
	for i, f := range fish {
		if f.HueFixed || f.Project == "" {
			continue
		}
		k := f.Host + "|" + f.Project
		g := byKey[k]
		if g == nil {
			g = &group{key: k, base: int(hash32("project:"+f.Project) % 360)}
			byKey[k] = g
		}
		g.members = append(g.members, i)
	}
	groups := make([]*group, 0, len(byKey))
	for _, g := range byKey {
		g.arc = min(90, 14*(len(g.members)-1))
		groups = append(groups, g)
	}
	// Biggest schools claim their colour first; ties by name so the result
	// doesn't depend on map order.
	sort.Slice(groups, func(i, j int) bool {
		if len(groups[i].members) != len(groups[j].members) {
			return len(groups[i].members) > len(groups[j].members)
		}
		return groups[i].key < groups[j].key
	})
	var placed []*group
	for _, g := range groups {
		best, bestGap := g.base, -1
		for try := 0; try < 12; try++ {
			cand := (g.base + try*137) % 360 // golden-angle steps
			gap := 1 << 30
			for _, p := range placed {
				need := (p.arc+g.arc)/2 + 24
				gap = min(gap, hueDist(cand, p.base)-need)
			}
			if gap >= 0 {
				best = cand
				break
			}
			if gap > bestGap || bestGap == -1 {
				best, bestGap = cand, gap
			}
		}
		g.base = best
		placed = append(placed, g)

		sort.Slice(g.members, func(a, b int) bool { return fish[g.members[a]].Key < fish[g.members[b]].Key })
		n := len(g.members)
		for i, idx := range g.members {
			h := g.base
			if n > 1 {
				h = g.base - g.arc/2 + i*g.arc/(n-1)
			}
			fish[idx].Hue = ((h % 360) + 360) % 360
		}
	}
}

func hueDist(a, b int) int {
	d := ((a-b)%360 + 360) % 360
	return min(d, 360-d)
}
