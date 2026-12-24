// Package server serves the Tidepool web UI and its JSON / SSE API.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MattHbrook/Fun-Homelab-tool/internal/docker"
	"github.com/MattHbrook/Fun-Homelab-tool/internal/engine"
	"github.com/MattHbrook/Fun-Homelab-tool/internal/store"
	"github.com/MattHbrook/Fun-Homelab-tool/internal/tank"
)

// Tank is the part of the engine the server needs (an interface for tests).
type Tank interface {
	Snapshot() engine.Snapshot
	Fish(key string) (tank.Fish, bool)
	Subscribe() (<-chan engine.Update, func())
	SetNickname(ctx context.Context, key, nickname string) error
}

// LogTank is implemented by tanks that can tail container logs.
type LogTank interface {
	Logs(ctx context.Context, key string, tail int) (<-chan docker.LogLine, <-chan error, error)
}

// Server holds dependencies.
type Server struct {
	Tank     Tank
	Store    *store.Store
	Static   fs.FS
	User     string
	Pass     string
	Log      *slog.Logger
	Version  string
	Settings map[string]any // non-secret settings shown in the UI
	Logs     bool           // serve /api/fish/{key}/logs (TIDEPOOL_LOGS)

	logSlots chan struct{} // caps concurrent log streams
}

// MaxLogStreams caps how many log tails can be open at once.
const MaxLogStreams = 8

// Handler builds the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.logSlots = make(chan struct{}, MaxLogStreams)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /api/tank", s.tank)
	mux.HandleFunc("GET /api/stream", s.stream)
	mux.HandleFunc("GET /api/journal", s.journal)
	mux.HandleFunc("GET /api/fish/{key}", s.fish)
	mux.HandleFunc("PUT /api/fish/{key}/nickname", s.nickname)
	mux.HandleFunc("GET /api/fish/{key}/logs", s.logs)
	mux.HandleFunc("GET /api/ha", s.ha)
	mux.HandleFunc("GET /api/about", s.about)
	mux.Handle("GET /", s.static())
	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
		if r.URL.Path != "/healthz" && s.User != "" {
			u, p, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(s.User)) != 1 ||
				subtle.ConstantTimeCompare([]byte(p), []byte(s.Pass)) != 1 {
				h.Set("WWW-Authenticate", `Basic realm="Tidepool", charset="UTF-8"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "database: " + err.Error()})
		return
	}
	snap := s.Tank.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "docker": snap.Connected, "fish": len(snap.Fish)})
}

func (s *Server) tank(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Tank.Snapshot())
}

func (s *Server) about(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.Version, "settings": s.Settings, "species": tank.AllSpecies, "roles": tank.Role,
	})
}

// stream is a Server-Sent Events feed: a "tank" event with the full snapshot
// whenever it changes, and a "journal" event with new entries.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // let reverse proxies stream

	updates, cancel := s.Tank.Subscribe()
	defer cancel()

	send := func(event string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err := w.Write([]byte("event: " + event + "\ndata: " + string(b) + "\n\n")); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	_, _ = w.Write([]byte("retry: 3000\n\n"))
	if !send("tank", s.Tank.Snapshot()) {
		return
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			// A real event (not a comment) so the browser's watchdog sees it.
			if !send("ping", map[string]int64{"t": time.Now().Unix()}) {
				return
			}
		case u, ok := <-updates:
			if !ok {
				return
			}
			if len(u.Entries) > 0 && !send("journal", u.Entries) {
				return
			}
			if u.Snapshot != nil && !send("tank", u.Snapshot) {
				return
			}
		}
	}
}

func (s *Server) journal(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jq := store.JournalQuery{Key: q.Get("key"), Severity: q.Get("severity")}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "before must be a number")
			return
		}
		jq.BeforeID = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "limit must be a number")
			return
		}
		jq.Limit = n
	}
	entries, err := s.Store.Journal(r.Context(), jq)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// Downsample keeps at most max points by averaging fixed-size buckets.
func Downsample(pts []store.Sample, max int) []store.Sample {
	if max <= 0 || len(pts) <= max {
		return pts
	}
	out := make([]store.Sample, 0, max)
	size := float64(len(pts)) / float64(max)
	for i := 0; i < max; i++ {
		lo, hi := int(float64(i)*size), int(float64(i+1)*size)
		if hi > len(pts) {
			hi = len(pts)
		}
		if lo >= hi {
			continue
		}
		var cpu float64
		var mem uint64
		for _, p := range pts[lo:hi] {
			cpu += p.CPU
			mem += p.Mem
		}
		n := hi - lo
		out = append(out, store.Sample{Time: pts[hi-1].Time, CPU: cpu / float64(n), Mem: mem / uint64(n)})
	}
	return out
}

func (s *Server) fish(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	f, ok := s.Tank.Fish(key)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such creature")
		return
	}
	hours := 24
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 24*31 {
			hours = n
		}
	}
	samples, err := s.Store.Samples(r.Context(), key, time.Now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	entries, err := s.Store.Journal(r.Context(), store.JournalQuery{Key: key, Limit: 30})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"fish": f, "samples": Downsample(samples, 160), "journal": entries,
	})
}

// logs streams a creature's recent and new log lines as Server-Sent Events:
// "line" events ({t, s, text}), then "end" when the container's output ends,
// or "failed" with a message.
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	lt, ok := s.Tank.(LogTank)
	if !s.Logs || !ok {
		writeErr(w, http.StatusNotFound, "logs are turned off; set TIDEPOOL_LOGS=true to show them")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	tail := 50
	if v := r.URL.Query().Get("tail"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 500 {
			tail = n
		}
	}
	select {
	case s.logSlots <- struct{}{}:
		defer func() { <-s.logSlots }()
	default:
		writeErr(w, http.StatusTooManyRequests, "too many log viewers open; close one and try again")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	lines, errs, err := lt.Logs(ctx, r.PathValue("key"), tail)
	if errors.Is(err, engine.ErrNoFish) {
		writeErr(w, http.StatusNotFound, "no such creature")
		return
	} else if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(event string, v any) bool {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		return true
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				if err := <-errs; err != nil && ctx.Err() == nil {
					send("failed", map[string]string{"error": err.Error()})
				} else {
					send("end", map[string]string{})
				}
				flusher.Flush()
				return
			}
			if !send("line", l) {
				return
			}
			// flush once the burst of buffered lines has been written
			if len(lines) == 0 {
				flusher.Flush()
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ctx.Done():
			return
		}
	}
}

// MaxNickname is the longest nickname accepted, in characters.
const MaxNickname = 40

func (s *Server) nickname(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		// Requiring JSON forces a CORS preflight, which blocks cross-site forms.
		writeErr(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	var body struct {
		Nickname string `json:"nickname"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	nick := strings.Join(strings.Fields(body.Nickname), " ")
	if utf8.RuneCountInString(nick) > MaxNickname {
		writeErr(w, http.StatusBadRequest, "nickname too long (max 40 characters)")
		return
	}
	key := r.PathValue("key")
	if _, ok := s.Tank.Fish(key); !ok {
		writeErr(w, http.StatusNotFound, "no such creature")
		return
	}
	if err := s.Tank.SetNickname(r.Context(), key, nick); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "no such creature")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	f, _ := s.Tank.Fish(key)
	writeJSON(w, http.StatusOK, f)
}

