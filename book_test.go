package calendar

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const bookTitle = "Point projet"

func bookedJSON(id string, start, end time.Time) string {
	return `{"id":"` + id + `","status":"confirmed","summary":"` + bookTitle + `","start":{"dateTime":"` +
		start.Format(time.RFC3339) + `"},"end":{"dateTime":"` + end.Format(time.RFC3339) + `"}}`
}

func bookCallFor(t *testing.T, calendar string, emails string) contracts.OperationCall {
	t.Helper()
	path, err := contracts.ParseScopedPath(calendar)
	if err != nil {
		t.Fatal(err)
	}
	win := testWindow(t)
	return contracts.OperationCall{
		Paths: map[string]contracts.ScopedPath{paramCalendar: path},
		Values: map[string]string{
			paramTitle:  bookTitle,
			paramFrom:   win.from.Format(time.RFC3339),
			paramTo:     win.to.Format(time.RFC3339),
			paramZone:   "Europe/Paris",
			paramEmails: emails,
		},
	}
}

func TestBookCreatesTheEventWithItsInviteesInOneCall(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		writer.WriteHeader(http.StatusOK)
		win := testWindow(t)
		reply(t, writer, bookedJSON("booked1", win.from, win.to))
	})
	result, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com", "marc@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Kept || result.Event.ID != "booked1" || len(result.Invitees) != 2 {
		t.Fatalf("result = %+v, want the event created with two invitees", result)
	}
	if len(calls) != 2 {
		t.Fatalf("the service received %d calls, want the listing and one write", len(calls))
	}
	post := calls[1]
	if post.method != http.MethodPost || !strings.Contains(post.query, "sendUpdates=all") {
		t.Fatalf("book call = %s ?%s, want POST with sendUpdates=all", post.method, post.query)
	}
	if !strings.Contains(post.body, "ana@example.com") || !strings.Contains(post.body, "marc@example.org") {
		t.Fatalf("body = %s, want both invitees in the creation", post.body)
	}
}

func TestBookRefusesABusySlotWithoutWriting(t *testing.T) {
	var posts atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			posts.Add(1)
		}
		win := testWindow(t)
		reply(t, writer, `{"items":[`+eventJSON("busy1", win.from.Add(30*time.Minute), win.from.Add(90*time.Minute))+`]}`)
	})
	_, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com"})
	if !errors.Is(err, ErrEventConflict) {
		t.Fatalf("err = %v, want ErrEventConflict", err)
	}
	if posts.Load() != 0 {
		t.Fatalf("a busy slot was written %d times", posts.Load())
	}
}

func TestBookRefusesMalformedAddressesWithoutCallingTheService(t *testing.T) {
	for _, bad := range []string{"", "pas-une-adresse", "a@b", "a b@example.com", "@example.com"} {
		var calls []recordedCall
		service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
			reply(t, writer, `{"items":[]}`)
		})
		_, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{bad})
		if !errors.Is(err, ErrInviteeInvalid) {
			t.Fatalf("address %q: err = %v, want ErrInviteeInvalid", bad, err)
		}
		if len(calls) != 0 {
			t.Fatalf("address %q reached the service", bad)
		}
	}
}

