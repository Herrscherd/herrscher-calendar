package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
)

func endlessListing(t *testing.T, calls *atomic.Int32) http.HandlerFunc {
	t.Helper()
	return func(writer http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		reply(t, writer, `{"items":[],"nextPageToken":"more"}`)
	}
}

func TestAnEndlessEventsListingIsRefusedNotTruncated(t *testing.T) {
	var calls atomic.Int32
	service := serve(t, endlessListing(t, &calls))
	events, err := service.events(context.Background(), primaryCalendar, testWindow(t))
	if !errors.Is(err, ErrTooManyPages) {
		t.Fatalf("err = %v, want ErrTooManyPages", err)
	}
	if events != nil {
		t.Fatalf("events = %+v, want none: a partial listing must not be returned", events)
	}
	if got := calls.Load(); got != maxPages {
		t.Fatalf("calls = %d, want %d", got, maxPages)
	}
}

func TestAnEndlessCalendarListIsRefusedNotTruncated(t *testing.T) {
	var calls atomic.Int32
	service := serve(t, endlessListing(t, &calls))
	entries, err := service.calendarList(context.Background())
	if !errors.Is(err, ErrTooManyPages) {
		t.Fatalf("err = %v, want ErrTooManyPages", err)
	}
	if entries != nil {
		t.Fatalf("entries = %+v, want none", entries)
	}
}

func TestAListingEndingOnTheLastAllowedPageIsComplete(t *testing.T) {
	var calls atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		token := "more"
		if calls.Add(1) == maxPages {
			token = ""
		}
		reply(t, writer, fmt.Sprintf(`{"items":[],"nextPageToken":%q}`, token))
	})
	if _, err := service.events(context.Background(), primaryCalendar, testWindow(t)); err != nil {
		t.Fatalf("events = %v, want a complete listing on the last allowed page", err)
	}
	if got := calls.Load(); got != maxPages {
		t.Fatalf("calls = %d, want %d", got, maxPages)
	}
}
