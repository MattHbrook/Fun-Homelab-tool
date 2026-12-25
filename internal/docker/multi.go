package docker

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Named is an extra Docker host with a short name.
type Named struct {
	Name string
	Src  Source
}

// HostState describes one host of a Multi source.
type HostState struct {
	Name  string // "" for the primary host
	Label string // what to call it: the host's own name, or the configured one
	Up    bool
	Error string `json:",omitempty"`
}

// Multi joins a primary Docker host with extra named hosts into one Source.
//
// The primary host's containers keep their names and IDs, so an existing
// single-host tank keeps its fish, nicknames and history. Containers on an
// extra host are named "host:container" and their IDs "host:id". Docker names
// can't contain ':', so the two can never collide.
//
// If an extra host is unreachable, its last known containers are kept (they
// freeze rather than being journaled as vanished) and HostStates reports it.
// Only the primary host failing makes List fail.
type Multi struct {
	primary Source
	extras  []Named

	mu          sync.Mutex
	cache       map[string][]Container // last good list per extra host
	errs        map[string]string
	primaryName string // the primary host's own name, from Info
	labels      map[string]string
	retryAt     map[string]time.Time // don't wait on a down host again before this
	now         func() time.Time
}

// NewMulti builds a combined source.
func NewMulti(primary Source, extras []Named) *Multi {
	return &Multi{primary: primary, extras: extras, cache: map[string][]Container{}, errs: map[string]string{}, labels: map[string]string{}, retryAt: map[string]time.Time{}, now: time.Now}
}

// ExtraHostTimeout bounds how long a refresh waits for an extra host, and
// ExtraHostRetry is how long a host that failed is left alone before the next
// try, so one unplugged machine doesn't slow the whole tank down.
var (
	ExtraHostTimeout = 3 * time.Second
	ExtraHostRetry   = 30 * time.Second
)

// SplitHost splits "host:rest" into its parts; a value without a host prefix
// belongs to the primary host ("").
func SplitHost(s string) (host, rest string) {
	if i := strings.IndexByte(s, ':'); i > 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

func (m *Multi) route(id string) (Source, string, string, error) {
	host, raw := SplitHost(id)
	if host == "" {
		return m.primary, "", raw, nil
	}
	for _, x := range m.extras {
		if x.Name == host {
			if m.isDown(host) {
				// Fail fast: a request to an unreachable host would hold a
				// stats slot until it timed out and slow the whole tank.
				return nil, "", "", fmt.Errorf("docker host %q is unreachable", host)
			}
			return x.Src, host, raw, nil
		}
	}
	return nil, "", "", fmt.Errorf("unknown docker host %q", host)
}

// isDown reports whether an extra host failed recently and is being left alone.
func (m *Multi) isDown(host string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now().Before(m.retryAt[host])
}

func prefixed(host string, c Container) Container {
	c.ID = host + ":" + c.ID
	names := make([]string, len(c.Names))
	for i, n := range c.Names {
		names[i] = "/" + host + ":" + strings.TrimPrefix(n, "/")
	}
	if len(names) == 0 {
		names = []string{"/" + host + ":" + c.ID}
	}
	c.Names = names
	return c
}

// List implements Source.
func (m *Multi) List(ctx context.Context) ([]Container, error) {
	type res struct {
		name string
		list []Container
		err  error
	}
	results := make(chan res, len(m.extras))
	m.mu.Lock()
	now := m.now()
	var ask []Named
	for _, x := range m.extras {
		if now.Before(m.retryAt[x.Name]) {
			continue // recently down: keep its last list without waiting on it
		}
		ask = append(ask, x)
	}
	m.mu.Unlock()
	for _, x := range ask {
		go func(x Named) {
			cctx, cancel := context.WithTimeout(ctx, ExtraHostTimeout)
			defer cancel()
			l, err := x.Src.List(cctx)
			results <- res{x.Name, l, err}
		}(x)
	}
	out, perr := m.primary.List(ctx)
	if perr != nil {
		// drain so the goroutines can finish
		for range ask {
			<-results
		}
		return nil, perr
	}
	got := map[string]res{}
	for range ask {
		r := <-results
		got[r.name] = r
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.extras {
		r, asked := got[x.Name]
		if !asked {
			// skipped while backing off
		} else if r.err != nil {
			m.errs[x.Name] = r.err.Error()
			m.retryAt[x.Name] = m.now().Add(ExtraHostRetry)
		} else {
			delete(m.retryAt, x.Name)
			delete(m.errs, x.Name)
			l := make([]Container, len(r.list))
			for i, c := range r.list {
				l[i] = prefixed(x.Name, c)
			}
			m.cache[x.Name] = l
		}
		out = append(out, m.cache[x.Name]...)
	}
	return out, nil
}

// Inspect implements Source.
func (m *Multi) Inspect(ctx context.Context, id string) (Inspect, error) {
	src, host, raw, err := m.route(id)
	if err != nil {
		return Inspect{}, err
	}
	in, err := src.Inspect(ctx, raw)
	if host != "" {
		in.ID = host + ":" + in.ID
	}
	return in, err
}

// Stats implements Source.
func (m *Multi) Stats(ctx context.Context, id string) (Stats, error) {
	src, _, raw, err := m.route(id)
	if err != nil {
		return Stats{}, err
	}
	return src.Stats(ctx, raw)
}

// Logs implements LogSource when the owning host's source does.
func (m *Multi) Logs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error) {
	src, _, raw, err := m.route(id)
	if err == nil {
		if ls, ok := src.(LogSource); ok {
			return ls.Logs(ctx, raw, tail, follow)
		}
		err = fmt.Errorf("this host can't read logs")
	}
	lines, errs := make(chan LogLine), make(chan error, 1)
	close(lines)
	errs <- err
	return lines, errs
}

// Info returns the primary host's info, and remembers every host's name.
func (m *Multi) Info(ctx context.Context) (Info, error) {
	info, err := m.primary.Info(ctx)
	if err == nil {
		m.mu.Lock()
		m.primaryName = info.Name
		m.mu.Unlock()
	}
	// Ask the extra hosts in parallel, skipping any that are known to be down,
	// so one unplugged machine costs at most one timeout, not one each.
	var wg sync.WaitGroup
	for _, x := range m.extras {
		if m.isDown(x.Name) {
			continue
		}
		wg.Add(1)
		go func(x Named) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, ExtraHostTimeout)
			defer cancel()
			xi, xerr := x.Src.Info(cctx)
			if xerr == nil && xi.Name != "" {
				m.mu.Lock()
				m.labels[x.Name] = xi.Name
				m.mu.Unlock()
			}
		}(x)
	}
	wg.Wait()
	return info, err
}

