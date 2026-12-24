package calendar

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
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

func TestACancelledOccurrenceIsNeverTheNextOne(t *testing.T) {
	zone := parisZone(t)
	cancelled := variantOf(occurrenceOn(t, "i1", time.March, 28), `"status":"confirmed"`, `"status":"cancelled"`)
	service, _ := seriesCalendar(t, seriesFixture(), cancelled+","+occurrenceOn(t, "i2", time.April, 4), noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", zone, time.Date(2099, 3, 1, 0, 0, 0, 0, zone))
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2099, time.April, 4, 10, 0, 0, 0, zone)
	if view.NextOccurrence == nil || !view.NextOccurrence.Equal(want) {
		t.Fatalf("view = %+v, want the occurrence of %v", view, want)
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

const calendarAheadOfUTC = 14 * time.Hour

func allDayOccurrence(id string, day int) string {
	return fmt.Sprintf(`{"id":%q,"status":"confirmed","start":{"date":"2099-03-%02d"},"end":{"date":"2099-03-%02d"}}`, id, day, day+1)
}

func allDayInstances(t *testing.T, query url.Values, days []int) string {
	t.Helper()
	from, err := time.Parse(time.RFC3339, query.Get(paramTimeMin))
	if err != nil {
		t.Error(err)
	}
	listed := slices.DeleteFunc(slices.Clone(days), func(day int) bool {
		return !time.Date(2099, time.March, day+1, 0, 0, 0, 0, time.UTC).Add(-calendarAheadOfUTC).After(from)
	})
	index := len(query.Get("pageToken"))
	if index >= len(listed) {
		return `{"items":[]}`
	}
	occurrence := allDayOccurrence(fmt.Sprintf("i%d", listed[index]), listed[index])
	return fmt.Sprintf(`{"items":[%s],"nextPageToken":%q}`, occurrence, strings.Repeat("p", index+1))
}

func allDaySeriesCalendar(t *testing.T, days ...int) *service {
	t.Helper()
	var calls []recordedCall
	return recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		query := request.URL.Query()
		switch {
		case request.Method == http.MethodPatch:
			reply(t, writer, `{}`)
		case strings.HasSuffix(request.URL.Path, "/instances"):
			reply(t, writer, allDayInstances(t, query, days))
		default:
			reply(t, writer, `{"items":[`+itemsWithUID(t, seriesFixture(), query)+`]}`)
		}
	})
}

func TestAnAllDaySeriesIsShownAndAnsweredUntilItsLastDayIsOverEverywhere(t *testing.T) {
	cases := map[string]struct {
		now     time.Time
		over    bool
		wantErr error
	}{
		"the day goes on in the west": {now: time.Date(2099, time.March, 29, 11, 59, 0, 0, time.UTC)},
		"the day is over everywhere":  {now: time.Date(2099, time.March, 29, 12, 0, 0, 0, time.UTC), over: true, wantErr: ErrEventPast},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			service := allDaySeriesCalendar(t, 28)
			view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), test.now)
			if err != nil {
				t.Fatal(err)
			}
			lastDay := time.Date(2099, time.March, 28, 0, 0, 0, 0, parisZone(t))
			if view.SeriesOver != test.over || (!test.over && (view.NextOccurrence == nil || !view.NextOccurrence.Equal(lastDay))) {
				t.Fatalf("view = %+v, want over = %v and the last day in the zone asked for", view, test.over)
			}
			_, err = service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, test.now)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("respond error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestTheNextOccurrenceIsFoundBehindAPageOfFinishedOnes(t *testing.T) {
	service := allDaySeriesCalendar(t, 27, 28, 29)
	now := time.Date(2099, time.March, 29, 9, 0, 0, 0, time.UTC)
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2099, time.March, 29, 0, 0, 0, 0, parisZone(t))
	if view.SeriesOver || view.NextOccurrence == nil || !view.NextOccurrence.Equal(want) {
		t.Fatalf("view = %+v, want the occurrence of %v", view, want)
	}
}
