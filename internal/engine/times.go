package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/times"
)

// Edition writes the Tidepool Times for a local date (YYYY-MM-DD; empty
// means today).
func (e *Engine) Edition(ctx context.Context, date string) (times.Edition, error) {
	now := e.now().In(time.Local)
	day := now
	if date != "" {
		d, err := time.ParseInLocation(store.DayFormat, date, time.Local)
		if err != nil {
			return times.Edition{}, fmt.Errorf("date: want YYYY-MM-DD")
		}
		day = d
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	// Far more than any real day; the edition trims to the newsworthy.
	journal, err := e.st.JournalBetween(ctx, start, end, 20000)
	if err != nil {
		return times.Edition{}, err
	}
	days, err := e.st.Days(ctx, "", start.Format(store.DayFormat))
	if err != nil {
		return times.Edition{}, err
	}
	moods, err := e.st.Moods(ctx, start, end)
	if err != nil {
		return times.Edition{}, err
	}
	first, err := e.st.FirstEntry(ctx)
	if err != nil {
		return times.Edition{}, err
	}
	var clinic []keeper.Diagnosis
	if !now.Before(start) && now.Before(end) {
		clinic = e.Clinic()
	}
	snap := e.Snapshot()
	traits := func(key string) []bio.Trait {
		b, ok, err := e.Bio(ctx, key)
		if err != nil || !ok {
			return nil
		}
		return b.Traits
	}
	return times.Write(times.Input{
		Day: start, Now: now, TankName: snap.TankName, First: first,
		Journal: journal, Days: days, Fish: snap.Fish, Clinic: clinic, Moods: moods, Bio: traits,
	}), nil
}
