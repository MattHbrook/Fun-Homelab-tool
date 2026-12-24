package ha

import (
	"testing"
	"time"
)

func TestDecorOf(t *testing.T) {
	now := time.Now()
	cases := []struct {
		s      State
		kind   string
		active bool
		state  string
	}{
		{st("light.kitchen", "on", now, map[string]any{"friendly_name": "Kitchen", "rgb_color": []any{255.0, 120.0, 0.0}}), DecorAnemone, true, "on"},
		{st("light.porch", "off", now, nil), DecorAnemone, false, "off"},
		{st("binary_sensor.front_door", "on", now, map[string]any{"device_class": "door"}), DecorClam, true, "open"},
		{st("binary_sensor.back_window", "off", now, map[string]any{"device_class": "window"}), DecorClam, false, "closed"},
		{st("lock.front", "locked", now, nil), DecorClam, false, "locked"},
		{st("cover.garage", "open", now, nil), DecorClam, true, "open"},
		{st("person.matt", "home", now, nil), DecorHermit, true, "home"},
		{st("person.guest", "not_home", now, nil), DecorHermit, false, "away"},
		{st("person.other", "Work", now, nil), DecorHermit, false, "Work"},
		{st("sensor.office_temp", "71.6", now, map[string]any{"device_class": "temperature", "unit_of_measurement": "°F"}), DecorWater, true, "71.6 °F"},
		{st("sensor.power", "120", now, map[string]any{"unit_of_measurement": "W"}), DecorGlass, false, "120 W"},
		{st("switch.fan", "on", now, nil), DecorGlass, true, "on"},
		{st("light.broken", "unavailable", now, nil), DecorAnemone, false, "unavailable"},
		{st("binary_sensor.gone_door", "unavailable", now, map[string]any{"device_class": "door"}), DecorClam, false, "unavailable"},
	}
	for _, c := range cases {
		d := DecorOf(c.s)
		if d.Kind != c.kind || d.Active != c.active || d.State != c.state {
			t.Errorf("%s: got %s/%v/%q, want %s/%v/%q", c.s.EntityID, d.Kind, d.Active, d.State, c.kind, c.active, c.state)
		}
	}
	if d := DecorOf(cases[0].s); d.Name != "Kitchen" || len(d.Color) != 3 || d.Color[1] != 120 {
		t.Errorf("light colour: %+v", d)
	}
	if d := DecorOf(cases[9].s); d.Value != 22 {
		t.Errorf("°F should convert to °C: %v", d.Value)
	}
}

func TestBuildDecorOrderAndCap(t *testing.T) {
	var states []State
	for i := 0; i < MaxDecor+5; i++ {
		states = append(states, st("light.l"+string(rune('a'+i)), "on", time.Now(), nil))
	}
	states = append(states, st("person.matt", "home", time.Now(), nil))
	out := BuildDecor(states, []string{"person.*", "light.*"})
	if len(out) != MaxDecor || out[0].Entity != "person.matt" || out[1].Entity != "light.la" {
		t.Fatalf("got %d, first %s %s", len(out), out[0].Entity, out[1].Entity)
	}
}
