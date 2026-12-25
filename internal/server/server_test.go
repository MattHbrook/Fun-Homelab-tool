package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/MattHbrook/Tidepool/internal/ask"
	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/engine"
	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
	"github.com/MattHbrook/Tidepool/internal/times"
)

type fakeTank struct {
	mu   sync.Mutex
	snap engine.Snapshot
	subs []chan engine.Update
}

func (f *fakeTank) Snapshot() engine.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}
func (f *fakeTank) Fish(key string) (tank.Fish, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.snap.Fish {
		if x.Key == key {
			return x, true
		}
	}
	return tank.Fish{}, false
}
func (f *fakeTank) Subscribe() (<-chan engine.Update, func()) {
	ch := make(chan engine.Update, 4)
	f.mu.Lock()
	f.subs = append(f.subs, ch)
	f.mu.Unlock()
	return ch, func() {}
}
func (f *fakeTank) SetNickname(_ context.Context, key, nick string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.snap.Fish {
		if f.snap.Fish[i].Key == key {
			f.snap.Fish[i].Nickname = nick
		}
	}
	return nil
}

func setup(t *testing.T, user, pass string) (*Server, *fakeTank, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ft := &fakeTank{snap: engine.Snapshot{
		TankName: "Reef", Connected: true,
		Mood:   tank.Mood{Score: 62, Label: "Murky", Color: "#fbbf24", Reasons: []string{"1 sick creature"}},
		Counts: engine.Counts{Total: 3, Running: 2, Sick: 1, Ghosts: 1},
		Fish: []tank.Fish{
			{Key: "plex", Name: "plex", Nickname: "Sir Plex", Condition: tank.CondThriving},
			{Key: "db", Name: "db", Condition: tank.CondSick},
			{Key: "old", Name: "old", Condition: tank.CondGhost},
		},
	}}
	s := &Server{Tank: ft, Store: st, User: user, Pass: pass,
		Static: fstest.MapFS{"index.html": {Data: []byte("<h1>tank</h1>")}}}
	return s, ft, st
}

