package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const westernmostOffset = -12 * time.Hour

func westernmostZone() *time.Location {
	return time.FixedZone("UTC-12", int(westernmostOffset/time.Second))
}

const (
	rankCancelled = iota + 1
	rankLive
	rankInvited
)

const (
	paramUID    = "uid"
	paramAnswer = "answer"
	answerYes   = "yes"
	answerNo    = "no"
	maxUIDBytes = 255
)

var (
	// ErrInvitationNotFound reports a UID that no event of the calendars the instance exposes carries.
	ErrInvitationNotFound = errors.New("no event of the exposed calendars carries that UID")
	// ErrUIDInvalid reports a UID that is empty, too long, or holds a space or a control character.
	ErrUIDInvalid = errors.New("the invitation needs its UID: one value of at most 255 bytes, without spaces")
	// ErrAnswerInvalid reports an answer that is neither yes nor no.
	ErrAnswerInvalid = errors.New("the answer must be yes or no")
	// ErrNotParticipant reports an event whose invitees do not include the account.
	ErrNotParticipant = errors.New("the account is not an invitee of that event")
	// ErrEventCancelled reports an event that its organizer cancelled.
	ErrEventCancelled = errors.New("the event is cancelled")
	// ErrEventPast reports a single event that is already over.
	ErrEventPast = errors.New("the event is already over")
	// ErrOrganizerSelf reports an event the account organizes, which has no answer to give.
	ErrOrganizerSelf = errors.New("the account organizes that event: it has no answer to give")
	// ErrUIDAmbiguous reports a UID that several live events of one calendar carry, so none can be told apart as the invitation.
	ErrUIDAmbiguous = errors.New("several events of one calendar carry that UID: the invitation cannot be told apart")
	// ErrAttendeesIncomplete reports an event whose invitee list is partial and does not show the account.
	ErrAttendeesIncomplete = errors.New("the invitee list is incomplete: the calendar service does not show the account in it")
)

type rsvp int

const (
	rsvpYes rsvp = iota + 1
	rsvpNo
)

func parseRSVP(raw string) (rsvp, error) {
	switch raw {
	case answerYes:
		return rsvpYes, nil
	case answerNo:
		return rsvpNo, nil
	}
	return 0, ErrAnswerInvalid
}

func (answer rsvp) responseStatus() string {
	switch answer {
	case rsvpYes:
		return "accepted"
	case rsvpNo:
		return responseDeclined
	}
	return ""
}

type googleAttendee struct {
	Email          string `json:"email"`
	ResponseStatus string `json:"responseStatus"`
	Self           bool   `json:"self"`
}

type invitationView struct {
	Calendar            string          `json:"calendar"`
	Event               string          `json:"event"`
	UID                 string          `json:"uid"`
	Title               string          `json:"title"`
	Status              string          `json:"status"`
	Organizer           string          `json:"organizer"`
	Start               time.Time       `json:"start"`
	End                 time.Time       `json:"end"`
	Location            string          `json:"location,omitempty"`
	Recurring           bool            `json:"recurring"`
	Response            string          `json:"response,omitempty"`
	AttendeesIncomplete bool            `json:"attendees_incomplete,omitempty"`
	SeriesOver          bool            `json:"series_over,omitempty"`
	NextOccurrence      *time.Time      `json:"next_occurrence,omitempty"`
	ConflictsUntil      *time.Time      `json:"conflicts_until,omitempty"`
	Conflicts           []calendarEvent `json:"conflicts"`
}

type respondResult struct {
	Calendar  string `json:"calendar"`
	Event     string `json:"event"`
	Response  string `json:"response"`
	Recurring bool   `json:"recurring"`
	Changed   bool   `json:"changed"`
}

func parseUID(raw string) (string, error) {
	if raw == "" || len(raw) > maxUIDBytes || strings.ContainsFunc(raw, func(char rune) bool {
		return unicode.IsSpace(char) || unicode.IsControl(char)
	}) {
		return "", ErrUIDInvalid
	}
	return raw, nil
}

func (s *service) eventsByUID(ctx context.Context, calendar, uid string) ([]googleEvent, error) {
	var all []googleEvent
	query := url.Values{
		"iCalUID":       {uid},
		"showDeleted":   {"true"},
		paramMaxResults: {strconv.Itoa(pageSize)},
	}
	err := s.collectPages(ctx, calendarEventsPath(calendar), query, func(items []googleEvent) bool {
		all = append(all, items...)
		return false
	})
	return all, err
}

func (s *service) findByUID(ctx context.Context, calendar, uid string) (googleEvent, error) {
	items, err := s.eventsByUID(ctx, calendar, uid)
	if err != nil {
		return googleEvent{}, err
	}
	return chooseEvent(items)
}

