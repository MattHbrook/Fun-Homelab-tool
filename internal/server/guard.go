package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ---------- DNS rebinding ----------

// HostPolicy decides which Host headers the UI answers. Without basic auth,
// a web page anywhere on the internet can point a hostname it controls at
// your LAN address (DNS rebinding) and then read the tank as if it were the
// same origin. Browsers always send the name they used in Host, so refusing
// names that can't be yours stops that.
//
// Allowed by default: IP addresses, localhost, single-label names ("nas"),
// and the usual home-network suffixes (.local, .lan, .home, .internal,
// .home.arpa, .localdomain, .localhost). Anything else must be listed.
type HostPolicy struct {
	Any   bool                // TIDEPOOL_ALLOWED_HOSTS=*: no check
	Extra map[string]struct{} // lowercase host names, without port
}

// NewHostPolicy builds a policy from TIDEPOOL_ALLOWED_HOSTS entries and the
// host part of TIDEPOOL_BASE_URL.
func NewHostPolicy(names ...string) *HostPolicy {
	p := &HostPolicy{Extra: map[string]struct{}{}}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if n == "*" {
			p.Any = true
			continue
		}
		if h, _, err := net.SplitHostPort(n); err == nil {
			n = h
		}
		p.Extra[strings.Trim(n, "[]")] = struct{}{}
	}
	return p
}

var localSuffixes = []string{".local", ".lan", ".home", ".internal", ".home.arpa", ".localdomain", ".localhost"}

// Allowed reports whether a request's Host header is acceptable.
func (p *HostPolicy) Allowed(hostport string) bool {
	if p == nil || p.Any {
		return true
	}
	h := strings.ToLower(hostport)
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.Trim(h, "[]"), ".")
	if h == "" {
		return false
	}
	if _, ok := p.Extra[h]; ok {
		return true
	}
	if net.ParseIP(h) != nil || h == "localhost" || !strings.Contains(h, ".") {
		return true
	}
	for _, s := range localSuffixes {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// ---------- basic auth ----------

// authFailDelay is how long a wrong password waits before its 401, and
// maxFailing how many wrong guesses may wait at once. Together they cap
// password guessing at a few per second for the whole server, while the
// right password is never slowed down.
var (
	authFailDelay = 750 * time.Millisecond
	maxFailing    = 4
)

type authGate struct {
	user, pass [32]byte
	failing    chan struct{}

	mu       sync.Mutex
	lastWarn time.Time
	failures int
}

func newAuthGate(user, pass string) *authGate {
	return &authGate{user: sha256.Sum256([]byte(user)), pass: sha256.Sum256([]byte(pass)), failing: make(chan struct{}, maxFailing)}
}

// busy reports whether the wrong-password slots are all taken. While they
// are, no password is checked at all, the right one included: otherwise a
// guesser could tell a hit (200) from a miss (429) at full speed.
func (g *authGate) busy() bool { return len(g.failing) >= cap(g.failing) }

// tooMany answers a request that arrived while busy.
func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	http.Error(w, "too many wrong passwords; slow down", http.StatusTooManyRequests)
}

// ok compares in constant time. Hashing first means neither the length of
// the password nor whether the user name was right leaks through timing.
func (g *authGate) ok(r *http.Request) bool {
	u, p, _ := r.BasicAuth()
	uh, ph := sha256.Sum256([]byte(u)), sha256.Sum256([]byte(p))
	return subtle.ConstantTimeCompare(uh[:], g.user[:])&subtle.ConstantTimeCompare(ph[:], g.pass[:]) == 1
}

// reject answers a failed attempt: slowly, or with 429 when too many
// failures are already waiting. It reports whether it should be logged
// (at most once a minute, with a count).
func (g *authGate) reject(w http.ResponseWriter, r *http.Request) (logIt bool, n int) {
	_, _, sent := r.BasicAuth()
	if sent {
		g.mu.Lock()
		g.failures++
		if time.Since(g.lastWarn) >= time.Minute {
			logIt, n = true, g.failures
			g.lastWarn, g.failures = time.Now(), 0
		}
		g.mu.Unlock()
		select {
		case g.failing <- struct{}{}:
			t := time.NewTimer(authFailDelay)
			select {
			case <-t.C:
			case <-r.Context().Done():
				t.Stop()
			}
			<-g.failing
		default:
			tooMany(w)
			return logIt, n
		}
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="Tidepool", charset="UTF-8"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
	return logIt, n
}

// ---------- per-client stream caps ----------

// MaxStreamsPerClient caps the live tank streams one address can hold, so a
// single misbehaving client can't use up every slot.
const MaxStreamsPerClient = 16

type perClient struct {
	mu sync.Mutex
	n  map[string]int
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (p *perClient) acquire(ip string, max int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n == nil {
		p.n = map[string]int{}
	}
	if p.n[ip] >= max {
		return false
	}
	p.n[ip]++
	return true
}

func (p *perClient) release(ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n[ip]--; p.n[ip] <= 0 {
		delete(p.n, ip)
	}
}

// ---------- connection cap ----------

// LimitListener serves at most n connections at once; a connection over the
// cap is accepted but waits for a free slot before Go reads from it. Each
// idle connection costs Go about 10 KB, so without a cap a flood of idle
// keep-alives can push the container into its memory limit.
func LimitListener(l net.Listener, n int) net.Listener {
	return &limitListener{Listener: l, sem: make(chan struct{}, n), done: make(chan struct{})}
}

type limitListener struct {
	net.Listener
	sem       chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func (l *limitListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	select {
	case l.sem <- struct{}{}:
	case <-l.done: // shutting down: don't wait for a slot
		c.Close()
		return nil, net.ErrClosed
	}
	return &limitConn{Conn: c, release: func() { <-l.sem }}, nil
}

func (l *limitListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