func TestBookOnAHiddenCalendarIsRefusedWithoutCallingTheService(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[]}`)
	})
	_, err := service.bookEvent(context.Background(), "hidden@example.com", bookTitle, testWindow(t), nil, []string{"ana@example.com"})
	if !errors.Is(err, ErrCalendarHidden) {
		t.Fatalf("err = %v, want ErrCalendarHidden", err)
	}
	if len(calls) != 0 {
		t.Fatalf("a hidden calendar reached the service %d times", len(calls))
	}
}

func TestBookKeepsTheEventAlreadyThereAndAddsOnlyTheMissingInvitees(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/events"):
			win := testWindow(t)
			reply(t, writer, `{"items":[`+bookedJSON("kept1", win.from, win.to)+`]}`)
		case request.Method == http.MethodGet:
			reply(t, writer, `{"etag":"\"v1\"","id":"kept1","attendees":[{"email":"ana@example.com"}]}`)
		default:
			reply(t, writer, `{"etag":"\"v2\"","id":"kept1"}`)
		}
	})
	result, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com", "marc@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Kept || result.Event.ID != "kept1" || len(result.Invitees) != 2 {
		t.Fatalf("result = %+v, want the event kept with two invitees", result)
	}
	for _, call := range calls {
		if call.method == http.MethodPost {
			t.Fatal("a second event was created for a booking already there")
		}
	}
	patch := calls[len(calls)-1]
	if patch.method != http.MethodPatch || !strings.Contains(patch.query, "sendUpdates=all") {
		t.Fatalf("last call = %s ?%s, want PATCH with sendUpdates=all", patch.method, patch.query)
	}
}

func TestBookWithEveryInviteeAlreadyThereWritesNothing(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/events") {
			win := testWindow(t)
			reply(t, writer, `{"items":[`+bookedJSON("kept1", win.from, win.to)+`]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"kept1","attendees":[{"email":"Ana@example.com"}]}`)
	})
	result, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Kept {
		t.Fatalf("result = %+v, want the event kept", result)
	}
	for _, call := range calls {
		if call.method != http.MethodGet {
			t.Fatalf("a %s reached the service for nothing", call.method)
		}
	}
}

func TestBookAfterAnUnknownOutcomeKeepsTheEventOnRetry(t *testing.T) {
	var created atomic.Bool
	var posts atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		win := testWindow(t)
		switch {
		case request.Method == http.MethodPost:
			posts.Add(1)
			created.Store(true)
			writer.WriteHeader(http.StatusInternalServerError)
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/events"):
			if created.Load() {
				reply(t, writer, `{"items":[`+bookedJSON("kept1", win.from, win.to)+`]}`)
				return
			}
			reply(t, writer, `{"items":[]}`)
		default:
			reply(t, writer, `{"etag":"\"v1\"","id":"kept1","attendees":[]}`)
		}
	})
	_, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com"})
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("first run err = %v, want ErrOutcomeUnknown", err)
	}
	result, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, testWindow(t), nil, []string{"ana@example.com"})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !result.Kept || posts.Load() != 1 {
		t.Fatalf("retry result = %+v after %d writes, want the event kept with no second write", result, posts.Load())
	}
}

func TestBookHandlerMarksARefusalBeforeTheWriteAsUnsent(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[]}`)
	})
	call := bookCallFor(t, "hidden@example.com", "ana@example.com")
	_, err := bookCall(context.Background(), service, call)
	if !errors.Is(err, contracts.ErrConnectorUnsent) || !errors.Is(err, ErrCalendarHidden) {
		t.Fatalf("err = %v, want ErrConnectorUnsent wrapping ErrCalendarHidden", err)
	}
}

func TestBookHandlerDoesNotMarkAnUnknownOutcomeAsUnsent(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		reply(t, writer, `{"items":[]}`)
	})
	_, err := bookCall(context.Background(), service, bookCallFor(t, primaryCalendar, "ana@example.com"))
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrOutcomeUnknown", err)
	}
	if errors.Is(err, contracts.ErrConnectorUnsent) {
		t.Fatalf("err = %v, an unknown outcome must not claim the write never left", err)
	}
}

func TestBookHandlerTakesItsCalendarFromThePath(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		reply(t, writer, bookedJSON("booked1", testWindow(t).from, testWindow(t).to))
	})
	if _, err := bookCall(context.Background(), service, bookCallFor(t, primaryCalendar, "ana@example.com")); err != nil {
		t.Fatalf("book refused: %v", err)
	}
	post := calls[len(calls)-1]
	if post.method != http.MethodPost || post.path != "/calendars/primary/events" {
		t.Fatalf("book call = %s %s, want POST in the calendar named by the path", post.method, post.path)
	}
}

func TestBookAnUnknownOutcomeIsSignalledWithItsOwnMessage(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		reply(t, writer, `{"items":[]}`)
	})
	_, err := messaged(bookCall)(context.Background(), service, bookCallFor(t, primaryCalendar, "ana@example.com"))
	var keyed interface{ MessageKey() string }
	if !errors.As(err, &keyed) || keyed.MessageKey() != keyOutcomeUnknown {
		t.Fatalf("err = %v, want a message keyed %s", err, keyOutcomeUnknown)
	}
}