// HASummary is a flat object that is easy to use from a Home Assistant
// RESTful sensor (value_template + json_attributes).
type HASummary struct {
	State     string   `json:"state"`
	Mood      int      `json:"mood"`
	Color     string   `json:"color"`
	RGB       [3]int   `json:"rgb"`
	Fish      int      `json:"fish"`
	Running   int      `json:"running"`
	Sick      int      `json:"sick"`
	Ghosts    int      `json:"ghosts"`
	Sleeping  int      `json:"sleeping"`
	SickNames []string `json:"sick_names"`
	GhostList []string `json:"ghost_names"`
	Reasons   []string `json:"reasons"`
	LastEvent string   `json:"last_event"`
	Connected bool     `json:"connected"`
}

// HexToRGB converts "#rrggbb" to an [r,g,b] triple.
func HexToRGB(hex string) [3]int {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return [3]int{}
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		if err != nil {
			return [3]int{}
		}
		out[i] = int(v)
	}
	return out
}

func (s *Server) ha(w http.ResponseWriter, r *http.Request) {
	snap := s.Tank.Snapshot()
	sum := HASummary{
		State: snap.Mood.Label, Mood: snap.Mood.Score, Color: snap.Mood.Color, RGB: HexToRGB(snap.Mood.Color),
		Fish: snap.Counts.Total, Running: snap.Counts.Running, Sick: snap.Counts.Sick,
		Ghosts: snap.Counts.Ghosts, Sleeping: snap.Counts.Sleeping, Reasons: snap.Mood.Reasons,
		Connected: snap.Connected, SickNames: []string{}, GhostList: []string{},
	}
	for _, f := range snap.Fish {
		switch f.Condition {
		case tank.CondSick, tank.CondFrantic:
			sum.SickNames = append(sum.SickNames, f.Name)
		case tank.CondGhost:
			sum.GhostList = append(sum.GhostList, f.Name)
		}
	}
	if es, err := s.Store.Journal(r.Context(), store.JournalQuery{Limit: 1}); err == nil && len(es) > 0 {
		sum.LastEvent = es[0].Title
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) static() http.Handler {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" || strings.HasSuffix(r.URL.Path, ".webmanifest") {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		files.ServeHTTP(w, r)
	})
}
