package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	googleBase              = "https://www.googleapis.com/calendar/v3"
	maxResponseBytes        = 4 << 20
	pageSize                = 250
	paramMaxResults         = "maxResults"
	paramTimeMin            = "timeMin"
	paramTimeMax            = "timeMax"
	maxPages                = 20
	requestTimeout          = 20 * time.Second
	allDayLayout            = "2006-01-02"
	statusConfirmed         = "confirmed"
	statusCancelled         = "cancelled"
	responseDeclined        = "declined"
	transparencyTransparent = "transparent"
	maxTextRunes            = 200
)

var (
	// ErrAccessRefused reports that the service refused the access token: the operator signs in again.
	ErrAccessRefused = errors.New("the calendar service refused the access: sign in again")
	// ErrServiceUnreachable reports that the calendar service could not be reached.
	ErrServiceUnreachable = errors.New("the calendar service could not be reached")
	// ErrResponseTooLarge reports an answer of the calendar service above the size a call accepts.
	ErrResponseTooLarge = errors.New("the calendar service answered more than the call accepts")
	// ErrResponseInvalid reports an answer of the calendar service that is not the JSON it should be.
	ErrResponseInvalid = errors.New("the calendar service answered an unreadable event")
	// ErrAccessDenied reports that the service refuses the operation on that calendar: it is read only or the rights are missing.
	ErrAccessDenied = errors.New("the calendar service refuses this operation on that calendar")
	// ErrEventChanged reports that the service refused a change because the event changed since it was read.
	ErrEventChanged = errors.New("the calendar service refused the change because the event changed meanwhile")
	// ErrQuotaExceeded reports that the service refused the call because the request quota of the calendar is spent.
	ErrQuotaExceeded = errors.New("the calendar service refused the call: its request quota is spent")
	// ErrCalendarHidden reports a call naming a calendar the instance does not expose.
	ErrCalendarHidden = errors.New("the instance does not expose this calendar")
	// ErrTooManyPages reports a listing the service still continues after the pages a call reads, so the answer would be partial.
	ErrTooManyPages = errors.New("the calendar service has more pages than a call reads")
)

// ServiceError reports a status of the calendar service other than success or a refused token.
type ServiceError struct {
	Status int
}

func (e *ServiceError) Error() string {
	return "the calendar service answered " + strconv.Itoa(e.Status)
}

type service struct {
	base    string
	client  *http.Client
	secrets contracts.ConnectorSecrets
	exposed []string
	state   string
}

func newService(base string, secrets contracts.ConnectorSecrets, exposed []string) *service {
	return &service{
		base:    base,
		client:  &http.Client{Timeout: requestTimeout, CheckRedirect: refuseRedirect},
		secrets: secrets,
		exposed: exposed,
	}
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

type calendarEntry struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Primary bool   `json:"primary"`
}

type calendarListPage struct {
	Items         []calendarEntry `json:"items"`
	NextPageToken string          `json:"nextPageToken"`
}

type googleTime struct {
	DateTime string `json:"dateTime"`
	Date     string `json:"date"`
}

type googleOrganizer struct {
	Email string `json:"email"`
	Self  bool   `json:"self"`
}

type googleEvent struct {
	ID               string            `json:"id"`
	Etag             string            `json:"etag,omitempty"`
	Status           string            `json:"status"`
	Summary          string            `json:"summary"`
	Location         string            `json:"location,omitempty"`
	Transparency     string            `json:"transparency"`
	ICalUID          string            `json:"iCalUID,omitempty"`
	RecurringEventID string            `json:"recurringEventId,omitempty"`
	Recurrence       []string          `json:"recurrence,omitempty"`
	Organizer        googleOrganizer   `json:"organizer"`
	Start            googleTime        `json:"start"`
	End              googleTime        `json:"end"`
	Attendees        []json.RawMessage `json:"attendees,omitempty"`
	AttendeesOmitted bool              `json:"attendeesOmitted,omitempty"`
}

type eventsPage struct {
	Items         []googleEvent `json:"items"`
	NextPageToken string        `json:"nextPageToken"`
}

type rawEvent struct {
	Calendar string      `json:"calendar"`
	Event    googleEvent `json:"event"`
}

type calendarEvent struct {
	Calendar         string    `json:"calendar"`
	ID               string    `json:"id"`
	Title            string    `json:"title"`
	Status           string    `json:"-"`
	Transparency     string    `json:"-"`
	ICalUID          string    `json:"-"`
	RecurringEventID string    `json:"-"`
	OrganizedBySelf  bool      `json:"-"`
	Declined         bool      `json:"-"`
	Start            time.Time `json:"start"`
	End              time.Time `json:"end"`
	AllDay           bool      `json:"all_day"`
	Origin           string    `json:"origin"`
}

