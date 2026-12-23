package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	sendUpdatesNone = "none"
	sendUpdatesAll  = "all"
	maxInvitees     = 50
	maxEmailBytes   = 254
)

var (
	// ErrNotFound reports a call naming a calendar or an event the service does not have.
	ErrNotFound = errors.New("the Google Calendar service does not find that calendar or event")
	// ErrEventConflict reports an event whose time another event of the same calendar already takes.
	ErrEventConflict = errors.New("another event of that calendar takes that time")
	// ErrTitleInvalid reports an event without a title once control characters are removed.
	ErrTitleInvalid = errors.New("the event needs a title")
	// ErrInviteeInvalid reports an invitation whose addresses are not a list of email addresses.
	ErrInviteeInvalid = errors.New("the invitees must be email addresses separated by commas, fifty at most")
	// ErrEventUnversioned reports an event the service sent without the version a change needs, so nothing is written.
	ErrEventUnversioned = errors.New("the calendar service sent the event without the version needed to change it")
	// ErrOutcomeUnknown reports a write the calendar service may have kept before the answer was lost: booking again keeps the event.
	ErrOutcomeUnknown = errors.New("the calendar service did not confirm the write: it may have been kept, book again to check")
)

type attendee struct {
	Email string `json:"email"`
}

type writtenTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone,omitempty"`
}

type newEvent struct {
	Summary   string      `json:"summary"`
	Start     writtenTime `json:"start"`
	End       writtenTime `json:"end"`
	Attendees []attendee  `json:"attendees,omitempty"`
}

type attendeesPatch struct {
	Attendees []json.RawMessage `json:"attendees"`
}

type creation struct {
	Event calendarEvent `json:"event"`
	Kept  bool          `json:"kept"`
}

type invitation struct {
	Calendar string   `json:"calendar"`
	Event    string   `json:"event"`
	Invitees []string `json:"invitees"`
	Added    bool     `json:"added"`
}

type booking struct {
	Event    calendarEvent `json:"event"`
	Invitees []string      `json:"invitees"`
	Kept     bool          `json:"kept"`
}

type departure struct {
	err     error
	unknown bool
}

func (d departure) Error() string {
	return d.err.Error()
}

func (d departure) Unwrap() error {
	return d.err
}

func departed(method string, err error, unknown bool) error {
	if method == http.MethodGet {
		return err
	}
	return departure{err: err, unknown: unknown}
}

type placement struct {
	existing calendarEvent
	kept     bool
	body     newEvent
}

func (s *service) exposes(calendar string) bool {
	return slices.Contains(s.exposed, calendar)
}

func (s *service) place(ctx context.Context, calendar, title string, win window, occupations []contracts.Occupation, attendees []attendee) (placement, error) {
	if !s.exposes(calendar) {
		return placement{}, ErrCalendarHidden
	}
	summary := strings.TrimSpace(cleanTitle(title))
	if summary == "" {
		return placement{}, ErrTitleInvalid
	}
	busy, err := s.events(ctx, calendar, win)
	if err != nil {
		return placement{}, err
	}
	if existing, found := sameEvent(busy, summary, win); found {
		return placement{existing: existing, kept: true}, nil
	}
	if overlapsBusy(busy, occupations, win) {
		return placement{}, ErrEventConflict
	}
	return placement{body: newEvent{
		Summary:   summary,
		Start:     writtenTime{DateTime: win.from.Format(time.RFC3339), TimeZone: win.zone.String()},
		End:       writtenTime{DateTime: win.to.Format(time.RFC3339), TimeZone: win.zone.String()},
		Attendees: attendees,
	}}, nil
}

func (s *service) createEvent(ctx context.Context, calendar, title string, win window, occupations []contracts.Occupation) (creation, error) {
	decision, err := s.place(ctx, calendar, title, win, occupations, nil)
	if err != nil {
		return creation{}, err
	}
	if decision.kept {
		return creation{Event: decision.existing, Kept: true}, nil
	}
	event, err := s.insertEvent(ctx, calendar, win.zone, decision.body, sendUpdatesNone)
	if err != nil {
		return creation{}, err
	}
	return creation{Event: event}, nil
}

func (s *service) bookEvent(ctx context.Context, calendar, title string, win window, occupations []contracts.Occupation, emails []string) (booking, error) {
	result, err := s.bookAttempt(ctx, calendar, title, win, occupations, emails)
	if err != nil {
		return booking{}, bookFailure(err)
	}
	return result, nil
}

func bookFailure(err error) error {
	var sent departure
	if !errors.As(err, &sent) {
		return unsent(err)
	}
	if sent.unknown {
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, sent.err)
	}
	return sent.err
}

func unsent(err error) error {
	return fmt.Errorf("%w: %w", contracts.ErrConnectorUnsent, err)
}

func (s *service) bookAttempt(ctx context.Context, calendar, title string, win window, occupations []contracts.Occupation, emails []string) (booking, error) {
	addresses, err := parseInvitees(emails)
	if err != nil {
		return booking{}, err
	}
	decision, err := s.place(ctx, calendar, title, win, occupations, attendeesOf(addresses))
	if err != nil {
		return booking{}, err
	}
	if decision.kept {
		return s.keepBooked(ctx, calendar, decision.existing, addresses)
	}
	event, err := s.insertEvent(ctx, calendar, win.zone, decision.body, sendUpdatesAll)
	if err != nil {
		return booking{}, err
	}
	return booking{Event: event, Invitees: addresses}, nil
}