func chooseEvent(items []googleEvent) (googleEvent, error) {
	if len(items) == 0 {
		return googleEvent{}, ErrInvitationNotFound
	}
	live := slices.DeleteFunc(slices.Clone(items), isCancelled)
	if len(live) == 0 {
		return items[0], nil
	}
	masters := slices.DeleteFunc(slices.Clone(live), func(event googleEvent) bool {
		return !isSeriesMaster(event)
	})
	switch {
	case len(masters) == 1:
		return masters[0], nil
	case len(masters) > 1, len(live) > 1:
		return googleEvent{}, ErrUIDAmbiguous
	}
	return live[0], nil
}

func isCancelled(event googleEvent) bool {
	return event.Status == statusCancelled
}

func isSeriesMaster(event googleEvent) bool {
	return len(event.Recurrence) > 0 && event.RecurringEventID == ""
}

type located struct {
	calendar string
	event    googleEvent
}

func (s *service) findInvitation(ctx context.Context, uid string) (located, error) {
	var best located
	bestRank := 0
	ambiguous := false
	for _, calendar := range s.exposed {
		event, err := s.findByUID(ctx, calendar, uid)
		if errors.Is(err, ErrInvitationNotFound) {
			continue
		}
		if errors.Is(err, ErrUIDAmbiguous) {
			ambiguous = true
			continue
		}
		if err != nil {
			return located{}, err
		}
		rank, err := invitationRank(event)
		if err != nil {
			return located{}, err
		}
		if rank > bestRank {
			best, bestRank = located{calendar: calendar, event: event}, rank
		}
	}
	if ambiguous && bestRank < rankInvited {
		return located{}, ErrUIDAmbiguous
	}
	if bestRank == 0 {
		return located{}, ErrInvitationNotFound
	}
	return best, nil
}

func invitationRank(event googleEvent) (int, error) {
	if isCancelled(event) {
		return rankCancelled, nil
	}
	self, err := ownAttendee(event.Attendees)
	if err != nil {
		return 0, err
	}
	if self.found {
		return rankInvited, nil
	}
	return rankLive, nil
}

func (s *service) invitation(ctx context.Context, uid string, zone *time.Location, now time.Time) (invitationView, error) {
	if _, err := parseUID(uid); err != nil {
		return invitationView{}, err
	}
	found, err := s.findInvitation(ctx, uid)
	if err != nil {
		return invitationView{}, err
	}
	raw := found.event
	event, err := convertEvent(rawEvent{Calendar: found.calendar, Event: raw}, zone)
	if err != nil {
		return invitationView{}, err
	}
	conflicts := []calendarEvent{}
	var series seriesReading
	switch {
	case isCancelled(raw):
	case isSeriesMaster(raw):
		series, err = s.readSeries(ctx, found.calendar, raw, now, zone)
		if err != nil {
			return invitationView{}, err
		}
		conflicts = series.conflicts
	default:
		conflicts, err = s.conflictsWith(ctx, window{from: event.Start, to: event.End, zone: zone}, uid)
		if err != nil {
			return invitationView{}, err
		}
	}
	self, err := ownAttendee(raw.Attendees)
	if err != nil {
		return invitationView{}, err
	}
	view := invitationView{
		Calendar:  found.calendar,
		Event:     raw.ID,
		UID:       uid,
		Title:     event.Title,
		Status:    raw.Status,
		Organizer: cleanText(raw.Organizer.Email),
		Start:     event.Start,
		End:       event.End,
		Location:  cleanText(raw.Location),
		Recurring: len(raw.Recurrence) > 0,
		Conflicts: conflicts,
	}
	if self.found {
		view.Response = self.attendee.ResponseStatus
	}
	view.AttendeesIncomplete = raw.AttendeesOmitted && !self.found
	if isSeriesMaster(raw) && !isCancelled(raw) {
		view.SeriesOver = !series.found
		if series.found {
			view.NextOccurrence = &series.next.Start
			view.ConflictsUntil = &series.until
		}
	}
	return view, nil
}

func (s *service) conflictsWith(ctx context.Context, win window, uid string) ([]calendarEvent, error) {
	events, err := s.eventsOfExposed(ctx, win)
	if err != nil {
		return nil, err
	}
	conflicts := []calendarEvent{}
	for index := range events {
		if events[index].ICalUID == uid {
			continue
		}
		if overlapsBusy([]calendarEvent{events[index]}, nil, win) {
			conflicts = append(conflicts, events[index])
		}
	}
	return conflicts, nil
}

