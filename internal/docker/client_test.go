package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeDaemon(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_ping", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "OK") })
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") != "1" {
			t.Error("List must ask for all containers")
		}
		fmt.Fprint(w, `[{"Id":"abc","Names":["/plex"],"Image":"plex","State":"running","Status":"Up 1 hour (healthy)","Labels":{"a":"b"}}]`)
	})
	mux.HandleFunc("GET /containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "abc" {
			http.Error(w, `{"message":"No such container"}`, 404)
			return
		}
		fmt.Fprint(w, `{"Id":"abc","RestartCount":2,"State":{"Status":"running","Running":true,"ExitCode":0,
			"StartedAt":"2026-01-02T03:04:05.123456789Z","Health":{"Status":"healthy"}}}`)
	})
	mux.HandleFunc("GET /containers/{id}/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("one-shot") != "true" || r.URL.Query().Get("stream") != "false" {
			t.Error("stats must be one-shot")
		}
		fmt.Fprint(w, `{"read":"2026-01-02T03:04:05Z","cpu_stats":{"cpu_usage":{"total_usage":100},"system_cpu_usage":1000,"online_cpus":4},
			"memory_stats":{"usage":1000,"limit":5000,"stats":{"inactive_file":200}},"pids_stats":{"current":7},
			"networks":{"eth0":{"rx_bytes":10,"tx_bytes":20},"eth1":{"rx_bytes":1,"tx_bytes":2}}}`)
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"Name":"nas","NCPU":4,"MemTotal":123,"ServerVersion":"29","Architecture":"x86_64"}`)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		var f map[string][]string
		if err := json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f); err != nil || f["type"][0] != "container" {
			t.Errorf("bad filters: %q", r.URL.Query().Get("filters"))
		}
		fl := w.(http.Flusher)
		for _, a := range []string{"start", "die"} {
			fmt.Fprintf(w, `{"Type":"container","Action":"%s","Actor":{"ID":"abc","Attributes":{"name":"plex"}}}`+"\n", a)
			fl.Flush()
		}
	})
	return mux
}

func checkClient(t *testing.T, c *Client) {
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name() != "plex" {
		t.Fatalf("list: %+v %v", list, err)
	}
	in, err := c.Inspect(ctx, "abc")
	if err != nil || in.RestartCount != 2 || in.State.Health.Status != "healthy" {
		t.Fatalf("inspect: %+v %v", in, err)
	}
	if in.StartedAt().Year() != 2026 {
		t.Errorf("StartedAt: %v", in.StartedAt())
	}
	if _, err := c.Inspect(ctx, "nope"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("want 404 error, got %v", err)
	}
	st, err := c.Stats(ctx, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if st.MemoryUsed() != 800 {
		t.Errorf("MemoryUsed = %d", st.MemoryUsed())
	}
	if rx, tx := st.NetTotals(); rx != 11 || tx != 22 {
		t.Errorf("net = %d %d", rx, tx)
	}
	info, err := c.Info(ctx)
	if err != nil || info.NCPU != 4 {
		t.Fatalf("info: %+v %v", info, err)
	}
	evs, errs := c.Events(ctx)
	var got []string
	for ev := range evs {
		got = append(got, ev.Action)
	}
	<-errs
	if strings.Join(got, ",") != "start,die" {
		t.Errorf("events: %v", got)
	}
}

func TestClientTCP(t *testing.T) {
	srv := httptest.NewServer(fakeDaemon(t))
	defer srv.Close()
	c, err := New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	checkClient(t, c)
}

func TestClientUnixSocket(t *testing.T) {
	dir, err := tempShortDir()
	if err != nil {
		t.Skip("no short temp dir for a unix socket:", err)
	}
	sock := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets unavailable:", err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: fakeDaemon(t)}}
	srv.Start()
	defer srv.Close()
	c, err := New("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	checkClient(t, c)
}

func TestNewRejectsBadHosts(t *testing.T) {
	if _, err := New("ftp://x"); err == nil {
		t.Error("ftp should be rejected")
	}
	if c, err := New(""); err != nil || c == nil {
		t.Error("empty host should default to the unix socket")
	}
}

func TestMemoryUsedFallbacks(t *testing.T) {
	var s Stats
	s.MemoryStats.Usage = 100
	s.MemoryStats.Stats = map[string]uint64{"cache": 30}
	if s.MemoryUsed() != 70 {
		t.Errorf("cgroup v1 cache: %d", s.MemoryUsed())
	}
	s.MemoryStats.Stats = map[string]uint64{"inactive_file": 500}
	if s.MemoryUsed() != 100 {
		t.Errorf("never underflow: %d", s.MemoryUsed())
	}
	var c Container
	c.ID = "0123456789abcdef"
	if c.Name() != "0123456789ab" {
		t.Errorf("nameless container: %s", c.Name())
	}
	var in Inspect
	in.State.StartedAt = "0001-01-01T00:00:00Z"
	if !in.StartedAt().IsZero() {
		t.Error("docker's zero time should be zero")
	}
	_ = time.Second
}

// tempShortDir makes a short directory: unix socket paths are limited to
// ~104 bytes and macOS's default temp dir is long.
func tempShortDir() (string, error) {
	return os.MkdirTemp("/tmp", "tp")
}
