package tank

import (
	"fmt"
	"testing"
)

func TestClassifyVariant(t *testing.T) {
	cases := []struct{ name, image, want string }{
		{"plex", "linuxserver/plex", SpeciesAngelfish},
		{"jellyfin", "jellyfin/jellyfin", SpeciesAngelfish},
		{"sonarr", "lscr.io/linuxserver/sonarr", VariantButterflyfish},
		{"radarr-travel", "lscr.io/linuxserver/radarr", VariantButterflyfish},
		{"prowlarr", "lscr.io/linuxserver/prowlarr", VariantButterflyfish},
		{"maintainerr", "ghcr.io/jorenn92/maintainerr", VariantButterflyfish},
		{"qbittorrent", "lscr.io/linuxserver/qbittorrent", VariantBarracuda},
		{"unpackerr", "golift/unpackerr", VariantBarracuda},
		{"seerr", "ghcr.io/seerr-team/seerr", VariantClownfish},
		{"tautulli", "lscr.io/linuxserver/tautulli", VariantClownfish},
		{"immich_server", "ghcr.io/immich-app/immich-server", VariantDiscus},
		{"audiobookshelf", "ghcr.io/advplyr/audiobookshelf", VariantDiscus},
	}
	for _, c := range cases {
		sp := ClassifySpecies(c.name, c.image, nil)
		if sp != SpeciesAngelfish {
			t.Fatalf("%s: species %s, want angelfish (variants must not change the role)", c.name, sp)
		}
		if got := ClassifyVariant(sp, c.name, c.image, nil); got != c.want {
			t.Errorf("%s: variant %s, want %s", c.name, got, c.want)
		}
	}
	other := []struct{ name, image, species, want string }{
		{"dozzle", "amir20/dozzle", SpeciesPuffer, VariantBoxfish},
		{"uptime-kuma", "louislam/uptime-kuma", SpeciesPuffer, SpeciesPuffer},
		{"immich_redis", "valkey/valkey", SpeciesCrab, VariantShrimp},
		{"immich_postgres", "ghcr.io/immich-app/postgres", SpeciesCrab, SpeciesCrab},
		{"govee2mqtt", "ghcr.io/wez/govee2mqtt", SpeciesOctopus, VariantSquid},
		{"homeassistant", "ghcr.io/home-assistant/home-assistant", SpeciesOctopus, SpeciesOctopus},
		{"cloudflared", "cloudflare/cloudflared", SpeciesJellyfish, SpeciesJellyfish},
	}
	for _, c := range other {
		sp := ClassifySpecies(c.name, c.image, nil)
		if sp != c.species {
			t.Fatalf("%s: species %s, want %s", c.name, sp, c.species)
		}
		if got := ClassifyVariant(sp, c.name, c.image, nil); got != c.want {
			t.Errorf("%s: variant %s, want %s", c.name, got, c.want)
		}
	}

	// Plain apps get one of the app shapes, stably.
	seen := map[string]bool{}
	for i := 0; i < 40; i++ {
		n := fmt.Sprintf("app-%d", i)
		v := ClassifyVariant(SpeciesFish, n, "x", nil)
		if v != ClassifyVariant(SpeciesFish, n, "x", nil) {
			t.Fatal("app variant not stable")
		}
		seen[v] = true
	}
	if len(seen) != 3 {
		t.Errorf("apps should use all three shapes, got %v", seen)
	}

	// Labels.
	if v := ClassifyVariant(SpeciesAngelfish, "plex", "plex", map[string]string{"tidepool.variant": "Discus"}); v != VariantDiscus {
		t.Errorf("variant label: %s", v)
	}
	if v := ClassifyVariant(SpeciesAngelfish, "plex", "plex", map[string]string{"tidepool.variant": "squid"}); v != SpeciesAngelfish {
		t.Errorf("a variant from another species must be ignored: %s", v)
	}
	if v := ClassifyVariant(SpeciesAngelfish, "sonarr", "sonarr", map[string]string{"tidepool.species": "angelfish"}); v != SpeciesAngelfish {
		t.Errorf("species label without variant should use the species shape: %s", v)
	}
	if v := ClassifyVariant(SpeciesTurtle, "restic", "restic", nil); v != SpeciesTurtle {
		t.Errorf("species without variants: %s", v)
	}
}

func TestSpreadHues(t *testing.T) {
	var fish []Fish
	add := func(project string, names ...string) {
		for _, n := range names {
			fish = append(fish, Fish{Key: n, Project: project, Hue: Hue(n, project, nil)})
		}
	}
	add("media-stack", "agregarr", "maintainerr", "prowlarr", "qbittorrent", "radarr", "seerr", "sonarr", "tautulli", "unpackerr")
	add("travel-media-stack", "radarr-travel", "seerr-travel", "sonarr-travel")
	add("immich", "immich_server", "immich_postgres", "immich_redis")
	fish = append(fish, Fish{Key: "plex", Hue: 311}, Fish{Key: "labelled", Project: "media-stack", Hue: 42, HueFixed: true})

	before := append([]Fish(nil), fish...)
	SpreadHues(fish)

	hues := map[string]int{}
	for _, f := range fish {
		hues[f.Key] = f.Hue
		if f.Hue < 0 || f.Hue >= 360 {
			t.Fatalf("%s hue %d out of range", f.Key, f.Hue)
		}
	}
	if hues["plex"] != 311 || hues["labelled"] != 42 {
		t.Errorf("no-project and labelled fish must keep their hue: %v", hues)
	}
	// Members of a big school get distinct shades.
	media := []string{"agregarr", "maintainerr", "prowlarr", "qbittorrent", "radarr", "seerr", "sonarr", "tautulli", "unpackerr"}
	for i := 1; i < len(media); i++ {
		if d := hueDist(hues[media[i]], hues[media[i-1]]); d < 8 {
			t.Errorf("%s and %s only %d° apart", media[i-1], media[i], d)
		}
	}
	// ...but stay one family.
	for _, m := range media {
		if d := hueDist(hues[m], hues["agregarr"]); d > 90 {
			t.Errorf("%s drifted %d° from its school", m, d)
		}
	}
	// The two media stacks no longer share a colour.
	centre := func(names ...string) int { return hues[names[len(names)/2]] }
	if d := hueDist(centre(media...), centre("radarr-travel", "seerr-travel", "sonarr-travel")); d < 40 {
		t.Errorf("media-stack and travel-media-stack centres only %d° apart", d)
	}
	// Deterministic.
	again := append([]Fish(nil), before...)
	SpreadHues(again)
	for i := range again {
		if again[i].Hue != fish[i].Hue {
			t.Fatalf("not deterministic for %s", again[i].Key)
		}
	}
}

func TestToneRange(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < 50; i++ {
		v := Tone(fmt.Sprint("c", i))
		if v < -1 || v > 1 {
			t.Fatalf("tone %d", v)
		}
		seen[v] = true
	}
	if len(seen) != 3 {
		t.Errorf("tones used: %v", seen)
	}
}
