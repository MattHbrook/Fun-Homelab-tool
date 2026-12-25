package docker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type stub struct {
	mu      sync.Mutex
	name    string
	list    []Container
	listErr error
	events  chan Event
	logID   string
	statsID string
}

func (s *stub) List(context.Context) ([]Container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Container(nil), s.list...), s.listErr
}
func (s *stub) Inspect(_ context.Context, id string) (Inspect, error) { return Inspect{ID: id}, nil }
func (s *stub) Stats(_ context.Context, id string) (Stats, error) {
	s.mu.Lock()
	s.statsID = id
	s.mu.Unlock()
	return Stats{}, nil
}
func (s *stub) Info(context.Context) (Info, error) { return Info{Name: s.name}, nil }
func (s *stub) Ping(context.Context) error         { return nil }
func (s *stub) Events(ctx context.Context) (<-chan Event, <-chan error) {
	out, errs := make(chan Event), make(chan error, 1)
	go func() {
		defer close(out)
		for {
			select {
			case ev := <-s.events:
				out <- ev
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			}
		}
	}()
	return out, errs
}
func (s *stub) Logs(_ context.Context, id string, _ int, _ bool) (<-chan LogLine, <-chan error) {
	s.logID = id
	l, e := make(chan LogLine, 1), make(chan error, 1)
	l <- LogLine{Text: s.name}
	close(l)
	e <- nil
	return l, e
}
func (s *stub) setErr(err error) { s.mu.Lock(); s.listErr = err; s.mu.Unlock() }

func TestMulti(t *testing.T) {
	nas := &stub{name: "nas", list: []Container{{ID: "a1", Names: []string{"/plex"}}}, events: make(chan Event, 1)}
	mac := &stub{name: "macbook", list: []Container{{ID: "b2", Names: []string{"/plex"}}}, events: make(chan Event, 1)}
	m := NewMulti(nas, []Named{{Name: "mac", Src: mac}})
	ctx := context.Background()

	list, err := m.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %+v", err, list)
	}
	if list[0].Name() != "plex" || list[0].ID != "a1" || list[1].Name() != "mac:plex" || list[1].ID != "mac:b2" {
		t.Fatalf("names/ids: %+v", list)
	}
	if in, _ := m.Inspect(ctx, "mac:b2"); in.ID != "mac:b2" {
		t.Errorf("inspect id %q", in.ID)
	}
	m.Stats(ctx, "mac:b2")
	m.Stats(ctx, "a1")
	if mac.statsID != "b2" || nas.statsID != "a1" {
		t.Errorf("stats routed to mac=%q nas=%q", mac.statsID, nas.statsID)
	}
	if _, err := m.Stats(ctx, "pi:zz"); err == nil {
		t.Error("unknown host should fail")
	}
	lines, _ := m.Logs(ctx, "mac:b2", 5, false)
	if l := <-lines; l.Text != "macbook" || mac.logID != "b2" {
		t.Errorf("logs routed wrong: %+v %q", l, mac.logID)
	}

	// An extra host going down keeps its last containers and is reported.
	m.Info(ctx)
	mac.setErr(errors.New("connection refused"))
	list, err = m.List(ctx)
	if err != nil || len(list) != 2 || list[1].Name() != "mac:plex" {
		t.Fatalf("down host should keep its fish: %v %+v", err, list)
	}
	hs := m.HostStates()
	if len(hs) != 2 || hs[0].Label != "nas" || !hs[0].Up || hs[1].Up || hs[1].Error == "" || hs[1].Label != "mac (macbook)" {
		t.Fatalf("host states %+v", hs)
	}
	mac.setErr(nil)
	m.now = func() time.Time { return time.Now().Add(2 * ExtraHostRetry) } // past the back-off
	m.List(ctx)
	if !m.HostStates()[1].Up {
		t.Error("host should be back up")
	}

	// The primary failing fails the list.
	nas.setErr(errors.New("down"))
	if _, err := m.List(ctx); err == nil {
		t.Error("primary failure should fail List")
	}
}

