package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LogLine is one line of container output.
type LogLine struct {
	Time   time.Time `json:"t,omitzero"`
	Stream string    `json:"s"` // stdout | stderr
	Text   string    `json:"text"`
}

// LogSource is implemented by sources that can tail container logs.
type LogSource interface {
	// Logs sends the last `tail` lines, then (if follow) new lines as they
	// arrive, until ctx ends. The error channel receives one value at the end.
	Logs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error)
}

// maxLogFrame caps how much of one multiplexed frame is kept in memory.
const maxLogFrame = 256 * 1024

// MaxLogLine caps the length of a single line, in runes.
const MaxLogLine = 400

// Logs reads /containers/{id}/logs. It is a GET under /containers, which the
// socket proxy already allows with CONTAINERS=1.
func (c *Client) Logs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error) {
	lines := make(chan LogLine, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(lines)
		q := url.Values{
			"stdout":     {"1"},
			"stderr":     {"1"},
			"timestamps": {"1"},
			"tail":       {strconv.Itoa(tail)},
		}
		if follow {
			q.Set("follow", "1")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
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
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			errs <- fmt.Errorf("docker logs: %s: %s", resp.Status, strings.TrimSpace(string(b)))
			return
		}
		err = ParseLogStream(resp.Body, func(l LogLine) bool {
			select {
			case lines <- l:
				return true
			case <-ctx.Done():
				return false
			}
		})
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		errs <- err
	}()
	return lines, errs
}

// ParseLogStream reads Docker's log format and calls emit for each line until
// the stream ends (nil error) or emit returns false. It handles both the
// multiplexed format (containers without a TTY: 8-byte frame headers naming
// stdout or stderr) and the raw format (containers with a TTY).
func ParseLogStream(r io.Reader, emit func(LogLine) bool) error {
	br := bufio.NewReaderSize(r, 32*1024)
	head, err := br.Peek(8)
	if err != nil && len(head) == 0 {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if len(head) == 8 && head[0] <= 2 && head[1] == 0 && head[2] == 0 && head[3] == 0 {
		return parseMux(br, emit)
	}
	return parseRaw(br, "stdout", emit)
}

func parseMux(br *bufio.Reader, emit func(LogLine) bool) error {
	var hdr [8]byte
	partial := map[string]*strings.Builder{"stdout": {}, "stderr": {}}
	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			for _, s := range []string{"stdout", "stderr"} {
				if b := partial[s]; b.Len() > 0 {
					emit(makeLine(s, b.String()))
				}
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		stream := "stdout"
		if hdr[0] == 2 {
			stream = "stderr"
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		// Never trust the header with an allocation: keep at most
		// maxLogFrame bytes of a frame and skip the rest.
		keep := min(n, maxLogFrame)
		payload := make([]byte, keep)
		_, err := io.ReadFull(br, payload)
		if err == nil && n > keep {
			_, err = io.CopyN(io.Discard, br, n-keep)
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		b := partial[stream]
		b.Write(payload)
		s := b.String()
		b.Reset()
		for {
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				break
			}
			if !emit(makeLine(stream, s[:i])) {
				return nil
			}
			s = s[i+1:]
		}
		if len(s) > 64*1024 { // a runaway line with no newline: flush it
			if !emit(makeLine(stream, s)) {
				return nil
			}
			s = ""
		}
		b.WriteString(s)
	}
}

func parseRaw(br *bufio.Reader, stream string, emit func(LogLine) bool) error {
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if !emit(makeLine(stream, sc.Text())) {
			return nil
		}
	}
	return sc.Err()
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

func makeLine(stream, s string) LogLine {
	s = strings.TrimRight(s, "\r")
	l := LogLine{Stream: stream}
	// With timestamps=1 every line starts with an RFC 3339 time and a space.
	if i := strings.IndexByte(s, ' '); i > 0 && i <= 40 {
		if t, err := time.Parse(time.RFC3339Nano, s[:i]); err == nil {
			l.Time = t
			s = s[i+1:]
		}
	}
	l.Text = CleanLogText(s)
	return l
}

// CleanLogText strips terminal escape codes and control characters, fixes
// invalid UTF-8 and caps the length.
func CleanLogText(s string) string {
	s = ansi.ReplaceAllString(s, "")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > MaxLogLine {
		r := []rune(s)
		s = string(r[:MaxLogLine]) + "…"
	}
	return s
}
