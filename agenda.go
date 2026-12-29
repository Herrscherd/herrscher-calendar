package calendar

import (
	"context"
	"slices"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

func agendaOperations(reminders *reminderLedger) []connector.Operation[*service] {
	return []connector.Operation[*service]{
		connector.NewOperation(connector.OperationSpec{
			Name: operationCalendars, Help: "calendar.op.calendars", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{accountParam()},
		}, messaged(listCalendars)).WithText(calendarsText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationEvents, Help: "calendar.op.events", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
			},
			MaxDataBytes: maxEventsBytes,
			Occupations:  occupationsFromTo(),
		}, messaged(listEvents(reminders))).WithText(eventsText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationFree, Help: "calendar.op.free", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
				{Name: paramMinutes, Help: "calendar.param.minutes", Role: connector.ParamValue, Required: true},
			},
			Occupations: occupationsFromTo(),
		}, messaged(freeSlots(reminders))).WithText(freeText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationCreate, Help: "calendar.op.create", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: []connector.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
			},
			Occupations: occupationsFromTo(),
		}, messaged(writing(createEventCall))).WithText(createText),
	}
}

func occupationsFromTo() *connector.OccupationWindow {
	return &connector.OccupationWindow{From: paramFrom, To: paramTo}
}

func listCalendars(ctx context.Context, account *service, _ connector.OperationCall) (connector.OperationOutput, error) {
	entries, err := account.calendarList(ctx)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	listings := make([]calendarListing, 0, len(entries))
	for _, entry := range entries {
		listings = append(listings, calendarListing{ID: entry.ID, Name: cleanText(entry.Summary), Exposed: account.sees(entry)})
	}
	return connector.OperationOutput{Data: listings}, nil
}

func listEvents(reminders *reminderLedger) func(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	return func(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		remembered, err := reminders.eventsWithin(account.state, win)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		events := slices.Concat(reading.events, occupationEvents(call.Occupations), remembered)
		sortEvents(events)
		return connector.OperationOutput{Data: publicEvents(events), Meta: reading.meta(call)}, nil
	}
}

func occupationEvents(occupations []connector.Occupation) []calendarEvent {
	events := make([]calendarEvent, 0, len(occupations))
	for _, occupation := range occupations {
		events = append(events, calendarEvent{Title: occupation.Title, Start: occupation.Start, Origin: occupation.Origin})
	}
	return events
}

func freeSlots(reminders *reminderLedger) func(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	return func(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		minimum, err := readMinutes(call)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		if call.OccupationsCapped {
			return connector.OperationOutput{}, ErrOccupationsCapped
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		windows, err := reminders.freeWithin(account.state, reading.events, occupationIntervals(call.Occupations), win, minimum)
		if err != nil {
			return connector.OperationOutput{}, err
		}
		slots := make([]freeSlot, 0, len(windows))
		for _, window := range windows {
			slots = append(slots, freeSlot{
				Start:   window.start.In(win.zone),
				End:     window.end.In(win.zone),
				Minutes: int(window.duration() / time.Minute),
			})
		}
		return connector.OperationOutput{Data: slots, Meta: reading.meta(call)}, nil
	}
}

func createEventCall(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return connector.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	result, err := account.createEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: result}, nil
}

func sortEvents(events []calendarEvent) {
	slices.SortStableFunc(events, func(left, right calendarEvent) int {
		return left.Start.Compare(right.Start)
	})
}

func publicEvents(events []calendarEvent) []calendarEvent {
	if events == nil {
		return []calendarEvent{}
	}
	return events
}