func TestMultiEvents(t *testing.T) {
	nas := &stub{name: "nas", events: make(chan Event, 1)}
	mac := &stub{name: "mac", events: make(chan Event, 1)}
	m := NewMulti(nas, []Named{{Name: "mac", Src: mac}})
	ctx, cancel := context.WithCancel(context.Background())
	evs, errs := m.Events(ctx)
	nas.events <- Event{Action: "start", Actor: struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	}{ID: "a1"}}
	mac.events <- Event{Action: "die", Actor: struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	}{ID: "b2"}}
	got := map[string]bool{}
	for len(got) < 2 {
		select {
		case ev := <-evs:
			got[ev.Actor.ID] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("got %v", got)
		}
	}
	if !got["a1"] || !got["mac:b2"] {
		t.Fatalf("got %v", got)
	}
	cancel()
	for range evs {
	}
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
}

func TestSplitHost(t *testing.T) {
	for in, want := range map[string][2]string{"plex": {"", "plex"}, "mac:plex": {"mac", "plex"}, ":x": {"", ":x"}} {
		h, r := SplitHost(in)
		if h != want[0] || r != want[1] {
			t.Errorf("%q → %q %q", in, h, r)
		}
	}
}

func TestMultiBacksOffDownHosts(t *testing.T) {
	nas := &stub{name: "nas"}
	mac := &stub{name: "mac", list: []Container{{ID: "b2", Names: []string{"/x"}}}}
	m := NewMulti(nas, []Named{{Name: "mac", Src: mac}})
	clock := time.Unix(1000, 0)
	m.now = func() time.Time { return clock }
	ctx := context.Background()
	m.List(ctx)
	mac.setErr(errors.New("down"))
	m.List(ctx) // fails, starts backing off
	mac.setErr(nil)
	mac.mu.Lock()
	mac.list = []Container{{ID: "b3", Names: []string{"/y"}}}
	mac.mu.Unlock()
	list, _ := m.List(ctx) // within the back-off: not asked, old list kept
	if len(list) != 1 || list[0].Name() != "mac:x" || m.HostStates()[1].Up {
		t.Fatalf("during back-off: %+v %+v", list, m.HostStates())
	}
	clock = clock.Add(ExtraHostRetry + time.Second)
	list, _ = m.List(ctx)
	if len(list) != 1 || list[0].Name() != "mac:y" || !m.HostStates()[1].Up {
		t.Fatalf("after back-off: %+v %+v", list, m.HostStates())
	}
}

func TestMultiDownHostFailsFast(t *testing.T) {
	nas := &stub{name: "nas", list: []Container{{ID: "a1", Names: []string{"/plex"}}}}
	mac := &stub{name: "macbook", list: []Container{{ID: "b2", Names: []string{"/web"}}}}
	m := NewMulti(nas, []Named{{Name: "mac", Src: mac}})
	ctx := context.Background()
	if _, err := m.List(ctx); err != nil {
		t.Fatal(err)
	}
	mac.setErr(errors.New("no route to host"))
	list, err := m.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("cached list should survive: %v %+v", err, list)
	}
	mac.statsID = ""
	if _, err := m.Stats(ctx, "mac:b2"); err == nil {
		t.Error("stats for a down host should fail")
	}
	if _, err := m.Inspect(ctx, "mac:b2"); err == nil {
		t.Error("inspect for a down host should fail")
	}
	if mac.statsID != "" {
		t.Error("a down host should not be asked for stats")
	}
	// Once the backoff is over and the host answers again, routing resumes.
	m.now = func() time.Time { return time.Now().Add(ExtraHostRetry + time.Second) }
	mac.setErr(nil)
	if _, err := m.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stats(ctx, "mac:b2"); err != nil || mac.statsID != "b2" {
		t.Errorf("stats after recovery: %v %q", err, mac.statsID)
	}
}
