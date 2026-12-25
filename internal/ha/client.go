// Package ha is a small, read-only Home Assistant REST client: Tidepool only
// reads entity states (GET /api/states). The long-lived access token stays on
// the server and is never sent to the browser.
package ha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// State is one entity's state as /api/states returns it.
type State struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastChanged time.Time      `json:"last_changed"`
	LastUpdated time.Time      `json:"last_updated"`
}

// Attr returns a string attribute, or "".
func (s State) Attr(k string) string {
	switch v := s.Attributes[k].(type) {
	case string:
		return v
	case float64:
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%f", v), "0"), ".")
	case bool:
		if v {
			return "true"
		}
		return "false"
	}
	return ""
}

// Name is the friendly name, falling back to the entity id.
func (s State) Name() string {
	if n := s.Attr("friendly_name"); n != "" {
		return n
	}
	return s.EntityID
}

// Domain is the part of the entity id before the dot.
func (s State) Domain() string {
	d, _, _ := strings.Cut(s.EntityID, ".")
	return d
}

// ErrNotFound is returned for an entity that doesn't exist.
var ErrNotFound = errors.New("entity not found")

// Client reads states from Home Assistant.
type Client struct {
	base  string
	token string
	http  *http.Client

	// A short-lived shared copy of /api/states, so the music and decor
	// watchers don't each download the whole state dump every poll.
	mu       sync.Mutex
	shareFor time.Duration
	cached   []State
	cachedAt time.Time
	now      func() time.Time
}

// ShareStates lets callers within d of each other reuse one /api/states
// download. Zero turns sharing off.
func (c *Client) ShareStates(d time.Duration) {
	c.mu.Lock()
	c.shareFor = d
	c.mu.Unlock()
}

// New makes a client for a base URL like http://homeassistant.local:8123.
func New(base, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("home assistant url %q: want http(s)://host:port", base)
	}
	return &Client{base: u.String(), token: token, http: &http.Client{Timeout: 10 * time.Second}, now: time.Now}, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("home assistant rejected the token (%s)", resp.Status)
	default:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("home assistant GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// States returns every entity's state.
func (c *Client) States(ctx context.Context) ([]State, error) {
	c.mu.Lock()
	if c.shareFor > 0 && c.cached != nil && c.now().Sub(c.cachedAt) < c.shareFor {
		out := c.cached
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()
	var out []State
	if err := c.get(ctx, "/api/states", &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cached, c.cachedAt = out, c.now()
	c.mu.Unlock()
	return out, nil
}

// State returns one entity's state.
func (c *Client) State(ctx context.Context, id string) (State, error) {
	var out State
	err := c.get(ctx, "/api/states/"+url.PathEscape(id), &out)
	return out, err
}

// hasGlob reports whether a pattern uses glob syntax.
func hasGlob(p string) bool { return strings.ContainsAny(p, "*?[") }

// Fetch returns the states matching patterns (exact ids or globs). Exact ids
// only are fetched one by one; any glob means one /api/states call, filtered.
// Missing exact ids are skipped.
func (c *Client) Fetch(ctx context.Context, patterns []string, match func(State) bool) ([]State, error) {
	globs := false
	for _, p := range patterns {
		globs = globs || hasGlob(p)
	}
	if len(patterns) > 0 && !globs {
		var out []State
		for _, id := range patterns {
			s, err := c.State(ctx, id)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if match == nil || match(s) {
				out = append(out, s)
			}
		}
		return out, nil
	}
	all, err := c.States(ctx)
	if err != nil {
		return nil, err
	}
	var out []State // a new slice: all may be shared with another watcher
	for _, s := range all {
		if (len(patterns) == 0 || Matches(patterns, s.EntityID)) && (match == nil || match(s)) {
			out = append(out, s)
		}
	}
	return out, nil
}
