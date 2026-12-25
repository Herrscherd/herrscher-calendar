package calendar

import (
	"context"
	"slices"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func agendaOperations(reminders *reminderLedger) []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationCalendars, Help: "calendar.op.calendars", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{accountParam()},
		}, messaged(listCalendars)).WithText(calendarsText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationEvents, Help: "calendar.op.events", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
			},
			MaxDataBytes: maxEventsBytes,
			Occupations:  &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(listEvents(reminders))).WithText(eventsText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationFree, Help: "calendar.op.free", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
				{Name: paramMinutes, Help: "calendar.param.minutes", Role: contracts.ParamValue, Required: true},
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(freeSlots(reminders))).WithText(freeText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationCreate, Help: "calendar.op.create", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: []contracts.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(writing(createEventCall))).WithText(createText),
	}
}

func linkOperations(prep *prepper) []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationLink, Help: "calendar.op.link", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), meetingParam(), sessionParam()},
		}, messaged(prep.link)),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationUnlink, Help: "calendar.op.unlink", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), meetingParam(), sessionParam()},
		}, messaged(prep.unlink)),
	}
}

func meetingParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramMeeting, Help: "calendar.param.meeting", Role: contracts.ParamValue, Required: true}
}

func sessionParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramSession, Help: "calendar.param.session", Role: contracts.ParamValue, Required: true}
}

func listCalendars(ctx context.Context, account *service, _ contracts.OperationCall) (contracts.OperationOutput, error) {
	entries, err := account.calendarList(ctx)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	listings := make([]calendarListing, 0, len(entries))
	for _, entry := range entries {
		listings = append(listings, calendarListing{ID: entry.ID, Name: cleanText(entry.Summary), Exposed: account.sees(entry)})
	}
	return contracts.OperationOutput{Data: listings}, nil
}

func listEvents(reminders *reminderLedger) func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		remembered, err := reminders.eventsWithin(account.state, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		events := slices.Concat(reading.events, occupationEvents(call.Occupations), remembered)
		sortEvents(events)
		return contracts.OperationOutput{Data: publicEvents(events), Meta: reading.meta(call)}, nil
	}
}

func occupationEvents(occupations []contracts.Occupation) []calendarEvent {
	events := make([]calendarEvent, 0, len(occupations))
	for _, occupation := range occupations {
		events = append(events, calendarEvent{Title: occupation.Title, Start: occupation.Start, Origin: occupation.Origin})
	}
	return events
}

func freeSlots(reminders *reminderLedger) func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		minimum, err := readMinutes(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		if call.OccupationsCapped {
			return contracts.OperationOutput{}, ErrOccupationsCapped
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		remembered, err := reminders.eventsWithin(account.state, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		busy := slices.Concat(busyIntervals(reading.events), busyIntervals(remembered), occupationIntervals(call.Occupations))
		windows := freeWindows(busy, win, minimum)
		slots := make([]freeSlot, 0, len(windows))
		for _, window := range windows {
			slots = append(slots, freeSlot{
				Start:   window.start.In(win.zone),
				End:     window.end.In(win.zone),
				Minutes: int(window.duration() / time.Minute),
			})
		}
		return contracts.OperationOutput{Data: slots, Meta: reading.meta(call)}, nil
	}
}

func createEventCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return contracts.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	result, err := account.createEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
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
