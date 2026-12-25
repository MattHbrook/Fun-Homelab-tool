package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHostPolicy(t *testing.T) {
	p := NewHostPolicy("tidepool.example.com", "Reef.Example.org:8443", "")
	for host, want := range map[string]bool{
		"192.168.1.120:8765":        true,
		"[fd00::1]:8765":            true,
		"localhost:8765":            true,
		"nas:8765":                  true,
		"nas.local":                 true,
		"tidepool.home.arpa":        true,
		"nas.lan.":                  true,
		"tidepool.example.com":      true,
		"reef.example.org":          true,
		"evil.attacker.example":     false, // a rebinding page's own name
		"192.168.1.120.nip.io:8765": false,
		"":                          false,
	} {
		if got := p.Allowed(host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
	if !NewHostPolicy("*").Allowed("anything.example") {
		t.Error("* should allow any host")
	}
	var nilPolicy *HostPolicy
	if !nilPolicy.Allowed("x.example") {
		t.Error("nil policy allows everything")
	}
}

func TestRebindingHostRefusedWithoutAuth(t *testing.T) {
	s, _, _ := setup(t, "", "")
	s.Hosts = NewHostPolicy()
	h := s.Handler()
	req := httptest.NewRequest("GET", "/api/tank", nil)
	req.Host = "evil.attacker.example"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMisdirectedRequest || !strings.Contains(rec.Body.String(), "TIDEPOOL_ALLOWED_HOSTS") {
		t.Fatalf("foreign host: %d %s", rec.Code, rec.Body)
	}
	req.Host = "192.168.1.120:8765"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("LAN address: %d", rec.Code)
	}
	// The healthcheck always answers, and with a password the name is fine.
	req = httptest.NewRequest("GET", "/healthz", nil)
	req.Host = "evil.attacker.example"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("healthz: %d", rec.Code)
	}
	s2, _, _ := setup(t, "me", "pw")
	s2.Hosts = NewHostPolicy()
	req = httptest.NewRequest("GET", "/api/tank", nil)
	req.Host = "tidepool.my-domain.example"
	req.SetBasicAuth("me", "pw")
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("with auth any host: %d", rec.Code)
	}
}

func TestAuthFailuresAreSlowedAndCapped(t *testing.T) {
	old, oldMax := authFailDelay, maxFailing
	authFailDelay, maxFailing = 200*time.Millisecond, 2
	t.Cleanup(func() { authFailDelay, maxFailing = old, oldMax })
	s, _, _ := setup(t, "me", "secret")
	h := s.Handler()
	try := func(pass string) int {
		req := httptest.NewRequest("GET", "/api/tank", nil)
		req.SetBasicAuth("me", pass)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	start := time.Now()
	if c := try("wrong"); c != 401 || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("a wrong password should wait, then 401: %d after %v", c, time.Since(start))
	}
	// Many at once: no more than maxFailing wait, the rest get 429.
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := try("guess")
			mu.Lock()
			codes[c]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[429] == 0 || codes[401] > 2+1 {
		t.Fatalf("burst of guesses: %v", codes)
	}
	// While the slots are full, even the right password gets 429, so a
	// guesser can't tell a hit from a miss.
	for range maxFailing {
		s.auth.failing <- struct{}{}
	}
	if c := try("secret"); c != http.StatusTooManyRequests {
		t.Fatalf("right password while saturated: %d", c)
	}
	for range maxFailing {
		<-s.auth.failing
	}
	start = time.Now()
	if c := try("secret"); c != 200 || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("the right password is never slowed: %d after %v", c, time.Since(start))
	}
	// A wrong user name with the right password still fails.
	req := httptest.NewRequest("GET", "/api/tank", nil)
	req.SetBasicAuth("you", "secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("wrong user: %d", rec.Code)
	}
}

func TestHealthzQuietWithAuth(t *testing.T) {
	s, _, _ := setup(t, "me", "secret")
	r := do(t, s.Handler(), "GET", "/healthz", "", nil)
	if r.Code != 200 || strings.Contains(r.Body.String(), "fish") {
		t.Fatalf("healthz with auth should only say ok: %s", r.Body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	s, _, _ := setup(t, "", "")
	r := do(t, s.Handler(), "GET", "/", "", nil)
	c := r.Header().Get("Content-Security-Policy")
	for _, want := range []string{"frame-ancestors 'self'", "base-uri 'none'", "form-action 'self'", "script-src 'self'"} {
		if !strings.Contains(c, want) {
			t.Errorf("CSP missing %q: %s", want, c)
		}
	}
	if r.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Error("X-Frame-Options")
	}
}

func TestStreamCapPerClient(t *testing.T) {
	s, _, _ := setup(t, "", "")
	h := s.Handler()
	for range MaxStreamsPerClient {
		s.streamsByIP.acquire("192.0.2.1", MaxStreamsPerClient)
	}
	req := httptest.NewRequest("GET", "/api/stream", nil)
	req.RemoteAddr = "192.0.2.1:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("one client over its share: %d", rec.Code)
	}
	if len(s.streamSlots) != 0 {
		t.Fatalf("a refused stream must give back its global slot, %d held", len(s.streamSlots))
	}
	s.streamsByIP.release("192.0.2.1")
	if !s.streamsByIP.acquire("192.0.2.1", MaxStreamsPerClient) {
		t.Fatal("release should free a slot")
	}
}

func TestNicknameStripsControlAndBidi(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	r := do(t, s.Handler(), "PUT", "/api/fish/plex/nickname", "{\"nickname\":\"Plex\\u202egnp.exe\\r\\nX: y\"}", map[string]string{"Content-Type": "application/json"})
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	f, _ := ft.Fish("plex")
	if f.Nickname != "Plexgnp.exe X: y" {
		t.Fatalf("nickname = %q", f.Nickname)
	}
}

func TestLimitListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := LimitListener(ln, 1)
	defer l.Close()
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	c1, _ := net.Dial("tcp", ln.Addr().String())
	defer c1.Close()
	first := <-accepted
	c2, _ := net.Dial("tcp", ln.Addr().String())
	defer c2.Close()
	select {
	case <-accepted:
		t.Fatal("second connection accepted over the cap")
	case <-time.After(150 * time.Millisecond):
	}
	first.Close()
	first.Close() // closing twice gives back one slot, not two
	select {
	case c := <-accepted:
		c.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("slot not released on close")
	}
}

func TestLimitListenerCloseUnblocksAtCap(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := LimitListener(ln, 1)
	c1, _ := net.Dial("tcp", ln.Addr().String())
	defer c1.Close()
	held, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	c2, _ := net.Dial("tcp", ln.Addr().String())
	defer c2.Close()
	errc := make(chan error, 1)
	go func() { _, err := l.Accept(); errc <- err }() // stuck waiting for a slot
	time.Sleep(100 * time.Millisecond)
	l.Close()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("Accept after Close should fail")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close didn't unblock an Accept waiting at the cap")
	}
}
