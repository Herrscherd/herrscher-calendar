package calendar

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const seriesMasterJSON = `{"id":"master1","iCalUID":"uid1@example.com","etag":"\"m1\"","status":"confirmed","summary":"Serie","organizer":{"email":"boss@example.com"},"start":{"dateTime":"2099-03-28T10:00:00+01:00"},"end":{"dateTime":"2099-03-28T11:00:00+01:00"},"recurrence":["RRULE:FREQ=WEEKLY"],"attendees":[{"email":"me@example.com","responseStatus":"needsAction","self":true}]}`

const exceptionJSON = `{"id":"exc1","iCalUID":"uid1@example.com","recurringEventId":"master1","etag":"\"e1\"","status":"confirmed","summary":"Exception","organizer":{"email":"boss@example.com"},"start":{"dateTime":"2099-04-04T10:00:00+01:00"},"end":{"dateTime":"2099-04-04T11:00:00+01:00"},"attendees":[{"email":"me@example.com","responseStatus":"needsAction","self":true}]}`

func variantOf(base, old, replacement string) string {
	return strings.Replace(base, old, replacement, 1)
}

func cancelledCopyOf(base string) string {
	return variantOf(variantOf(base, `"id":"ev1"`, `"id":"ev0"`), `"status":"confirmed"`, `"status":"cancelled"`)
}

func replying(t *testing.T, body string) func(http.ResponseWriter, *http.Request) {
	t.Helper()
	return func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, body)
	}
}

func TestTheSeriesMasterIsAnsweredNotAnException(t *testing.T) {
	service, calls := invitationCalendar(t, exceptionJSON+","+seriesMasterJSON, replying(t, "{}"))
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	patches := patchesOf(*calls)
	if len(patches) != 1 || !strings.HasSuffix(patches[0].path, "/events/master1") {
		t.Fatalf("patches = %+v, want one PATCH on the series master master1", patches)
	}
	if result.Event != "master1" || !result.Recurring {
		t.Fatalf("result = %+v, want the series master answered", result)
	}
}

func TestTheLiveCopyWinsOverACancelledOne(t *testing.T) {
	cancelled := cancelledCopyOf(invitationJSON)
	service, _ := invitationCalendar(t, cancelled+","+invitationJSON, noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Event != "ev1" || view.Status != "confirmed" {
		t.Fatalf("view = %+v, want the live copy ev1", view)
	}
}

func TestAnAllCancelledUIDShowsItsStatusAndRefusesTheAnswer(t *testing.T) {
	service, _ := invitationCalendar(t, cancelledCopyOf(invitationJSON), noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "cancelled" || view.Conflicts == nil || len(view.Conflicts) != 0 {
		t.Fatalf("view = %+v, want the cancelled status and an empty list of conflicts", view)
	}
	_, err = service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, time.Now())
	if !errors.Is(err, ErrEventCancelled) {
		t.Fatalf("respond error = %v, want ErrEventCancelled", err)
	}
}

func TestTwoLiveEventsWithoutAMasterAreAmbiguous(t *testing.T) {
	second := variantOf(invitationJSON, `"id":"ev1"`, `"id":"ev2"`)
	service, _ := invitationCalendar(t, invitationJSON+","+second, noWrite(t))
	_, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if !errors.Is(err, ErrUIDAmbiguous) {
		t.Fatalf("invitation error = %v, want ErrUIDAmbiguous", err)
	}
	_, err = service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, time.Now())
	if !errors.Is(err, ErrUIDAmbiguous) {
		t.Fatalf("respond error = %v, want ErrUIDAmbiguous", err)
	}
}

func TestTheInvitedCopyWinsAcrossTwoCalendars(t *testing.T) {
	cancelled := cancelledCopyOf(invitationJSON)
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		listing := invitationJSON
		if !strings.Contains(request.URL.Path, "shared@example.com") {
			listing = cancelled
		}
		reply(t, writer, `{"items":[`+itemsWithUID(t, listing, request.URL.Query())+`]}`)
	})
	service.exposed = []string{primaryCalendar, "shared@example.com"}
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Calendar != "shared@example.com" || view.Event != "ev1" || view.Status != "confirmed" {
		t.Fatalf("view = %+v, want the live invitation of the shared calendar", view)
	}
}

func TestTheSameInvitationInAnotherCalendarIsNotAConflict(t *testing.T) {
	mirror := variantOf(invitationJSON, `"id":"ev1"`, `"id":"ev2"`)
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		listing := invitationJSON
		if strings.Contains(request.URL.Path, "shared@example.com") {
			listing = mirror
		}
		reply(t, writer, `{"items":[`+itemsWithUID(t, listing, request.URL.Query())+`]}`)
	})
	service.exposed = []string{primaryCalendar, "shared@example.com"}
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Event != "ev1" || len(view.Conflicts) != 0 {
		t.Fatalf("view = %+v, want ev1 with no conflict against its own copy", view)
	}
}

