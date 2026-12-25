package server

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/docker"
	"github.com/MattHbrook/Tidepool/internal/engine"
)

// logTank adds Logs to the fake tank.
type logTank struct {
	*fakeTank
	block chan struct{} // if set, keep the stream open until closed
	tail  int
}

func (l *logTank) Logs(ctx context.Context, key string, tail int) (<-chan docker.LogLine, <-chan error, error) {
	if _, ok := l.Fish(key); !ok {
		return nil, nil, engine.ErrNoFish
	}
	l.tail = tail
	lines := make(chan docker.LogLine, 4)
	errs := make(chan error, 1)
	go func() {
		defer close(lines)
		lines <- docker.LogLine{Stream: "stdout", Text: "hello from " + key}
		lines <- docker.LogLine{Stream: "stderr", Text: "<b>not html</b>"}
		if l.block != nil {
			select {
			case <-l.block:
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			}
		}
		if key == "db" {
			errs <- errors.New("daemon went away")
			return
		}
		errs <- nil
	}()
	return lines, errs, nil
}

func readSSE(t *testing.T, body *bufio.Reader) []string {
	t.Helper()
	var out []string
	for {
		line, err := body.ReadString('\n')
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "event: ") || strings.HasPrefix(line, "data: ") {
			out = append(out, line)
		}
		if err != nil {
			return out
		}
	}
}

func TestLogsOffByDefault(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	s.Tank = &logTank{fakeTank: ft}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/fish/plex/logs", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "TIDEPOOL_LOGS") {
		t.Fatalf("code %d body %s", rec.Code, rec.Body)
	}
}

func TestLogsStream(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	lt := &logTank{fakeTank: ft}
	s.Tank, s.Logs = lt, true
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/fish/plex/logs?tail=20")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	got := strings.Join(readSSE(t, bufio.NewReader(resp.Body)), "\n")
	for _, want := range []string{`event: line`, `"text":"hello from plex"`, `"s":"stderr"`, `\u003cb\u003enot html`, `event: end`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if lt.tail != 20 {
		t.Errorf("tail = %d", lt.tail)
	}

	resp2, _ := http.Get(srv.URL + "/api/fish/db/logs")
	got2 := strings.Join(readSSE(t, bufio.NewReader(resp2.Body)), "\n")
	resp2.Body.Close()
	// The internal error stays in the server log, not the browser.
	if !strings.Contains(got2, "event: failed") || strings.Contains(got2, "daemon went away") || lt.tail != 50 {
		t.Errorf("failure stream: %s (tail %d)", got2, lt.tail)
	}

	resp3, _ := http.Get(srv.URL + "/api/fish/nobody/logs")
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Errorf("unknown fish: %d", resp3.StatusCode)
	}
}

func TestLogsConcurrencyCap(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	lt := &logTank{fakeTank: ft, block: make(chan struct{})}
	s.Tank, s.Logs = lt, true
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	defer close(lt.block)

	var open []*http.Response
	for i := 0; i < MaxLogStreams; i++ {
		resp, err := http.Get(srv.URL + "/api/fish/plex/logs")
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("stream %d: %v %v", i, err, resp)
		}
		open = append(open, resp)
	}
	resp, err := http.Get(srv.URL + "/api/fish/plex/logs")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("over the cap: %d", resp.StatusCode)
	}
	open[0].Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := http.Get(srv.URL + "/api/fish/plex/logs")
		if err != nil {
			t.Fatal(err)
		}
		code := resp.StatusCode
		resp.Body.Close()
		if code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot never freed: %d", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, r := range open[1:] {
		r.Body.Close()
	}
}
