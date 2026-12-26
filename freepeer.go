package calendar

import (
	"context"
	"errors"

	contracts "github.com/Herrscherd/herrscher-contracts"

	"github.com/Herrscherd/herrscher-calendar/calendarapi"
)

type slotSearch struct {
	base      string
	reminders *reminderLedger
}

type accountSlots struct {
	account   *service
	reminders *reminderLedger
}

func (s slotSearch) peer(_ context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) (any, error) {
	account, err := newAccountService(s.base, config, secrets)
	if err != nil {
		return nil, err
	}
	return accountSlots{account: account, reminders: s.reminders}, nil
}

func (a accountSlots) FindFreeSlots(ctx context.Context, query calendarapi.FreeSlotQuery) (calendarapi.FreeSlots, error) {
	if err := query.Validate(); err != nil {
		return calendarapi.FreeSlots{}, err
	}
	found, err := a.search(ctx, query)
	if err != nil {
		return calendarapi.FreeSlots{}, peerFailure(err)
	}
	return found, nil
}

func (a accountSlots) search(ctx context.Context, query calendarapi.FreeSlotQuery) (calendarapi.FreeSlots, error) {
	win := window{from: query.From, to: query.To, zone: query.From.Location()}
	reading, err := a.account.readableEventsWithin(ctx, win)
	if err != nil {
		return calendarapi.FreeSlots{}, err
	}
	free, err := a.reminders.freeWithin(a.account.state, reading.events, periodIntervals(query.Busy), win, query.Minimum)
	if err != nil {
		return calendarapi.FreeSlots{}, err
	}
	free = free[:min(len(free), query.Limit)]
	slots := make([]calendarapi.Period, 0, len(free))
	for _, slot := range free {
		slots = append(slots, calendarapi.Period{Start: slot.start.In(win.zone), End: slot.end.In(win.zone)})
	}
	return calendarapi.FreeSlots{Slots: slots, Partial: reading.missing() != nil, SyncedAt: reading.syncedAt}, nil
}

func peerFailure(err error) error {
	for _, ended := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, ended) {
			return ended
		}
	}
	for _, refused := range []error{ErrAccessRefused, ErrAccessDenied, ErrNotFound, contracts.ErrConnectorSecretMissing} {
		if errors.Is(err, refused) {
			return calendarapi.ErrFreeSlotAccess
		}
	}
	return calendarapi.ErrFreeSlotUnavailable
}

func periodIntervals(periods []calendarapi.Period) []interval {
	busy := make([]interval, 0, len(periods))
	for _, period := range periods {
		busy = append(busy, interval{start: period.Start, end: period.End})
	}
	return busy
}
