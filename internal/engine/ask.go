package engine

import (
	"context"
	"time"

	"github.com/MattHbrook/Tidepool/internal/ask"
	"github.com/MattHbrook/Tidepool/internal/store"
)

// Ask answers a plain-English question about the tank from the snapshot,
// the last month of journal and rollups, and the clinic.
func (e *Engine) Ask(ctx context.Context, q string) (ask.Answer, error) {
	now := e.now().In(time.Local)
	from := now.AddDate(0, 0, -31)
	journal, err := e.st.JournalBetween(ctx, from, now.Add(time.Minute), 20000)
	if err != nil {
		return ask.Answer{}, err
	}
	days, err := e.st.Days(ctx, "", from.Format(store.DayFormat))
	if err != nil {
		return ask.Answer{}, err
	}
	snap := e.Snapshot()
	return ask.Ask(q, ask.World{Now: now, Loc: time.Local, Fish: snap.Fish, Journal: journal, Days: days, Clinic: e.Clinic(), Since: from}), nil
}