// Ping checks the primary host.
func (m *Multi) Ping(ctx context.Context) error { return m.primary.Ping(ctx) }

// Events merges every host's event stream. Extra hosts reconnect on their own;
// the merged stream ends when the primary's does.
func (m *Multi) Events(ctx context.Context) (<-chan Event, <-chan error) {
	out := make(chan Event, 64)
	errs := make(chan error, 1)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, x := range m.extras {
		wg.Add(1)
		go func(x Named) {
			defer wg.Done()
			backoff := time.Second
			for ctx.Err() == nil {
				evs, xerrs := x.Src.Events(ctx)
				started := time.Now()
				for ev := range evs {
					ev.Actor.ID = x.Name + ":" + ev.Actor.ID
					select {
					case out <- ev:
					case <-ctx.Done():
					}
				}
				<-xerrs
				if time.Since(started) > time.Minute {
					backoff = time.Second
				}
				select {
				case <-time.After(backoff):
				case <-ctx.Done():
				}
				backoff = min(backoff*2, 30*time.Second)
			}
		}(x)
	}
	go func() {
		pevs, perrs := m.primary.Events(ctx)
		for ev := range pevs {
			select {
			case out <- ev:
			case <-ctx.Done():
			}
		}
		err := <-perrs
		cancel()
		wg.Wait()
		close(out)
		errs <- err
	}()
	return out, errs
}

// HostStates lists the primary host and each extra one, with reachability.
func (m *Multi) HostStates() []HostState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []HostState{{Name: "", Label: m.primaryName, Up: true}}
	for _, x := range m.extras {
		label := x.Name
		if l := m.labels[x.Name]; l != "" && !strings.EqualFold(l, x.Name) {
			label = x.Name + " (" + l + ")"
		}
		e := m.errs[x.Name]
		out = append(out, HostState{Name: x.Name, Label: label, Up: e == "", Error: e})
	}
	return out
}
