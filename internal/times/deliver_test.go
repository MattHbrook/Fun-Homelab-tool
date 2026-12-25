package times

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDigestDay(t *testing.T) {
	if got := DigestDay(at(8, 0)); got != "2026-12-23" {
		t.Errorf("morning: %s", got)
	}
	if got := DigestDay(at(18, 0)); got != "2026-12-24" {
		t.Errorf("evening: %s", got)
	}
}

func TestPaperboy(t *testing.T) {
	clock := at(7, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wrote []string
	var sentAt []time.Time
	fails := 1
	p := &Paperboy{
		HH: 8, MM: 0, Retries: 2, RetryEvery: 5 * time.Minute,
		Now: func() time.Time { return clock },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			if d > time.Minute && d != 5*time.Minute { // waits re-read the clock; retries pause 5m
				t.Errorf("slept %v in one go", d)
			}
			clock = clock.Add(d)
			return ctx.Err() == nil
		},
		Write: func(_ context.Context, date string) (Edition, error) {
			wrote = append(wrote, date)
			if fails > 0 {
				fails--
				return Edition{}, errors.New("database is locked")
			}
			return Edition{Date: date, Headline: "All quiet"}, nil
		},
		Send: func(context.Context, Edition) error {
			sentAt = append(sentAt, clock)
			if len(sentAt) == 2 {
				cancel()
			}
			return nil
		},
	}
	p.Run(ctx)
	if len(sentAt) != 2 || !sentAt[0].Equal(at(8, 5)) || !sentAt[1].Equal(at(32, 0)) {
		t.Errorf("sent at %v", sentAt)
	}
	if len(wrote) != 3 || wrote[0] != "2026-12-23" || wrote[1] != "2026-12-23" || wrote[2] != "2026-12-24" {
		t.Errorf("wrote %v", wrote)
	}
}