func (s *service) get(ctx context.Context, endpoint string, query url.Values, out any) error {
	return s.call(ctx, http.MethodGet, endpoint, query, "", nil, out)
}

func (s *service) fetchEvent(ctx context.Context, endpoint string) (googleEvent, error) {
	var event googleEvent
	err := s.get(ctx, endpoint, url.Values{}, &event)
	return event, err
}

func neverConnected(err error) bool {
	failure, found := errors.AsType[*net.OpError](err)
	return found && failure.Op == "dial"
}

func (s *service) call(ctx context.Context, method, endpoint string, query url.Values, ifMatch string, payload, out any) (err error) {
	token, err := s.secrets.Secret(ctx, contracts.ConnectorAccessToken)
	if err != nil {
		return err
	}
	sent, err := requestBody(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, method, s.base+endpoint+"?"+query.Encode(), sent)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token.Reveal())
	request.Header.Set("Accept", "application/json")
	if ifMatch != "" {
		request.Header.Set("If-Match", ifMatch)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.client.Do(request)
	if neverConnected(err) {
		return ErrServiceUnreachable
	}
	if err != nil {
		return departed(method, ErrServiceUnreachable, true)
	}
	defer func() {
		if closeErr := response.Body.Close(); closeErr != nil {
			err = errors.Join(err, departed(method, closeErr, true))
		}
	}()
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return departed(method, ErrAccessRefused, false)
	case response.StatusCode == http.StatusNotFound:
		return departed(method, ErrNotFound, false)
	case response.StatusCode == http.StatusForbidden:
		return departed(method, refusedForbidden(response.Body), false)
	case response.StatusCode == http.StatusPreconditionFailed:
		return departed(method, ErrEventChanged, false)
	case response.StatusCode >= http.StatusInternalServerError:
		return departed(method, &ServiceError{Status: response.StatusCode}, true)
	case response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices:
		return departed(method, &ServiceError{Status: response.StatusCode}, false)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return departed(method, ErrServiceUnreachable, true)
	}
	if len(body) > maxResponseBytes {
		return departed(method, ErrResponseTooLarge, true)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return departed(method, ErrResponseInvalid, true)
	}
	return nil
}

const maxRefusalBytes = 64 << 10

