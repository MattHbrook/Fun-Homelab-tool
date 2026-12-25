package times

import (
	"context"
	"log/slog"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
)

// DigestDay is the edition a digest sent at t carries: a morning paper
// (before noon) is yesterday's full edition, a later one is today's so far.
func DigestDay(t time.Time) string {
	if t.Hour() < 12 {
		t = t.AddDate(0, 0, -1)
	}
	return t.Format(store.DayFormat)
}

// Paperboy delivers the paper every day at HH:MM local time.
type Paperboy struct {
	HH, MM     int
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) bool // false once ctx is done
	Write      func(ctx context.Context, date string) (Edition, error)
	Send       func(ctx context.Context, ed Edition) error
	Log        *slog.Logger
	Retries    int           // extra attempts after a failure
	RetryEvery time.Duration // between attempts
}

// Sleep waits for d, or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Run delivers until ctx is done.
func (p *Paperboy) Run(ctx context.Context) {
	for {
		if !p.waitUntil(ctx, NextAt(p.Now(), p.HH, p.MM)) {
			return
		}
		p.deliver(ctx)
	}
}

// waitUntil sleeps in steps of at most a minute and re-reads the clock, so
// a wall-clock jump (NTP, a suspended VM) doesn't make delivery late.
func (p *Paperboy) waitUntil(ctx context.Context, t time.Time) bool {
	for {
		d := t.Sub(p.Now())
		if d <= 0 {
			return true
		}
		if !p.Sleep(ctx, min(d, time.Minute)) {
			return false
		}
	}
}

func (p *Paperboy) deliver(ctx context.Context) {
	date := DigestDay(p.Now())
	for attempt := 0; attempt <= p.Retries; attempt++ {
		if attempt > 0 && !p.Sleep(ctx, p.RetryEvery) {
			return
		}
		ed, err := p.Write(ctx, date)
		if err == nil {
			err = p.Send(ctx, ed)
		}
		if err == nil {
			if p.Log != nil {
				p.Log.Info("digest sent", "date", date, "headline", ed.Headline)
			}
			return
		}
		if p.Log != nil {
			p.Log.Warn("digest", "date", date, "attempt", attempt+1, "err", err)
		}
	}
	if p.Log != nil {
		p.Log.Error("digest not delivered; giving up until tomorrow", "date", date, "attempts", p.Retries+1)
	}
}