func (s *service) keepBooked(ctx context.Context, calendar string, existing calendarEvent, addresses []string) (booking, error) {
	result, err := s.inviteParsed(ctx, calendar, existing.ID, addresses)
	if err != nil {
		return booking{}, err
	}
	return booking{Event: existing, Invitees: result.Invitees, Kept: true}, nil
}

func attendeesOf(addresses []string) []attendee {
	attendees := make([]attendee, 0, len(addresses))
	for _, address := range addresses {
		attendees = append(attendees, attendee{Email: address})
	}
	return attendees
}

func (s *service) insertEvent(ctx context.Context, calendar string, zone *time.Location, body newEvent, sendUpdates string) (calendarEvent, error) {
	var created googleEvent
	query := url.Values{"sendUpdates": {sendUpdates}}
	if err := s.call(ctx, http.MethodPost, calendarEventsPath(calendar), query, "", body, &created); err != nil {
		return calendarEvent{}, err
	}
	event, err := convertEvent(rawEvent{Calendar: calendar, Event: created}, zone)
	if err != nil {
		return calendarEvent{}, departure{err: err, unknown: true}
	}
	return event, nil
}

func sameEvent(events []calendarEvent, title string, win window) (calendarEvent, bool) {
	for index := range events {
		if isBooking(events[index], title, win) {
			return events[index], true
		}
	}
	return calendarEvent{}, false
}

func isBooking(event calendarEvent, title string, win window) bool {
	return event.Title == title &&
		event.Start.Equal(win.from) && event.End.Equal(win.to) &&
		!event.AllDay &&
		event.Status == statusConfirmed &&
		event.Transparency != transparencyTransparent &&
		event.RecurringEventID == "" &&
		event.OrganizedBySelf
}

func (s *service) inviteAttendees(ctx context.Context, calendar, eventID string, emails []string) (invitation, error) {
	if !s.exposes(calendar) {
		return invitation{}, ErrCalendarHidden
	}
	if eventID == "" {
		return invitation{}, ErrNotFound
	}
	addresses, err := parseInvitees(emails)
	if err != nil {
		return invitation{}, err
	}
	return s.inviteParsed(ctx, calendar, eventID, addresses)
}

func (s *service) inviteParsed(ctx context.Context, calendar, eventID string, addresses []string) (invitation, error) {
	endpoint := calendarEventsPath(calendar) + "/" + url.PathEscape(eventID)
	current, err := s.fetchEvent(ctx, endpoint)
	if err != nil {
		return invitation{}, err
	}
	if current.Etag == "" {
		return invitation{}, ErrEventUnversioned
	}
	merge, err := addAttendees(current.Attendees, addresses)
	if err != nil {
		return invitation{}, err
	}
	invitees, err := attendeeEmails(merge.attendees)
	if err != nil {
		return invitation{}, err
	}
	result := invitation{Calendar: calendar, Event: eventID, Invitees: invitees, Added: merge.added}
	if !merge.added {
		return result, nil
	}
	var updated googleEvent
	query := url.Values{"sendUpdates": {sendUpdatesAll}}
	if err := s.call(ctx, http.MethodPatch, endpoint, query, current.Etag, attendeesPatch{Attendees: merge.attendees}, &updated); err != nil {
		return invitation{}, err
	}
	return result, nil
}

func overlapsBusy(events []calendarEvent, occupations []contracts.Occupation, win window) bool {
	for _, busy := range slices.Concat(busyIntervals(events), occupationIntervals(occupations)) {
		if busy.start.Before(win.to) && win.from.Before(busy.end) {
			return true
		}
	}
	return false
}

func parseInvitees(raw []string) ([]string, error) {
	if len(raw) == 0 || len(raw) > maxInvitees {
		return nil, ErrInviteeInvalid
	}
	addresses := make([]string, 0, len(raw))
	for _, candidate := range raw {
		address := strings.TrimSpace(candidate)
		if !validEmail(address) {
			return nil, ErrInviteeInvalid
		}
		if !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

func validEmail(address string) bool {
	if address == "" || len(address) > maxEmailBytes {
		return false
	}
	if strings.ContainsFunc(address, func(char rune) bool {
		return unicode.IsSpace(char) || unicode.IsControl(char)
	}) {
		return false
	}
	local, domain, found := strings.Cut(address, "@")
	return found && local != "" && strings.Contains(domain, ".") && !strings.Contains(domain, "@") &&
		!strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

type attendeeMerge struct {
	attendees []json.RawMessage
	added     bool
}

func addAttendees(current []json.RawMessage, addresses []string) (attendeeMerge, error) {
	merged := attendeeMerge{attendees: slices.Clone(current)}
	known, err := attendeeEmails(current)
	if err != nil {
		return attendeeMerge{}, err
	}
	for _, address := range addresses {
		if slices.ContainsFunc(known, func(email string) bool {
			return strings.EqualFold(email, address)
		}) {
			continue
		}
		raw, marshalErr := json.Marshal(attendee{Email: address})
		if marshalErr != nil {
			return attendeeMerge{}, marshalErr
		}
		merged.attendees = append(merged.attendees, raw)
		known = append(known, address)
		merged.added = true
	}
	return merged, nil
}

func attendeeEmails(attendees []json.RawMessage) ([]string, error) {
	emails := make([]string, 0, len(attendees))
	for _, raw := range attendees {
		var known attendee
		if err := json.Unmarshal(raw, &known); err != nil {
			return nil, ErrResponseInvalid
		}
		emails = append(emails, known.Email)
	}
	return emails, nil
}
