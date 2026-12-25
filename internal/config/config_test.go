package config

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8765" || c.DataDir != "/data" || c.PollInterval != 5*time.Second ||
		!c.ShowStopped || !c.Seasons || c.Logs || c.Demo || c.NotifyFormat != "json" || len(c.Hide) != 0 ||
		c.SampleRetention != 7*24*time.Hour {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if strings.Join(c.NotifyKinds, ",") != "sick,died,overate,frantic" {
		t.Errorf("notify kinds: %v", c.NotifyKinds)
	}
}

func TestOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{
		"TIDEPOOL_DEMO":              "yes",
		"TIDEPOOL_HIDE":              " buildx_* , tidepool* ,",
		"TIDEPOOL_HISTORY_RETENTION": "3d",
		"TIDEPOOL_STATS_INTERVAL":    "30s",
		"TIDEPOOL_SHOW_STOPPED":      "false",
		"TIDEPOOL_SEASONS":           "false",
		"TIDEPOOL_LOGS":              "true",
		"TIDEPOOL_NOTIFY_FORMAT":     "NTFY",
		"TIDEPOOL_AUTH_USER":         "me",
		"TIDEPOOL_AUTH_PASSWORD":     "pw",
		"TIDEPOOL_BASE_URL":          "http://nas:8765/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Demo || c.ShowStopped || c.Seasons || !c.Logs || c.StatsInterval != 30*time.Second || c.SampleRetention != 72*time.Hour {
		t.Errorf("overrides not applied: %+v", c)
	}
	if strings.Join(c.Hide, "|") != "buildx_*|tidepool*" {
		t.Errorf("hide list: %q", c.Hide)
	}
	if c.NotifyFormat != "ntfy" || c.BaseURL != "http://nas:8765" {
		t.Errorf("format/base: %q %q", c.NotifyFormat, c.BaseURL)
	}
}

func TestErrors(t *testing.T) {
	_, err := Load(env(map[string]string{
		"TIDEPOOL_POLL_INTERVAL":     "soon",
		"TIDEPOOL_DEMO":              "maybe",
		"TIDEPOOL_NOTIFY_FORMAT":     "pigeon",
		"TIDEPOOL_AUTH_USER":         "me",
		"TIDEPOOL_STATS_CONCURRENCY": "-1",
		"TIDEPOOL_STATS_INTERVAL":    "1s",
		"TIDEPOOL_HA_URL":            "http://ha:8123",
		"TIDEPOOL_HA_POLL":           "500ms",
	}))
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"TIDEPOOL_POLL_INTERVAL", "TIDEPOOL_DEMO", "pigeon", "set together", "CONCURRENCY", "at least 2s", "TIDEPOOL_HA_TOKEN", "TIDEPOOL_HA_POLL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %q: %v", want, err)
		}
	}
}

func TestHomeAssistant(t *testing.T) {
	c, err := Load(env(map[string]string{
		"TIDEPOOL_HA_URL": "http://ha:8123/", "TIDEPOOL_HA_TOKEN": "t",
		"TIDEPOOL_HA_PLAYERS": "media_player.office, media_player.*_speaker",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HAURL != "http://ha:8123" || len(c.HAPlayers) != 2 || c.HAPlayers[1] != "media_player.*_speaker" || c.HAPoll != 5*time.Second {
		t.Fatalf("%+v", c)
	}
}

func TestHosts(t *testing.T) {
	c, err := Load(env(map[string]string{"TIDEPOOL_HOSTS": " Mac=tcp://192.168.1.50:2375 , pi=unix:///x.sock,"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Hosts) != 2 || c.Hosts[0] != (HostSpec{"mac", "tcp://192.168.1.50:2375"}) || c.Hosts[1].Name != "pi" {
		t.Fatalf("%+v", c.Hosts)
	}
	_, err = Load(env(map[string]string{"TIDEPOOL_HOSTS": "nope,bad name=tcp://x:1,a=tcp://x:1,a=tcp://y:1"}))
	for _, want := range []string{`"nope"`, `"bad name"`, "listed twice"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %s in %v", want, err)
		}
	}
}

func TestHATokenCleaning(t *testing.T) {
	c, err := Load(env(map[string]string{"TIDEPOOL_HA_URL": "http://ha:8123", "TIDEPOOL_HA_TOKEN": " eyJabc.def\r\n"}))
	if err != nil || c.HAToken != "eyJabc.def" {
		t.Fatalf("%q %v", c.HAToken, err)
	}
	_, err = Load(env(map[string]string{"TIDEPOOL_HA_URL": "http://ha:8123", "TIDEPOOL_HA_TOKEN": "\x1b[DeyJabc.def"}))
	if err == nil || !strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "eyJ") {
		t.Fatalf("want a hidden-characters error without the token, got %v", err)
	}
}

func TestDigest(t *testing.T) {
	c, err := Load(env(map[string]string{"TIDEPOOL_DIGEST": "07:30", "TIDEPOOL_NOTIFY_URL": "http://ntfy/x"}))
	if err != nil || c.Digest != "07:30" || !c.Doctor {
		t.Fatalf("%+v %v", c.Digest, err)
	}
	for _, bad := range []map[string]string{
		{"TIDEPOOL_DIGEST": "8am", "TIDEPOOL_NOTIFY_URL": "http://ntfy/x"},
		{"TIDEPOOL_DIGEST": "08:00"}, // nowhere to send it
	} {
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
