package ha

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func st(id, state string, changed time.Time, attrs map[string]any) State {
	return State{EntityID: id, State: state, Attributes: attrs, LastChanged: changed}
}

func TestPickPlaying(t *testing.T) {
	now := time.Now()
	states := []State{
		st("light.kitchen", "on", now, map[string]any{"media_title": "nope"}),
		st("media_player.tv", "playing", now, map[string]any{"media_title": "A Film", "media_content_type": "movie"}),
		st("media_player.kitchen", "paused", now, map[string]any{"media_title": "Paused song"}),
		st("media_player.old", "playing", now.Add(-time.Hour), map[string]any{"media_title": "Older", "media_artist": "X"}),
		st("media_player.office", "playing", now.Add(-time.Minute), map[string]any{
			"friendly_name": "Office", "media_title": "Weightless", "media_artist": "Marconi Union",
			"media_album_name": "Ambient", "media_content_type": "music"}),
		st("media_player.empty", "playing", now, map[string]any{}),
	}
	got := PickPlaying(states)
	if got == nil || got.Entity != "media_player.office" || got.Player != "Office" || got.Title != "Weightless" ||
		got.Artist != "Marconi Union" || got.Album != "Ambient" {
		t.Fatalf("got %+v", got)
	}
	if got.BPM != GuessBPM("Weightless", "Marconi Union") || got.BPM < 76 || got.BPM > 132 {
		t.Errorf("bpm %d", got.BPM)
	}
	if PickPlaying(states[:3]) != nil {
		t.Error("films, paused players and non-players are not music")
	}
}

func TestGuessBPMStable(t *testing.T) {
	seen := map[int]bool{}
	for _, s := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		b := GuessBPM(s, "artist")
		if b != GuessBPM(s, "artist") || b < 76 || b > 132 {
			t.Fatalf("bpm %d", b)
		}
		seen[b] = true
	}
	if len(seen) < 3 {
		t.Error("tempos should vary between songs")
	}
}

func TestMatches(t *testing.T) {
	p := []string{"media_player.office", "media_player.*_speaker"}
	for id, want := range map[string]bool{
		"media_player.office": true, "media_player.backyard_speaker": true, "media_player.tv": false,
	} {
		if Matches(p, id) != want {
			t.Errorf("%s: want %v", id, want)
		}
	}
}

func fakeHA(t *testing.T, calls *[]string, mu *sync.Mutex, states []State) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*calls = append(*calls, r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "401: Unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/states" {
			json.NewEncoder(w).Encode(states)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/states/")
		for _, s := range states {
			if s.EntityID == id {
				json.NewEncoder(w).Encode(s)
				return
			}
		}
		http.Error(w, `{"message":"Entity not found."}`, http.StatusNotFound)
	}))
}

func TestFetch(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	states := []State{
		st("media_player.office", "playing", time.Now(), map[string]any{"media_title": "x"}),
		st("media_player.tv", "off", time.Now(), nil),
		st("light.desk", "on", time.Now(), nil),
	}
	srv := fakeHA(t, &calls, &mu, states)
	defer srv.Close()
	c, err := New(srv.URL+"/", "secret")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// exact ids: fetched one by one, missing ones skipped
	got, err := c.Fetch(ctx, []string{"media_player.office", "media_player.gone"}, IsMediaPlayer)
	if err != nil || len(got) != 1 || got[0].EntityID != "media_player.office" {
		t.Fatalf("exact: %v %+v", err, got)
	}
	if calls[0] != "/api/states/media_player.office" || len(calls) != 2 {
		t.Errorf("calls %v", calls)
	}
	// no patterns: everything, filtered to media players
	got, _ = c.Fetch(ctx, nil, IsMediaPlayer)
	if len(got) != 2 {
		t.Errorf("all players: %+v", got)
	}
	// globs: one /api/states call
	calls = nil
	got, _ = c.Fetch(ctx, []string{"media_player.t*"}, IsMediaPlayer)
	if len(got) != 1 || got[0].EntityID != "media_player.tv" || len(calls) != 1 || calls[0] != "/api/states" {
		t.Errorf("glob: %+v calls %v", got, calls)
	}

	bad, _ := New(srv.URL, "wrong")
	if _, err := bad.States(ctx); err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("bad token: %v", err)
	}
	if _, err := New("homeassistant:8123", "x"); err == nil {
		t.Error("a url without a scheme should be rejected")
	}
}

func TestWatchMusic(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	states := []State{st("media_player.office", "playing", time.Now(), map[string]any{"media_title": "Song", "friendly_name": "Office"})}
	srv := fakeHA(t, &calls, &mu, states)
	defer srv.Close()
	c, _ := New(srv.URL, "secret")
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan *Track, 4)
	go WatchMusic(ctx, c, nil, 20*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)), func(tr *Track) { got <- tr })
	select {
	case tr := <-got:
		if tr == nil || tr.Title != "Song" || tr.Player != "Office" {
			t.Fatalf("got %+v", tr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no track")
	}
	// unchanged state: no repeat calls to set
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case tr := <-got:
		t.Fatalf("set called again for the same track: %+v", tr)
	default:
	}
}

func TestSharedStates(t *testing.T) {
	var calls []string
	var mu sync.Mutex
	states := []State{
		st("media_player.office", "playing", time.Now(), map[string]any{"media_title": "Song"}),
		st("light.kitchen", "on", time.Now(), nil),
	}
	srv := fakeHA(t, &calls, &mu, states)
	defer srv.Close()
	c, _ := New(srv.URL, "secret")
	c.ShareStates(time.Minute)
	ctx := context.Background()
	players, err := c.Fetch(ctx, nil, IsMediaPlayer)
	if err != nil || len(players) != 1 {
		t.Fatalf("players: %v %+v", err, players)
	}
	lights, err := c.Fetch(ctx, []string{"light.*"}, nil)
	if err != nil || len(lights) != 1 || lights[0].EntityID != "light.kitchen" {
		t.Fatalf("lights: %v %+v", err, lights)
	}
	// Filtering one watcher's view must not change the other's.
	all, _ := c.States(ctx)
	if len(all) != 2 || all[0].EntityID != "media_player.office" {
		t.Fatalf("shared states were modified: %+v", all)
	}
	mu.Lock()
	n := len(calls)
	mu.Unlock()
	if n != 1 {
		t.Errorf("want one download, got %d: %v", n, calls)
	}
}
