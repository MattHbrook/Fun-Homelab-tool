package ha

import (
	"context"
	"log/slog"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Decor kinds: how an entity shows up on the reef floor.
const (
	DecorAnemone = "anemone" // lights: glow in the light's colour when on
	DecorClam    = "clam"    // doors, windows, covers, locks: open or shut
	DecorHermit  = "hermit"  // people: a hermit crab at home, or an empty shell
	DecorWater   = "water"   // a temperature sensor: tints the water
	DecorGlass   = "glass"   // anything else: sea glass that glows when "on"
)

// Decor is one Home Assistant entity as reef scenery.
type Decor struct {
	Entity string  `json:"entity"`
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	State  string  `json:"state"` // human-readable, e.g. "on", "open", "away", "21.5 °C"
	Active bool    `json:"active"`
	Color  []int   `json:"color,omitempty"` // rgb for lights
	Value  float64 `json:"value,omitempty"` // temperature in °C for water
}

var openingClasses = map[string]bool{
	"door": true, "window": true, "opening": true, "garage_door": true, "garage": true, "lock": true,
}

// DecorOf maps an entity state to reef decor.
func DecorOf(s State) Decor {
	d := Decor{Entity: s.EntityID, Name: s.Name(), State: s.State}
	unavailable := s.State == "unavailable" || s.State == "unknown"
	switch dom := s.Domain(); {
	case dom == "light" || dom == "switch" && strings.Contains(s.EntityID, "light"):
		d.Kind = DecorAnemone
		d.Active = s.State == "on"
		d.Color = rgbOf(s)
	case dom == "cover" || dom == "lock" ||
		dom == "binary_sensor" && openingClasses[s.Attr("device_class")]:
		d.Kind = DecorClam
		switch dom {
		case "lock":
			d.Active = s.State == "unlocked" || s.State == "open" || s.State == "opening"
		case "cover":
			d.Active = s.State == "open" || s.State == "opening"
		default:
			d.Active = s.State == "on"
			if !unavailable {
				d.State = map[bool]string{true: "open", false: "closed"}[d.Active]
			}
		}
	case dom == "person" || dom == "device_tracker":
		d.Kind = DecorHermit
		d.Active = s.State == "home"
		if !d.Active && !unavailable && s.State == "not_home" {
			d.State = "away"
		}
	case dom == "sensor" && s.Attr("device_class") == "temperature":
		d.Kind = DecorWater
		if v, err := strconv.ParseFloat(s.State, 64); err == nil {
			unit := s.Attr("unit_of_measurement")
			c := v
			if strings.Contains(unit, "F") {
				c = (v - 32) * 5 / 9
			}
			d.Value = math.Round(c*10) / 10
			d.Active = true
			d.State = strconv.FormatFloat(v, 'f', -1, 64) + " " + unit
		}
	default:
		d.Kind = DecorGlass
		switch strings.ToLower(s.State) {
		case "on", "open", "home", "playing", "active", "true", "unlocked", "detected":
			d.Active = true
		}
		if u := s.Attr("unit_of_measurement"); u != "" && !unavailable {
			d.State += " " + u
		}
	}
	if unavailable {
		d.Active = false
	}
	return d
}

func rgbOf(s State) []int {
	v, ok := s.Attributes["rgb_color"].([]any)
	if !ok || len(v) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, x := range v {
		f, ok := x.(float64)
		if !ok {
			return nil
		}
		out[i] = int(math.Max(0, math.Min(255, f)))
	}
	return out
}

// MaxDecor caps how many entities become decor, to keep the floor readable.
const MaxDecor = 24

// WatchDecor polls the configured entities and calls set when the decor
// changes. Order follows the configured patterns, then entity id.
func WatchDecor(ctx context.Context, c *Client, patterns []string, every time.Duration, log *slog.Logger, set func([]Decor)) {
	var last []Decor
	failing := false
	tick := func() {
		pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		states, err := c.Fetch(pctx, patterns, nil)
		cancel()
		if err != nil {
			if !failing && ctx.Err() == nil {
				log.Warn("home assistant: can't read decor entities", "err", err)
			}
			failing = true
			return // keep showing the last known decor
		}
		if failing {
			log.Info("home assistant: reading decor entities again")
			failing = false
		}
		out := BuildDecor(states, patterns)
		if !reflect.DeepEqual(out, last) {
			last = out
			set(out)
		}
	}
	tick()
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			tick()
		}
	}
}

// BuildDecor turns states into decor, ordered by which pattern matched first,
// then by entity id, capped at MaxDecor.
func BuildDecor(states []State, patterns []string) []Decor {
	rank := func(id string) int {
		for i, p := range patterns {
			if Matches([]string{p}, id) {
				return i
			}
		}
		return len(patterns)
	}
	sort.SliceStable(states, func(i, j int) bool {
		ri, rj := rank(states[i].EntityID), rank(states[j].EntityID)
		if ri != rj {
			return ri < rj
		}
		return states[i].EntityID < states[j].EntityID
	})
	out := make([]Decor, 0, len(states))
	for _, s := range states {
		if len(out) == MaxDecor {
			break
		}
		out = append(out, DecorOf(s))
	}
	return out
}