type refusal struct {
	Error struct {
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

func refusedForbidden(body io.Reader) error {
	var refused refusal
	if err := json.NewDecoder(io.LimitReader(body, maxRefusalBytes)).Decode(&refused); err != nil {
		return ErrAccessDenied
	}
	for _, detail := range refused.Error.Errors {
		if isQuotaReason(detail.Reason) {
			return ErrQuotaExceeded
		}
	}
	return ErrAccessDenied
}

func isQuotaReason(reason string) bool {
	switch reason {
	case "rateLimitExceeded", "userRateLimitExceeded", "quotaExceeded", "dailyLimitExceeded":
		return true
	}
	return false
}

func requestBody(payload any) (io.Reader, error) {
	if payload == nil {
		return http.NoBody, nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(encoded), nil
}

func calendarEventsPath(calendar string) string {
	return "/calendars/" + url.PathEscape(calendar) + "/events"
}

func (s *service) calendarList(ctx context.Context) ([]calendarEntry, error) {
	var entries []calendarEntry
	token := ""
	for range maxPages {
		var page calendarListPage
		query := url.Values{paramMaxResults: {strconv.Itoa(pageSize)}}
		if token != "" {
			query.Set("pageToken", token)
		}
		if err := s.get(ctx, "/users/me/calendarList", query, &page); err != nil {
			return nil, err
		}
		entries = append(entries, page.Items...)
		if page.NextPageToken == "" {
			return entries, nil
		}
		token = page.NextPageToken
	}
	return nil, ErrTooManyPages
}

func (s *service) rawEvents(ctx context.Context, calendar string, win window) ([]rawEvent, error) {
	var raws []rawEvent
	token := ""
	for range maxPages {
		var page eventsPage
		query := url.Values{
			paramTimeMin:    {win.from.Format(time.RFC3339)},
			paramTimeMax:    {win.to.Format(time.RFC3339)},
			"singleEvents":  {"true"},
			"orderBy":       {"startTime"},
			paramMaxResults: {strconv.Itoa(pageSize)},
		}
		if token != "" {
			query.Set("pageToken", token)
		}
		if err := s.get(ctx, calendarEventsPath(calendar), query, &page); err != nil {
			return nil, err
		}
		for index := range page.Items {
			raws = append(raws, rawEvent{Calendar: calendar, Event: page.Items[index]})
		}
		if page.NextPageToken == "" {
			return raws, nil
		}
		token = page.NextPageToken
	}
	return nil, ErrTooManyPages
}

func (s *service) events(ctx context.Context, calendar string, win window) ([]calendarEvent, error) {
	raws, err := s.rawEvents(ctx, calendar, win)
	if err != nil {
		return nil, err
	}
	return convertRaws(raws, win.zone)
}

func convertRaws(raws []rawEvent, zone *time.Location) ([]calendarEvent, error) {
	events := make([]calendarEvent, 0, len(raws))
	for index := range raws {
		event, err := convertEvent(raws[index], zone)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func convertEvent(raw rawEvent, zone *time.Location) (calendarEvent, error) {
	start, allDay, err := eventInstant(raw.Event.Start, zone)
	if err != nil {
		return calendarEvent{}, err
	}
	end, _, err := eventInstant(raw.Event.End, zone)
	if err != nil {
		return calendarEvent{}, err
	}
	self := ownAttendee(raw.Event.Attendees)
	return calendarEvent{
		Calendar:         raw.Calendar,
		ID:               raw.Event.ID,
		Title:            cleanText(raw.Event.Summary),
		Status:           raw.Event.Status,
		Transparency:     raw.Event.Transparency,
		ICalUID:          raw.Event.ICalUID,
		RecurringEventID: raw.Event.RecurringEventID,
		OrganizedBySelf:  raw.Event.Organizer.Self,
		Declined:         self.attendee.ResponseStatus == responseDeclined,
		Start:            start.In(zone),
		End:              end.In(zone),
		AllDay:           allDay,
		Origin:           originCalendar,
	}, nil
}

func eventInstant(moment googleTime, zone *time.Location) (time.Time, bool, error) {
	if moment.DateTime != "" {
		instant, err := time.Parse(time.RFC3339, moment.DateTime)
		if err != nil {
			return time.Time{}, false, ErrResponseInvalid
		}
		return instant, false, nil
	}
	if moment.Date != "" {
		day, err := time.ParseInLocation(allDayLayout, moment.Date, zone)
		if err != nil {
			return time.Time{}, false, ErrResponseInvalid
		}
		return day, true, nil
	}
	return time.Time{}, false, ErrResponseInvalid
}

func cleanText(raw string) string {
	kept := make([]rune, 0, maxTextRunes)
	for _, char := range raw {
		if unicode.IsControl(char) || unicode.In(char, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if len(kept) == maxTextRunes {
			break
		}
		kept = append(kept, char)
	}
	return strings.ToValidUTF8(string(kept), "")
}

func (s *service) exposedCalendars() []string {
	return slices.Clone(s.exposed)
}

func (s *service) sees(entry calendarEntry) bool {
	if slices.Contains(s.exposed, entry.ID) {
		return true
	}
	return entry.Primary && slices.Contains(s.exposed, primaryCalendar)
}

func (s *service) eventsOfExposed(ctx context.Context, win window) ([]calendarEvent, error) {
	reading, err := s.readExposed(ctx, win)
	if err != nil {
		return nil, err
	}
	if err := reading.missing(); err != nil {
		return nil, err
	}
	return reading.events, nil
}

func (s *service) readExposed(ctx context.Context, win window) (eventsReading, error) {
	var reading eventsReading
	for _, calendar := range s.exposed {
		events, err := s.events(ctx, calendar, win)
		switch {
		case err == nil:
			reading.events = append(reading.events, events...)
		case concernsOneCalendar(err):
			reading.unread = append(reading.unread, err)
		default:
			return eventsReading{}, err
		}
	}
	if len(reading.unread) == len(s.exposed) {
		return eventsReading{}, reading.unread[0]
	}
	return reading, nil
}

func concernsOneCalendar(err error) bool {
	for _, cause := range []error{ErrNotFound, ErrAccessDenied, ErrTooManyPages, ErrResponseTooLarge, ErrResponseInvalid} {
		if errors.Is(err, cause) {
			return true
		}
	}
	return false
}

func (s *service) rawEventsOfExposed(ctx context.Context, win window) ([]rawEvent, error) {
	var all []rawEvent
	for _, calendar := range s.exposed {
		raws, err := s.rawEvents(ctx, calendar, win)
		if err != nil {
			return nil, err
		}
		all = append(all, raws...)
	}
	return all, nil
}
