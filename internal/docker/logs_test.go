package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func frame(stream byte, s string) []byte {
	b := make([]byte, 8+len(s))
	b[0] = stream
	binary.BigEndian.PutUint32(b[4:], uint32(len(s)))
	copy(b[8:], s)
	return b
}

func collect(t *testing.T, r *bytes.Reader) []LogLine {
	t.Helper()
	var out []LogLine
	if err := ParseLogStream(r, func(l LogLine) bool { out = append(out, l); return true }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseMultiplexed(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(frame(1, "2026-12-24T10:00:00.123456789Z hello\n2026-12-24T10:00:01Z wor"))
	buf.Write(frame(2, "2026-12-24T10:00:02Z \x1b[31moops\x1b[0m\r\n"))
	buf.Write(frame(1, "ld\n"))
	buf.Write(frame(1, "2026-12-24T10:00:03Z no newline at end"))
	got := collect(t, bytes.NewReader(buf.Bytes()))
	want := []struct{ s, text string }{
		{"stdout", "hello"}, {"stderr", "oops"}, {"stdout", "world"}, {"stdout", "no newline at end"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Stream != w.s || got[i].Text != w.text {
			t.Errorf("line %d = %s %q, want %s %q", i, got[i].Stream, got[i].Text, w.s, w.text)
		}
	}
	if !got[0].Time.Equal(time.Date(2026, 12, 24, 10, 0, 0, 123456789, time.UTC)) {
		t.Errorf("time = %v", got[0].Time)
	}
}

func TestParseRawTTY(t *testing.T) {
	got := collect(t, bytes.NewReader([]byte("2026-12-24T10:00:00Z one\ntwo without time\n")))
	if len(got) != 2 || got[0].Text != "one" || got[0].Time.IsZero() || got[1].Text != "two without time" || !got[1].Time.IsZero() {
		t.Fatalf("got %+v", got)
	}
	if got[0].Stream != "stdout" {
		t.Errorf("stream = %q", got[0].Stream)
	}
}

func TestParseEmptyAndStop(t *testing.T) {
	if got := collect(t, bytes.NewReader(nil)); len(got) != 0 {
		t.Fatalf("empty stream gave %+v", got)
	}
	n := 0
	err := ParseLogStream(strings.NewReader("a\nb\nc\n"), func(LogLine) bool { n++; return n < 2 })
	if err != nil || n != 2 {
		t.Fatalf("stop: n=%d err=%v", n, err)
	}
}

func TestCleanLogText(t *testing.T) {
	long := strings.Repeat("é", MaxLogLine+50)
	cases := map[string]string{
		"\x1b[1;32mgreen\x1b[0m":      "green",
		"tab\there":                   "tab here",
		"bell\x07 and \x00null":       "bell and null",
		"bad \xff utf8":               "bad � utf8",
		"\x1b]0;title\x07after title": "after title",
	}
	for in, want := range cases {
		if got := CleanLogText(in); got != want {
			t.Errorf("CleanLogText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := CleanLogText(long); len([]rune(got)) != MaxLogLine+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("long line not capped: %d runes", len([]rune(got)))
	}
}

func TestClientLogs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/containers/abc/logs" || q.Get("tail") != "50" || q.Get("timestamps") != "1" ||
			q.Get("stdout") != "1" || q.Get("stderr") != "1" || q.Get("follow") != "" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Write(frame(1, "2026-12-24T10:00:00Z first\n"))
		w.Write(frame(2, "2026-12-24T10:00:01Z second\n"))
	}))
	defer srv.Close()
	c, err := New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	lines, errs := c.Logs(context.Background(), "abc", 50, false)
	var got []LogLine
	for l := range lines {
		got = append(got, l)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "first" || got[1].Stream != "stderr" {
		t.Fatalf("got %+v", got)
	}
}

func TestClientLogsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"No such container"}`, http.StatusNotFound)
	}))
	defer srv.Close()
	c, _ := New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	lines, errs := c.Logs(context.Background(), "nope", 10, true)
	for range lines {
	}
	if err := <-errs; err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseLogStreamHugeFrameHeader(t *testing.T) {
	// A header claiming a 4 GiB frame followed by a little data must not
	// allocate the claimed size; it just reads what is there.
	var buf bytes.Buffer
	buf.Write([]byte{1, 0, 0, 0, 0xff, 0xff, 0xff, 0xf0})
	buf.WriteString("hello\n")
	var got []string
	if err := ParseLogStream(&buf, func(l LogLine) bool { got = append(got, l.Text); return true }); err != nil {
		t.Fatal(err)
	}
	if len(got) > 1 {
		t.Fatalf("got %q", got)
	}
}

func TestParseLogStreamOversizedFrameSkipped(t *testing.T) {
	// A frame bigger than maxLogFrame is cut, the rest skipped, and the
	// next frame is still read correctly.
	var buf bytes.Buffer
	n := maxLogFrame + 1000
	buf.Write([]byte{1, 0, 0, 0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	buf.Write(bytes.Repeat([]byte("a"), n-1))
	buf.WriteByte('\n')
	buf.Write([]byte{2, 0, 0, 0, 0, 0, 0, 3})
	buf.WriteString("ok\n")
	var got []LogLine
	if err := ParseLogStream(&buf, func(l LogLine) bool { got = append(got, l); return true }); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	if last.Text != "ok" || last.Stream != "stderr" {
		t.Fatalf("frame after the oversized one: %+v (%d lines)", last, len(got))
	}
}