func do(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBasicEndpoints(t *testing.T) {
	s, _, st := setup(t, "", "")
	h := s.Handler()

	if r := do(t, h, "GET", "/healthz", "", nil); r.Code != 200 || !strings.Contains(r.Body.String(), `"ok":true`) {
		t.Fatalf("healthz: %d %s", r.Code, r.Body)
	}
	r := do(t, h, "GET", "/api/tank", "", nil)
	var snap engine.Snapshot
	if err := json.Unmarshal(r.Body.Bytes(), &snap); err != nil || snap.TankName != "Reef" || len(snap.Fish) != 3 {
		t.Fatalf("tank: %v %+v", err, snap)
	}
	if r.Header().Get("Content-Security-Policy") == "" {
		t.Error("security headers missing")
	}
	if r := do(t, h, "GET", "/", "", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "tank") {
		t.Fatalf("static: %d %s", r.Code, r.Body)
	}

	_ = st.AddEntries(context.Background(), []tank.Entry{{Time: time.Now(), Key: "db", Nickname: "db", Kind: "sick", Severity: "bad", Title: "db is sick"}})
	r = do(t, h, "GET", "/api/ha", "", nil)
	var ha HASummary
	if err := json.Unmarshal(r.Body.Bytes(), &ha); err != nil {
		t.Fatal(err)
	}
	if ha.State != "Murky" || ha.RGB != [3]int{251, 191, 36} || ha.Sick != 1 || ha.LastEvent != "db is sick" ||
		len(ha.SickNames) != 1 || ha.GhostList[0] != "old" {
		t.Errorf("ha summary: %+v", ha)
	}

	r = do(t, h, "GET", "/api/journal?key=db", "", nil)
	if !strings.Contains(r.Body.String(), "db is sick") {
		t.Errorf("journal: %s", r.Body)
	}
	if r := do(t, h, "GET", "/api/journal?before=x", "", nil); r.Code != 400 {
		t.Errorf("bad before should 400, got %d", r.Code)
	}

	r = do(t, h, "GET", "/api/fish/db", "", nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"samples":[]`) {
		t.Errorf("fish detail: %d %s", r.Code, r.Body)
	}
	if r := do(t, h, "GET", "/api/fish/nope", "", nil); r.Code != 404 {
		t.Errorf("unknown fish should 404, got %d", r.Code)
	}
}

func TestNickname(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	h := s.Handler()
	js := map[string]string{"Content-Type": "application/json"}
	if r := do(t, h, "PUT", "/api/fish/plex/nickname", `{"nickname":"x"}`, nil); r.Code != 415 {
		t.Errorf("non-JSON should be refused, got %d", r.Code)
	}
	if r := do(t, h, "PUT", "/api/fish/plex/nickname", `{`, js); r.Code != 400 {
		t.Errorf("bad JSON should 400, got %d", r.Code)
	}
	long := strings.Repeat("🐟", MaxNickname+1)
	if r := do(t, h, "PUT", "/api/fish/plex/nickname", `{"nickname":"`+long+`"}`, js); r.Code != 400 {
		t.Errorf("long nickname should 400, got %d", r.Code)
	}
	if r := do(t, h, "PUT", "/api/fish/ghost/nickname", `{"nickname":"x"}`, js); r.Code != 404 {
		t.Errorf("unknown fish should 404, got %d", r.Code)
	}
	r := do(t, h, "PUT", "/api/fish/plex/nickname", `{"nickname":"  Mr   Bubbles  "}`, js)
	if r.Code != 200 {
		t.Fatalf("rename: %d %s", r.Code, r.Body)
	}
	if f, _ := ft.Fish("plex"); f.Nickname != "Mr Bubbles" {
		t.Errorf("whitespace should be collapsed: %q", f.Nickname)
	}
}

func TestBasicAuth(t *testing.T) {
	s, _, _ := setup(t, "me", "secret")
	h := s.Handler()
	if r := do(t, h, "GET", "/api/tank", "", nil); r.Code != 401 || r.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("no creds should 401, got %d", r.Code)
	}
	req := httptest.NewRequest("GET", "/api/tank", nil)
	req.SetBasicAuth("me", "wrong")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("wrong password should 401, got %d", rec.Code)
	}
	req.SetBasicAuth("me", "secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("right password should 200, got %d", rec.Code)
	}
	if r := do(t, h, "GET", "/healthz", "", nil); r.Code != 200 {
		t.Errorf("healthz must stay open for Docker's healthcheck, got %d", r.Code)
	}
}

func TestStream(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var events []string
	sent := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			events = append(events, strings.TrimPrefix(line, "event: "))
			if !sent {
				sent = true
				ft.mu.Lock()
				ch := ft.subs[0]
				ft.mu.Unlock()
				snap := ft.Snapshot()
				ch <- engine.Update{Snapshot: &snap, Entries: []tank.Entry{{Title: "hi"}}}
			}
		}
		if len(events) == 3 {
			break
		}
	}
	if strings.Join(events, ",") != "tank,journal,tank" { // pings only every 20s
		t.Errorf("events: %v", events)
	}
}

func TestHelpers(t *testing.T) {
	if HexToRGB("#5eead4") != [3]int{94, 234, 212} || HexToRGB("nope") != [3]int{} || HexToRGB("#zzzzzz") != [3]int{} {
		t.Error("HexToRGB")
	}
	var pts []store.Sample
	for i := 0; i < 1000; i++ {
		pts = append(pts, store.Sample{CPU: float64(i % 2), Mem: 100})
	}
	ds := Downsample(pts, 100)
	if len(ds) != 100 || ds[0].CPU != 0.5 || ds[0].Mem != 100 {
		t.Errorf("downsample: %d %+v", len(ds), ds[0])
	}
	if len(Downsample(pts[:5], 100)) != 5 {
		t.Error("short series untouched")
	}
}

func TestStaticETag(t *testing.T) {
	s, _, _ := setup(t, "", "")
	h := s.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	tag := rec.Header().Get("ETag")
	if rec.Code != 200 || tag == "" || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("first load: %d etag=%q cc=%q", rec.Code, tag, rec.Header().Get("Cache-Control"))
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("If-None-Match", tag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("revalidation: %d", rec.Code)
	}
}

func TestStreamCap(t *testing.T) {
	s, _, _ := setup(t, "", "")
	h := s.Handler()
	for range MaxStreams {
		s.streamSlots <- struct{}{}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/stream", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("over the cap: %d", rec.Code)
	}
}

func TestSnapshotJSONShared(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	snap := ft.Snapshot()
	a, _ := s.snapshotJSON(&snap)
	b, _ := s.snapshotJSON(&snap)
	if &a[0] != &b[0] {
		t.Error("the same update should be marshalled once")
	}
	other := snap
	other.TankName = "Other"
	c, _ := s.snapshotJSON(&other)
	if !strings.Contains(string(c), "Other") {
		t.Error("a new snapshot must be marshalled again")
	}
}

type clinicTank struct {
	*fakeTank
	diags []keeper.Diagnosis
}

func (c *clinicTank) Clinic() []keeper.Diagnosis { return c.diags }
func (c *clinicTank) Diagnoses(key string) []keeper.Diagnosis {
	out := []keeper.Diagnosis{}
	for _, d := range c.diags {
		if d.Key == key {
			out = append(out, d)
		}
	}
	return out
}
func (c *clinicTank) DoctorCheckedAt() time.Time { return time.Unix(1700000000, 0) }

func TestClinic(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	// A tank without a doctor still answers.
	rec := do(t, s.Handler(), "GET", "/api/clinic", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("no doctor: %d %s", rec.Code, rec.Body)
	}
	s.Tank = &clinicTank{fakeTank: ft, diags: []keeper.Diagnosis{
		{Key: "db", Nickname: "db", Code: "oom", Severity: "bad", Title: "Ran out of memory"},
	}}
	rec = do(t, s.Handler(), "GET", "/api/clinic", "", nil)
	var got struct {
		Enabled   bool
		CheckedAt *time.Time
		Diagnoses []keeper.Diagnosis
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.Enabled || got.CheckedAt == nil || len(got.Diagnoses) != 1 {
		t.Fatalf("clinic: %v %s", err, rec.Body)
	}
	rec = do(t, s.Handler(), "GET", "/api/fish/db", "", nil)
	if !strings.Contains(rec.Body.String(), `"diagnoses":[{"key":"db"`) {
		t.Errorf("fish without its note: %s", rec.Body)
	}
	rec = do(t, s.Handler(), "GET", "/api/fish/plex", "", nil)
	if !strings.Contains(rec.Body.String(), `"diagnoses":[]`) {
		t.Errorf("healthy fish: %s", rec.Body)
	}
	s.NoDoctor = true
	rec = do(t, s.Handler(), "GET", "/api/clinic", "", nil)
	if !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Errorf("doctor off: %s", rec.Body)
	}
}

type bioTank struct{ *fakeTank }

func (bioTank) Bio(_ context.Context, key string) (bio.Bio, bool, error) {
	if key != "plex" {
		return bio.Bio{}, false, nil
	}
	return bio.Bio{Traits: []bio.Trait{{Name: "Glutton", Why: "eats"}}, Birthday: "1 year"}, true, nil
}

func TestFishBio(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	s.Tank = bioTank{ft}
	rec := do(t, s.Handler(), "GET", "/api/fish/plex", "", nil)
	if !strings.Contains(rec.Body.String(), `"bio":{"traits":[{"name":"Glutton"`) || !strings.Contains(rec.Body.String(), `"birthday":"1 year"`) {
		t.Errorf("bio: %s", rec.Body)
	}
}

type brokenBio struct{ *fakeTank }

func (brokenBio) Bio(context.Context, string) (bio.Bio, bool, error) {
	return bio.Bio{}, true, errors.New("disk on fire")
}

func TestFishWithoutBio(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	s.Tank = brokenBio{ft}
	rec := do(t, s.Handler(), "GET", "/api/fish/plex", "", nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"bio"`) || !strings.Contains(rec.Body.String(), `"fish"`) {
		t.Errorf("card broke with its bio: %d %s", rec.Code, rec.Body)
	}
}

type timesTank struct{ *fakeTank }

func (timesTank) Edition(_ context.Context, date string) (times.Edition, error) {
	if date == "" {
		date = "2026-12-24"
	}
	return times.Edition{Date: date, Headline: "All quiet on the reef"}, nil
}

func TestTimes(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	s.Static = fstest.MapFS{"index.html": {Data: []byte("tank")}, "times.html": {Data: []byte("<h1>paper</h1>")}}
	h := s.Handler()
	if rec := do(t, h, "GET", "/api/times", "", nil); rec.Code != 404 {
		t.Errorf("no times tank: %d", rec.Code)
	}
	s.Tank = timesTank{ft}
	h = s.Handler()
	rec := do(t, h, "GET", "/api/times?date=2026-12-20", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"date":"2026-12-20"`) {
		t.Errorf("edition: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "GET", "/api/times?date=yesterday", "", nil); rec.Code != 400 {
		t.Errorf("bad date: %d", rec.Code)
	}
	rec = do(t, h, "GET", "/times", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "paper") {
		t.Errorf("page: %d %s", rec.Code, rec.Body)
	}
}

type askTank struct{ *fakeTank }

func (askTank) Ask(_ context.Context, q string) (ask.Answer, error) {
	return ask.Answer{Question: q, Intent: ask.IntentHelp, Text: "Ask me"}, nil
}

func TestAsk(t *testing.T) {
	s, ft, _ := setup(t, "", "")
	if rec := do(t, s.Handler(), "GET", "/api/ask?q=hi", "", nil); rec.Code != 404 {
		t.Errorf("no ask tank: %d", rec.Code)
	}
	s.Tank = askTank{ft}
	h := s.Handler()
	rec := do(t, h, "GET", "/api/ask?q=is+plex+ok", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"question":"is plex ok"`) {
		t.Errorf("ask: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "GET", "/api/ask?q="+strings.Repeat("a", 201), "", nil); rec.Code != 400 {
		t.Errorf("long question: %d", rec.Code)
	}
	// The limit counts characters, like the input's maxlength, not bytes.
	if rec := do(t, h, "GET", "/api/ask?q="+url.QueryEscape(strings.Repeat("é", 150)), "", nil); rec.Code != 200 {
		t.Errorf("150 accented characters: %d", rec.Code)
	}
}
