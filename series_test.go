package calendar

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func seriesFixture() string {
	return strings.Replace(invitationJSON, `"status":"confirmed",`, `"status":"confirmed","recurrence":["RRULE:FREQ=WEEKLY"],`, 1)
}

func occurrenceOn(t *testing.T, id string, month time.Month, day int) string {
	t.Helper()
	zone := parisZone(t)
	return eventJSON(id, time.Date(2099, month, day, 10, 0, 0, 0, zone), time.Date(2099, month, day, 11, 0, 0, 0, zone))
}

func seriesCalendar(t *testing.T, listing, instances string, onWrite func(http.ResponseWriter, *http.Request)) (*service, *[]recordedCall) {
	t.Helper()
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPatch:
			onWrite(writer, request)
		case strings.HasSuffix(request.URL.Path, "/instances"):
			reply(t, writer, `{"items":[`+instances+`]}`)
		default:
			reply(t, writer, `{"items":[`+itemsWithUID(t, listing, request.URL.Query())+`]}`)
		}
	})
	return service, &calls
}

func TestRespondToASeriesWithNoUpcomingOccurrenceIsRefused(t *testing.T) {
	service, calls := seriesCalendar(t, seriesFixture(), "", noWrite(t))
	_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, time.Date(2100, 1, 1, 0, 0, 0, 0, parisZone(t)))
	if !errors.Is(err, ErrEventPast) {
		t.Fatalf("respond error = %v, want ErrEventPast", err)
	}
	if len(patchesOf(*calls)) != 0 {
		t.Fatalf("patches = %+v, want none", patchesOf(*calls))
	}
}

func TestRespondToASeriesAnswersItsWholeSeriesWhileOccurrencesRemain(t *testing.T) {
	service, calls := seriesCalendar(t, seriesFixture(), occurrenceOn(t, "i1", time.March, 28), func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{}`)
	})
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, time.Date(2099, 3, 1, 0, 0, 0, 0, parisZone(t)))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Recurring || !result.Changed || len(patchesOf(*calls)) != 1 {
		t.Fatalf("result = %+v with %d patches, want the series answered once", result, len(patchesOf(*calls)))
	}
}

func TestTheSeriesShowsItsNextOccurrenceAndTheLimitOfItsCheck(t *testing.T) {
	service, _ := seriesCalendar(t, seriesFixture(), occurrenceOn(t, "i1", time.March, 28), noWrite(t))
	now := time.Date(2099, 3, 1, 0, 0, 0, 0, parisZone(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), now)
	if err != nil {
		t.Fatal(err)
	}
	wantNext := time.Date(2099, 3, 28, 10, 0, 0, 0, parisZone(t))
	wantUntil := wantNext.Add(seriesLookahead)
	if view.NextOccurrence == nil || !view.NextOccurrence.Equal(wantNext) || view.ConflictsUntil == nil || !view.ConflictsUntil.Equal(wantUntil) {
		t.Fatalf("view = %+v, want next occurrence %v and conflicts checked until %v", view, wantNext, wantUntil)
	}
	if !view.Recurring || view.SeriesOver {
		t.Fatalf("view = %+v, want a recurring series still running", view)
	}
}

func TestASeriesConflictsOnAnyOfItsOccurrencesAndNotOutsideThem(t *testing.T) {
	zone := parisZone(t)
	busy := eventJSON("busy1", time.Date(2099, time.April, 11, 10, 30, 0, 0, zone), time.Date(2099, time.April, 11, 11, 30, 0, 0, zone))
	farAway := eventJSON("busy2", time.Date(2099, time.June, 1, 10, 0, 0, 0, zone), time.Date(2099, time.June, 1, 11, 0, 0, 0, zone))
	instances := strings.Join([]string{
		occurrenceOn(t, "i1", time.March, 28),
		occurrenceOn(t, "i2", time.April, 4),
		occurrenceOn(t, "i3", time.April, 11),
	}, ",")
	service, _ := seriesCalendar(t, seriesFixture()+","+busy+","+farAway, instances, noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", zone, time.Date(2099, 3, 1, 0, 0, 0, 0, zone))
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Conflicts) != 1 || view.Conflicts[0].ID != "busy1" {
		t.Fatalf("conflicts = %+v, want only busy1 on the third occurrence", view.Conflicts)
	}
}

func TestASeriesOverShowsNoConflictAndNoNextOccurrence(t *testing.T) {
	service, _ := seriesCalendar(t, seriesFixture(), "", noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Date(2100, 1, 1, 0, 0, 0, 0, parisZone(t)))
	if err != nil {
		t.Fatal(err)
	}
	if !view.SeriesOver || view.NextOccurrence != nil || view.ConflictsUntil != nil || len(view.Conflicts) != 0 {
		t.Fatalf("view = %+v, want a finished series with no next occurrence and no conflict", view)
	}
}
