package ha

import (
	"context"
	"hash/fnv"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// Track is what's playing, as the tank shows it.
type Track struct {
	Entity string `json:"entity"`
	Player string `json:"player"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// BPM is a stand-in tempo. Home Assistant doesn't report one, so it is a
	// stable guess from the title: the same song always sways the same way.
	BPM int `json:"bpm"`
}

// Same reports whether two tracks would look the same in the tank.
func (t *Track) Same(o *Track) bool {
	if t == nil || o == nil {
		return t == o
	}
	return *t == *o
}

// Not music: TVs showing films shouldn't make the reef dance.
var videoTypes = map[string]bool{
	"video": true, "movie": true, "tvshow": true, "episode": true, "channel": true,
	"game": true, "app": true, "image": true, "url": true,
}

// IsMediaPlayer filters to media_player entities.
func IsMediaPlayer(s State) bool { return s.Domain() == "media_player" }

// PickPlaying returns the most recently started player that is playing
// something that isn't video, or nil.
func PickPlaying(states []State) *Track {
	var playing []State
	for _, s := range states {
		if !IsMediaPlayer(s) || s.State != "playing" {
			continue
		}
		if videoTypes[strings.ToLower(s.Attr("media_content_type"))] {
			continue
		}
		if s.Attr("media_title") == "" && s.Attr("media_artist") == "" {
			continue
		}
		playing = append(playing, s)
	}
	if len(playing) == 0 {
		return nil
	}
	sort.SliceStable(playing, func(i, j int) bool { return playing[i].LastChanged.After(playing[j].LastChanged) })
	s := playing[0]
	title := s.Attr("media_title")
	if title == "" {
		title = s.Attr("media_artist")
	}
	return &Track{
		Entity: s.EntityID, Player: s.Name(),
		Title: clip(title), Artist: clip(s.Attr("media_artist")), Album: clip(s.Attr("media_album_name")),
		BPM: GuessBPM(title, s.Attr("media_artist")),
	}
}

// GuessBPM maps a song to a steady tempo between 76 and 132.
func GuessBPM(title, artist string) int {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(title + "\x00" + artist)))
	return 76 + int(h.Sum32()%57)
}

func clip(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 120 {
		return string(r[:120]) + "…"
	}
	return string(r)
}

// WatchMusic polls Home Assistant and calls set whenever what's playing
// changes (nil when nothing is). It logs errors once until things recover.
func WatchMusic(ctx context.Context, c *Client, players []string, every time.Duration, log *slog.Logger, set func(*Track)) {
	var last *Track
	failing := false
	tick := func() {
		pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		states, err := c.Fetch(pctx, players, IsMediaPlayer)
		cancel()
		if err != nil {
			if !failing && ctx.Err() == nil {
				log.Warn("home assistant: can't read media players", "err", err)
			}
			failing = true
			if last != nil {
				last = nil
				set(nil)
			}
			return
		}
		if failing {
			log.Info("home assistant: reading media players again")
			failing = false
		}
		t := PickPlaying(states)
		if !t.Same(last) {
			last = t
			set(t)
		}
	}
	tick()
	tk := time.NewTicker(every)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			tick()
		}
	}
}
