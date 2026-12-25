// Package notify sends journal entries to a webhook: a Home Assistant
// webhook trigger, ntfy, or anything that accepts a JSON POST.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Payload is the JSON body sent in "json" format.
type Payload struct {
	Source   string    `json:"source"`
	Kind     string    `json:"kind"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Message  string    `json:"message"`
	Fish     string    `json:"fish"`
	Nickname string    `json:"nickname"`
	Species  string    `json:"species"`
	Time     time.Time `json:"time"`
	URL      string    `json:"url,omitempty"`
}

// Notifier posts selected journal entries, rate-limited per creature+kind.
type Notifier struct {
	URL      string
	Format   string // json | ntfy
	Kinds    map[string]bool
	Cooldown time.Duration
	BaseURL  string
	Client   *http.Client
	Log      *slog.Logger

	mu   sync.Mutex
	last map[string]time.Time
	now  func() time.Time
}

// New builds a notifier; returns nil when url is empty.
func New(url, format string, kinds []string, cooldown time.Duration, baseURL string, log *slog.Logger) *Notifier {
	if url == "" {
		return nil
	}
	k := map[string]bool{}
	for _, s := range kinds {
		k[s] = true
	}
	return &Notifier{
		URL: url, Format: format, Kinds: k, Cooldown: cooldown, BaseURL: baseURL,
		Client: &http.Client{Timeout: 10 * time.Second}, Log: log,
		last: map[string]time.Time{}, now: time.Now,
	}
}

// ShouldSend applies the kind filter and per-creature cooldown.
func (n *Notifier) ShouldSend(e tank.Entry) bool {
	if !n.Kinds[e.Kind] && !n.Kinds["all"] {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	key := e.Key + "|" + e.Kind
	now := n.now()
	if t, ok := n.last[key]; ok && now.Sub(t) < n.Cooldown {
		return false
	}
	n.last[key] = now
	return true
}

// Handle is the engine callback. It sends asynchronously.
func (n *Notifier) Handle(e tank.Entry) {
	if n == nil || !n.ShouldSend(e) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := n.Send(ctx, e); err != nil && n.Log != nil {
			n.Log.Warn("notification failed", "err", err)
		}
	}()
}

// Build creates the HTTP request for an entry.
func (n *Notifier) Build(ctx context.Context, e tank.Entry) (*http.Request, error) {
	link := ""
	if n.BaseURL != "" && e.Key != "" {
		link = n.BaseURL + "/#fish=" + url.PathEscape(e.Key)
	}
	return n.build(ctx, e, link)
}

// KindDigest is the notification kind of the morning paper.
const KindDigest = "digest"

// Digest sends the day's edition of the Tidepool Times. It isn't a journal
// entry, so the kind filter and cooldown don't apply: setting
// TIDEPOOL_DIGEST is the opt-in. path is the edition's link, like
// "/times?date=2026-12-24", used when TIDEPOOL_BASE_URL is set.
func (n *Notifier) Digest(ctx context.Context, title, message, path string, at time.Time) error {
	if n == nil {
		return nil
	}
	link := ""
	if n.BaseURL != "" {
		link = n.BaseURL + path
	}
	req, err := n.build(ctx, tank.Entry{Kind: KindDigest, Severity: tank.SevInfo, Title: title, Detail: message, Time: at}, link)
	if err != nil {
		return err
	}
	return n.do(req)
}

func (n *Notifier) build(ctx context.Context, e tank.Entry, link string) (*http.Request, error) {
	switch n.Format {
	case "ntfy":
		body := e.Detail
		if e.Key != "" {
			body = fmt.Sprintf("%s (%s)", e.Detail, e.Key)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, bytes.NewBufferString(body))
		if err != nil {
			return nil, err
		}
		// Header values must be ASCII; ntfy decodes RFC 2047 encoded words.
		// The fish emoji comes from the tropical_fish tag instead.
		req.Header.Set("Title", mime.QEncoding.Encode("utf-8", e.Title))
		req.Header.Set("Tags", tagFor(e.Severity))
		if e.Kind == KindDigest {
			req.Header.Set("Tags", "newspaper,tropical_fish")
		}
		if e.Severity == tank.SevBad {
			req.Header.Set("Priority", "high")
		}
		if link != "" {
			req.Header.Set("Click", link)
		}
		return req, nil
	default:
		body, err := json.Marshal(Payload{
			Source: "tidepool", Kind: e.Kind, Severity: e.Severity, Title: e.Title,
			Message: e.Detail, Fish: e.Key, Nickname: e.Nickname, Species: e.Species,
			Time: e.Time, URL: link,
		})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	}
}

func tagFor(sev string) string {
	switch sev {
	case tank.SevBad:
		return "rotating_light,tropical_fish"
	case tank.SevWarn:
		return "warning,tropical_fish"
	case tank.SevGood:
		return "sparkles,tropical_fish"
	}
	return "tropical_fish"
}

// Send delivers one entry synchronously.
func (n *Notifier) Send(ctx context.Context, e tank.Entry) error {
	req, err := n.Build(ctx, e)
	if err != nil {
		return err
	}
	return n.do(req)
}

func (n *Notifier) do(req *http.Request) error {
	resp, err := n.Client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %s", resp.Status)
	}
	return nil
}