func (s *service) respond(ctx context.Context, calendar, uid string, answer rsvp, now time.Time) (respondResult, error) {
	if !s.exposes(calendar) {
		return respondResult{}, ErrCalendarHidden
	}
	if _, err := parseUID(uid); err != nil {
		return respondResult{}, err
	}
	event, err := s.findByUID(ctx, calendar, uid)
	if err != nil {
		return respondResult{}, err
	}
	if answerErr := checkAnswerable(event, now); answerErr != nil {
		return respondResult{}, answerErr
	}
	if upcomingErr := s.checkUpcoming(ctx, calendar, event, now); upcomingErr != nil {
		return respondResult{}, upcomingErr
	}
	self, err := ownAttendee(event.Attendees)
	if err != nil {
		return respondResult{}, err
	}
	if !self.found {
		if event.AttendeesOmitted {
			return respondResult{}, ErrAttendeesIncomplete
		}
		return respondResult{}, ErrNotParticipant
	}
	target := answer.responseStatus()
	result := respondResult{Calendar: calendar, Event: event.ID, Response: target, Recurring: len(event.Recurrence) > 0}
	if self.attendee.ResponseStatus == target {
		return result, nil
	}
	if event.Etag == "" {
		return respondResult{}, ErrEventUnversioned
	}
	answered, err := withResponseStatus(self.raw, target)
	if err != nil {
		return respondResult{}, err
	}
	endpoint := calendarEventsPath(calendar) + "/" + url.PathEscape(event.ID)
	query := url.Values{paramSendUpdates: {sendUpdatesAll}}
	patch := attendeesPatch{AttendeesOmitted: true, Attendees: []json.RawMessage{answered}}
	var written googleEvent
	if err := s.call(ctx, http.MethodPatch, endpoint, query, event.Etag, patch, &written); err != nil {
		return respondResult{}, err
	}
	result.Changed = true
	return result, nil
}

func checkAnswerable(event googleEvent, now time.Time) error {
	if event.Status == statusCancelled {
		return ErrEventCancelled
	}
	if event.Organizer.Self {
		return ErrOrganizerSelf
	}
	if len(event.Recurrence) > 0 {
		return nil
	}
	over, err := isOver(event, now, westernmostZone())
	if err != nil {
		return err
	}
	if over {
		return ErrEventPast
	}
	return nil
}

func (s *service) checkUpcoming(ctx context.Context, calendar string, event googleEvent, now time.Time) error {
	if len(event.Recurrence) == 0 {
		return nil
	}
	_, upcoming, err := s.nextOccurrence(ctx, calendar, event.ID, now, westernmostZone(), time.UTC)
	if err != nil {
		return err
	}
	if !upcoming {
		return ErrEventPast
	}
	return nil
}

type selfAttendee struct {
	attendee googleAttendee
	raw      json.RawMessage
	found    bool
}

func decodeAttendee(raw json.RawMessage) (googleAttendee, error) {
	var attendee googleAttendee
	if err := json.Unmarshal(raw, &attendee); err != nil {
		return googleAttendee{}, ErrResponseInvalid
	}
	return attendee, nil
}

func ownAttendee(raws []json.RawMessage) (selfAttendee, error) {
	for index := range raws {
		attendee, err := decodeAttendee(raws[index])
		if err != nil {
			return selfAttendee{}, err
		}
		if attendee.Self {
			return selfAttendee{attendee: attendee, raw: raws[index], found: true}, nil
		}
	}
	return selfAttendee{}, nil
}

func withResponseStatus(raw json.RawMessage, responseStatus string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, ErrResponseInvalid
	}
	status, err := json.Marshal(responseStatus)
	if err != nil {
		return nil, err
	}
	fields["responseStatus"] = status
	encoded, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func invitationOperations() []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationInvite, Help: "calendar.op.invite", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(),
				calendarParam(),
				{Name: paramEvent, Help: "calendar.param.event", Role: contracts.ParamValue, Required: true},
				emailsParam(),
			},
		}, messaged(writing(inviteCall))),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationBook, Help: "calendar.op.book", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
				emailsParam(),
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(writing(bookCall))),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationInvitation, Help: "calendar.op.invitation", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{accountParam(), uidParam(), zoneParam()},
		}, messaged(invitationCall)).WithText(invitationText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationRespond, Help: "calendar.op.respond", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), calendarParam(), uidParam(), answerParam()},
		}, messaged(writing(respondCall))).WithText(respondText),
	}
}

func inviteCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	calendar := call.Path(paramCalendar).String()
	event, _ := call.Value(paramEvent)
	raw, _ := call.Value(paramEmails)
	result, err := account.inviteAttendees(ctx, calendar, event, strings.Split(raw, ","))
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func bookCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return contracts.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	raw, _ := call.Value(paramEmails)
	result, err := account.bookEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations, strings.Split(raw, ","))
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func invitationCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	zone, err := readZone(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.invitation(ctx, uid, zone, time.Now())
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func respondCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	raw, _ := call.Value(paramAnswer)
	answer, err := parseRSVP(raw)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.respond(ctx, call.Path(paramCalendar).String(), uid, answer, time.Now())
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func uidParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramUID, Help: "calendar.param.uid", Role: contracts.ParamValue, Required: true}
}

func answerParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramAnswer, Help: "calendar.param.answer", Role: contracts.ParamValue, Required: true}
}

func emailsParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramEmails, Help: "calendar.param.emails", Role: contracts.ParamValue, Required: true}
}