func TestTheLocationAndOrganizerOfAnInvitationAreCleaned(t *testing.T) {
	listing := variantOf(variantOf(invitationJSON, `"location":"Salle 3"`, "\"location\":\"Salle\\u0007\\u001b[2J 3\""), `"email":"boss@example.com"`, "\"email\":\"boss\\u0000@example.com\"")
	service, _ := invitationCalendar(t, listing, noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Location != "Salle[2J 3" || view.Organizer != "boss@example.com" {
		t.Fatalf("location = %q, organizer = %q, want control characters removed", view.Location, view.Organizer)
	}
}

func TestADeclinedEventIsNotBusyForTheInvitation(t *testing.T) {
	declined := `{"id":"busy3","status":"confirmed","summary":"Refus","start":{"dateTime":"2099-03-28T10:30:00+01:00"},"end":{"dateTime":"2099-03-28T11:30:00+01:00"},"attendees":[{"email":"me@example.com","responseStatus":"declined","self":true}]}`
	service, _ := invitationCalendar(t, invitationJSON+","+declined, noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want none: the account declined busy3", view.Conflicts)
	}
}

func TestAnAllDayEventIsAnswerableUntilItsDayIsOverEverywhere(t *testing.T) {
	allDay := variantOf(variantOf(invitationJSON, `"start":{"dateTime":"2099-03-28T10:00:00+01:00"}`, `"start":{"date":"2099-03-27"}`), `"end":{"dateTime":"2099-03-28T11:00:00+01:00"}`, `"end":{"date":"2099-03-28"}`)
	service, calls := invitationCalendar(t, allDay, replying(t, "{}"))
	beforeEnd := time.Date(2099, time.March, 28, 6, 0, 0, 0, time.UTC)
	if _, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, beforeEnd); err != nil {
		t.Fatalf("respond before the day is over everywhere: %v", err)
	}
	if len(patchesOf(*calls)) != 1 {
		t.Fatalf("patches = %d, want one", len(patchesOf(*calls)))
	}
	afterEnd := time.Date(2099, time.March, 28, 13, 0, 0, 0, time.UTC)
	_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpNo, afterEnd)
	if !errors.Is(err, ErrEventPast) {
		t.Fatalf("respond after the day is over everywhere: error = %v, want ErrEventPast", err)
	}
}

func TestAnInviteeAnswersASingleOccurrenceOfASeries(t *testing.T) {
	service, calls := invitationCalendar(t, exceptionJSON, replying(t, "{}"))
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpNo, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	patches := patchesOf(*calls)
	if len(patches) != 1 || !strings.HasSuffix(patches[0].path, "/events/exc1") || result.Recurring {
		t.Fatalf("patches = %+v, result = %+v, want one PATCH on the occurrence exc1 only", patches, result)
	}
}

func TestTheChosenEventDoesNotDependOnTheOrderOfTheCopies(t *testing.T) {
	master := googleEvent{ID: "master", Status: "confirmed", Recurrence: []string{"RRULE:FREQ=DAILY"}}
	exception := googleEvent{ID: "exception", Status: "confirmed", RecurringEventID: "master"}
	single := googleEvent{ID: "single", Status: "confirmed"}
	cancelled := googleEvent{ID: "cancelled", Status: statusCancelled}
	cases := map[string]struct {
		copies  []googleEvent
		want    string
		wantErr error
	}{
		"no copy":                 {wantErr: ErrInvitationNotFound},
		"master and exception":    {copies: []googleEvent{master, exception}, want: "master"},
		"live and cancelled":      {copies: []googleEvent{single, cancelled}, want: "single"},
		"exception and cancelled": {copies: []googleEvent{exception, cancelled}, want: "exception"},
		"only cancelled":          {copies: []googleEvent{cancelled}, want: "cancelled"},
		"two live":                {copies: []googleEvent{single, exception}, wantErr: ErrUIDAmbiguous},
		"two masters":             {copies: []googleEvent{master, master}, wantErr: ErrUIDAmbiguous},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			reversed := slices.Clone(test.copies)
			slices.Reverse(reversed)
			for _, copies := range [][]googleEvent{test.copies, reversed} {
				got, err := chooseEvent(copies)
				if !errors.Is(err, test.wantErr) || got.ID != test.want {
					t.Fatalf("chooseEvent = %q, %v, want %q, %v", got.ID, err, test.want, test.wantErr)
				}
			}
		})
	}
}

func TestACopyThatInvitesTheAccountWinsOverAnAmbiguousCalendar(t *testing.T) {
	twins := invitationJSON + "," + variantOf(invitationJSON, `"id":"ev1"`, `"id":"ev2"`)
	invited := variantOf(invitationJSON, `"id":"ev1"`, `"id":"ev3"`)
	cases := map[string]struct {
		shared  string
		want    string
		wantErr error
	}{
		"invited elsewhere":     {shared: invited, want: "ev3"},
		"not invited elsewhere": {shared: variantOf(invited, `"self":true`, `"self":false`), wantErr: ErrUIDAmbiguous},
		"absent elsewhere":      {wantErr: ErrUIDAmbiguous},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			var calls []recordedCall
			service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
				listing := twins
				if strings.Contains(request.URL.Path, "shared@example.com") {
					listing = test.shared
				}
				reply(t, writer, `{"items":[`+itemsWithUID(t, listing, request.URL.Query())+`]}`)
			})
			service.exposed = []string{primaryCalendar, "shared@example.com"}
			view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
			if !errors.Is(err, test.wantErr) || view.Event != test.want {
				t.Fatalf("invitation = %q, %v, want %q, %v", view.Event, err, test.want, test.wantErr)
			}
		})
	}
}
