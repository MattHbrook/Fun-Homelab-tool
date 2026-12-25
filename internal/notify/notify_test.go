package notify

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/tank"
)

var entry = tank.Entry{Key: "plex", Nickname: "Sir Plex", Kind: tank.KindSick, Severity: tank.SevBad,
	Title: "Sir Plex looks green around the gills", Detail: "Healthcheck failing", Time: time.Unix(1700000000, 0).UTC()}

func TestNilWhenUnconfigured(t *testing.T) {
	if New("", "json", nil, time.Minute, "", nil) != nil {
		t.Fatal("no URL should mean no notifier")
	}
	var n *Notifier
	n.Handle(entry) // must not panic
}

func TestFilterAndCooldown(t *testing.T) {
	n := New("http://x", "json", []string{"sick"}, 10*time.Minute, "", nil)
	clock := time.Unix(0, 0)
	n.now = func() time.Time { return clock }
	if !n.ShouldSend(entry) {
		t.Fatal("first sick should send")
	}
	if n.ShouldSend(entry) {
		t.Fatal("cooldown should suppress repeat")
	}
	other := entry
	other.Key = "sonarr"
	if !n.ShouldSend(other) {
		t.Fatal("cooldown is per creature")
	}
	clock = clock.Add(11 * time.Minute)
	if !n.ShouldSend(entry) {
		t.Fatal("cooldown should expire")
	}
	woke := entry
	woke.Kind = tank.KindWoke
	if n.ShouldSend(woke) {
		t.Fatal("unselected kinds are filtered")
	}
	all := New("http://x", "json", []string{"all"}, 0, "", nil)
	if !all.ShouldSend(woke) {
		t.Fatal("'all' selects every kind")
	}
}

func TestSendJSONAndNtfy(t *testing.T) {
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()

	n := New(srv.URL, "json", []string{"sick"}, 0, "http://nas:8765", nil)
	if err := n.Send(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Fish != "plex" || p.Kind != "sick" || p.Source != "tidepool" || p.URL != "http://nas:8765/#fish=plex" {
		t.Errorf("payload: %+v", p)
	}
	if got.Header.Get("Content-Type") != "application/json" {
		t.Error("content type")
	}

	n = New(srv.URL, "ntfy", []string{"sick"}, 0, "", nil)
	if err := n.Send(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("Title") == "" || got.Header.Get("Priority") != "high" || string(body) != "Healthcheck failing (plex)" {
		t.Errorf("ntfy request: %v %q", got.Header, body)
	}
}

func TestSendReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv.Close()
	n := New(srv.URL, "json", nil, 0, "", nil)
	if err := n.Send(context.Background(), entry); err == nil {
		t.Fatal("non-2xx should be an error")
	}
}

func TestDigest(t *testing.T) {
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	// The kind filter doesn't apply: TIDEPOOL_DIGEST is the opt-in.
	n := New(srv.URL, "json", []string{"sick"}, time.Hour, "http://nas:8765", nil)
	if err := n.Digest(context.Background(), "The Tidepool Times", "All quiet on the reef", "/times?date=2026-12-24", time.Now()); err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindDigest || p.Title != "The Tidepool Times" || p.URL != "http://nas:8765/times?date=2026-12-24" || p.Fish != "" {
		t.Errorf("payload: %+v", p)
	}
	n = New(srv.URL, "ntfy", nil, 0, "http://nas:8765", nil)
	if err := n.Digest(context.Background(), "The Tidepool Times", "All quiet", "/times", time.Now()); err != nil {
		t.Fatal(err)
	}
	if string(body) != "All quiet" || got.Header.Get("Click") != "http://nas:8765/times" || got.Header.Get("Tags") != "newspaper,tropical_fish" {
		t.Errorf("ntfy: %v %q", got.Header, body)
	}
	var none *Notifier
	if err := none.Digest(context.Background(), "", "", "", time.Now()); err != nil {
		t.Error(err)
	}
}

func TestFailuresNeverLogTheWebhookPath(t *testing.T) {
	// Nothing listens here, so the POST fails with a dial error.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	n := New("http://"+addr+"/api/webhook/SECRET-ID", "json", nil, 0, "", nil)
	err := n.Send(context.Background(), entry)
	if err == nil || strings.Contains(err.Error(), "SECRET-ID") || !strings.Contains(err.Error(), addr) {
		t.Fatalf("error should name the host but not the secret path: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	n = New(srv.URL+"/hook/SECRET-ID", "ntfy", nil, 0, "", nil)
	if err := n.Send(context.Background(), entry); err == nil || strings.Contains(err.Error(), "SECRET-ID") {
		t.Fatalf("status error leaks the path: %v", err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var internalHit atomic.Bool
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { internalHit.Store(true) }))
	defer internal.Close()
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/containers/json", http.StatusFound)
	}))
	defer hook.Close()
	n := New(hook.URL+"/hook", "json", nil, 0, "", nil)
	err := n.Send(context.Background(), entry)
	if err == nil || !strings.Contains(err.Error(), "redirected") {
		t.Fatalf("a redirect should be reported, got %v", err)
	}
	if internalHit.Load() {
		t.Fatal("the notifier followed a redirect to another host")
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"http://homeassistant.local:8123/api/webhook/abc": "http://homeassistant.local:8123/…",
		"https://ntfy.sh/my-secret-topic":                 "https://ntfy.sh/…",
		"::not a url":                                     "the webhook",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}
