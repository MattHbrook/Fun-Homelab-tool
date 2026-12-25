// Package docker is a deliberately tiny, read-only Docker Engine API client.
//
// Tidepool only ever issues GET requests (list, inspect, one-shot stats, events,
// info), which is exactly what a locked-down socket proxy allows. Using the raw
// HTTP API keeps the binary small and avoids pulling in the full Docker SDK.
package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Container is the subset of /containers/json that Tidepool needs.
type Container struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
}

// Name returns the container's primary name without the leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		if len(c.ID) >= 12 {
			return c.ID[:12]
		}
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// Inspect is the subset of /containers/{id}/json that Tidepool needs.
type Inspect struct {
	ID           string `json:"Id"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string  `json:"Status"`
		Running    bool    `json:"Running"`
		Paused     bool    `json:"Paused"`
		Restarting bool    `json:"Restarting"`
		OOMKilled  bool    `json:"OOMKilled"`
		ExitCode   int     `json:"ExitCode"`
		StartedAt  string  `json:"StartedAt"`
		FinishedAt string  `json:"FinishedAt"`
		Health     *Health `json:"Health"`
	} `json:"State"`
	HostConfig struct {
		Memory        int64 `json:"Memory"` // configured limit in bytes; 0 = none
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
}

// Health is a container's healthcheck state.
type Health struct {
	Status        string      `json:"Status"`
	FailingStreak int         `json:"FailingStreak"`
	Log           []HealthRun `json:"Log"`
}

// HealthRun is one healthcheck run.
type HealthRun struct {
	ExitCode int    `json:"ExitCode"`
	Output   string `json:"Output"`
}

// HealthOutput is the output of the most recent healthcheck run, if any.
func (i Inspect) HealthOutput() string {
	if i.State.Health == nil || len(i.State.Health.Log) == 0 {
		return ""
	}
	return i.State.Health.Log[len(i.State.Health.Log)-1].Output
}

// FinishedAt parses State.FinishedAt; zero time if unknown.
func (i Inspect) FinishedAt() time.Time {
	t, err := time.Parse(time.RFC3339Nano, i.State.FinishedAt)
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

// StartedAt parses State.StartedAt; zero time if unknown.
func (i Inspect) StartedAt() time.Time {
	t, err := time.Parse(time.RFC3339Nano, i.State.StartedAt)
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

// Stats is the subset of a one-shot /containers/{id}/stats sample we use.
type Stats struct {
	Read     time.Time `json:"read"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	PidsStats struct {
		Current uint64 `json:"current"`
	} `json:"pids_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
}

// MemoryUsed returns working-set memory the same way `docker stats` does:
// usage minus page cache (inactive_file on cgroup v2, cache on v1).
func (s Stats) MemoryUsed() uint64 {
	u := s.MemoryStats.Usage
	sub := s.MemoryStats.Stats["inactive_file"]
	if sub == 0 {
		sub = s.MemoryStats.Stats["total_inactive_file"]
	}
	if sub == 0 {
		sub = s.MemoryStats.Stats["cache"]
	}
	if sub < u {
		return u - sub
	}
	return u
}

// NetTotals sums rx/tx bytes over all interfaces.
func (s Stats) NetTotals() (rx, tx uint64) {
	for _, n := range s.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	return
}

// Info is the subset of /info we display.
type Info struct {
	Name            string `json:"Name"`
	NCPU            int    `json:"NCPU"`
	MemTotal        int64  `json:"MemTotal"`
	ServerVersion   string `json:"ServerVersion"`
	OperatingSystem string `json:"OperatingSystem"`
	Architecture    string `json:"Architecture"`
}

// Event is a Docker engine event (container scope only).
type Event struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

// Source is what the tank engine needs from Docker. The demo package provides
// a fake implementation so the UI can be explored without a Docker daemon.
type Source interface {
	List(ctx context.Context) ([]Container, error)
	Inspect(ctx context.Context, id string) (Inspect, error)
	Stats(ctx context.Context, id string) (Stats, error)
	Info(ctx context.Context) (Info, error)
	Events(ctx context.Context) (<-chan Event, <-chan error)
	Ping(ctx context.Context) error
}

// Client talks to the Docker Engine API over a unix socket or TCP.
type Client struct {
	http *http.Client // for short requests
	long *http.Client // for the event stream (no timeout)
	base string
}

// New builds a client from a DOCKER_HOST-style address:
// unix:///var/run/docker.sock, tcp://socket-proxy:2375, or http(s)://host:port.
func New(host string) (*Client, error) {
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("parse docker host %q: %w", host, err)
	}
	tr := &http.Transport{
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	base := ""
	switch u.Scheme {
	case "unix":
		sock := u.Path
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
		base = "http://docker"
	case "tcp", "http":
		base = "http://" + u.Host
	case "https":
		base = "https://" + u.Host
	default:
		return nil, fmt.Errorf("unsupported docker host scheme %q", u.Scheme)
	}
	return &Client{
		http: &http.Client{Transport: tr, Timeout: 15 * time.Second},
		long: &http.Client{Transport: tr},
		base: base,
	}, nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("docker GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Ping checks the daemon (or proxy) is reachable.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/_ping", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker ping: %s", resp.Status)
	}
	return nil
}

// List returns all containers, including stopped ones.
func (c *Client) List(ctx context.Context) ([]Container, error) {
	var out []Container
	err := c.getJSON(ctx, "/containers/json?all=1", &out)
	return out, err
}

// Inspect returns detailed state for one container.
func (c *Client) Inspect(ctx context.Context, id string) (Inspect, error) {
	var out Inspect
	err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", &out)
	return out, err
}

// Stats takes a single, fast (one-shot) stats sample.
func (c *Client) Stats(ctx context.Context, id string) (Stats, error) {
	var out Stats
	err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", &out)
	return out, err
}

// Info returns daemon information.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var out Info
	err := c.getJSON(ctx, "/info", &out)
	return out, err
}

// Events streams container events until ctx is cancelled or the stream breaks.
// The error channel receives exactly one value when the stream ends.
func (c *Client) Events(ctx context.Context) (<-chan Event, <-chan error) {
	events := make(chan Event, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		filters := url.QueryEscape(`{"type":["container"]}`)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/events?filters="+filters, nil)
		if err != nil {
			errs <- err
			return
		}
		resp, err := c.long.Do(req)
		if err != nil {
			errs <- err
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			errs <- fmt.Errorf("docker events: %s", resp.Status)
			return
		}
		dec := json.NewDecoder(bufio.NewReader(resp.Body))
		for {
			var ev Event
			if err := dec.Decode(&ev); err != nil {
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					err = ctx.Err()
					if err == nil {
						err = io.EOF
					}
				}
				errs <- err
				return
			}
			select {
			case events <- ev:
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			}
		}
	}()
	return events, errs
}
