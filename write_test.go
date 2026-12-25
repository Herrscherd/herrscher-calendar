package calendar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

type recordedCall struct {
	method string
	path   string
	query  string
	body   string
}

func recordCalls(t *testing.T, calls *[]recordedCall, answer func(writer http.ResponseWriter, request *http.Request)) *service {
	t.Helper()
	return serve(t, func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		*calls = append(*calls, recordedCall{method: request.Method, path: request.URL.Path, query: request.URL.RawQuery, body: string(body)})
		answer(writer, request)
	})
}

func eventJSON(id string, start, end time.Time) string {
	return `{"id":"` + id + `","status":"confirmed","summary":"Existing","start":{"dateTime":"` +
		start.Format(time.RFC3339) + `"},"end":{"dateTime":"` + end.Format(time.RFC3339) + `"}}`
}

func TestCreateWritesTheEventWithoutInvitee(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		writer.WriteHeader(http.StatusOK)
		reply(t, writer, eventJSON("created1", testWindow(t).from, testWindow(t).to))
	})
	win := testWindow(t)
	created, err := service.createEvent(context.Background(), primaryCalendar, "Point projet", win, nil)
	if err != nil {
		t.Fatal(err)
	}
	if created.Kept || created.Event.ID != "created1" {
		t.Fatalf("created = %+v, want the event written", created)
	}
	post := calls[len(calls)-1]
	if post.method != http.MethodPost || !strings.Contains(post.query, "sendUpdates=none") {
		t.Fatalf("create call = %s ?%s, want POST with sendUpdates=none", post.method, post.query)
	}
	if strings.Contains(post.body, "attendees") {
		t.Fatalf("create body names invitees: %s", post.body)
	}
	if !strings.Contains(post.body, `"summary":"Point projet"`) {
		t.Fatalf("create body lacks the title: %s", post.body)
	}
}

func TestCreateKeepsAnEventAlreadyThereWithoutWriting(t *testing.T) {
	win := testWindow(t)
	var posts atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			posts.Add(1)
		}
		reply(t, writer, `{"items":[{"id":"kept1","status":"confirmed","organizer":{"self":true},"summary":"Point projet","start":{"dateTime":"`+
			win.from.Format(time.RFC3339)+`"},"end":{"dateTime":"`+win.to.Format(time.RFC3339)+`"}}]}`)
	})
	result, err := service.createEvent(context.Background(), primaryCalendar, "Point projet", win, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Kept || result.Event.ID != "kept1" || posts.Load() != 0 {
		t.Fatalf("result = %+v with %d writes, want the event kept without a write", result, posts.Load())
	}
}

func TestCreateRefusesATimeAnotherEventTakes(t *testing.T) {
	var posts atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			posts.Add(1)
		}
		win := testWindow(t)
		reply(t, writer, `{"items":[`+eventJSON("busy1", win.from.Add(30*time.Minute), win.from.Add(90*time.Minute))+`]}`)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
	if !errors.Is(err, ErrEventConflict) {
		t.Fatalf("err = %v, want ErrEventConflict", err)
	}
	if posts.Load() != 0 {
		t.Fatalf("a conflicting event was written %d times", posts.Load())
	}
}

func TestCreateAllowsATimeAFreeEventTakes(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			win := testWindow(t)
			transparent := strings.Replace(eventJSON("free1", win.from, win.to), `"status":"confirmed"`, `"status":"confirmed","transparency":"transparent"`, 1)
			reply(t, writer, `{"items":[`+transparent+`]}`)
			return
		}
		reply(t, writer, eventJSON("created2", testWindow(t).from, testWindow(t).to))
	})
	if _, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRefusesAnEmptyTitleWithoutCallingTheService(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[]}`)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, " \u0007 ", testWindow(t), nil)
	if !errors.Is(err, ErrTitleInvalid) {
		t.Fatalf("err = %v, want ErrTitleInvalid", err)
	}
	if len(calls) != 0 {
		t.Fatalf("%d calls reached the service", len(calls))
	}
}

func TestCreateOnAHiddenCalendarIsRefused(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[]}`)
	})
	_, err := service.createEvent(context.Background(), "other@example.com", "Point", testWindow(t), nil)
	if !errors.Is(err, ErrCalendarHidden) {
		t.Fatalf("err = %v, want ErrCalendarHidden", err)
	}
	if len(calls) != 0 {
		t.Fatalf("%d calls reached the service", len(calls))
	}
}

func TestAMissingCalendarIsReportedAsNotFound(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestARefusedTokenOnWriteAsksForANewSignIn(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		writer.WriteHeader(http.StatusUnauthorized)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
	if !errors.Is(err, ErrAccessRefused) {
		t.Fatalf("err = %v, want ErrAccessRefused", err)
	}
}

func TestInviteAddsTheAttendeesAndSendsTheInvitations(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[{"email":"ana@example.com"}]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	result, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com", "marc@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Added || len(result.Invitees) != 2 {
		t.Fatalf("result = %+v", result)
	}
	patch := calls[len(calls)-1]
	if patch.method != http.MethodPatch || !strings.Contains(patch.query, "sendUpdates=all") {
		t.Fatalf("invite call = %s ?%s, want PATCH with sendUpdates=all", patch.method, patch.query)
	}
	if !strings.Contains(patch.body, "marc@example.org") || !strings.Contains(patch.body, "ana@example.com") {
		t.Fatalf("patch body = %s, want both attendees", patch.body)
	}
}

func TestInviteSkipsTheWriteWhenEveryoneIsAlreadyInvited(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[{"email":"Ana@example.com"}]}`)
	})
	result, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Added {
		t.Fatalf("result says an invitation was added: %+v", result)
	}
	for _, call := range calls {
		if call.method != http.MethodGet {
			t.Fatalf("a %s reached the service for nothing", call.method)
		}
	}
}

func TestInviteRefusesMalformedAddressesWithoutCallingTheService(t *testing.T) {
	for _, bad := range []string{"", "pas-une-adresse", "a@b", "a b@example.com", "a@@example.com", "@example.com", "ana@x..test", "a(b)@example.com"} {
		var calls []recordedCall
		service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
			reply(t, writer, `{}`)
		})
		_, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{bad})
		if !errors.Is(err, ErrInviteeInvalid) {
			t.Fatalf("address %q: err = %v, want ErrInviteeInvalid", bad, err)
		}
		if len(calls) != 0 {
			t.Fatalf("address %q reached the service", bad)
		}
	}
}

func TestInviteOnAHiddenCalendarIsRefused(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{}`)
	})
	_, err := service.inviteAttendees(context.Background(), "other@example.com", "ev1", []string{"ana@example.com"})
	if !errors.Is(err, ErrCalendarHidden) {
		t.Fatalf("err = %v, want ErrCalendarHidden", err)
	}
	if len(calls) != 0 {
		t.Fatalf("%d calls reached the service", len(calls))
	}
}

func TestInviteOnAnUnknownEventIsNotFound(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	})
	_, err := service.inviteAttendees(context.Background(), primaryCalendar, "gone", []string{"ana@example.com"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTheInviteRequestNeverRepeatsTheToken(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusForbidden)
		reply(t, writer, "leaked "+testToken)
	})
	_, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com"})
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v, want a refusal without the token", err)
	}
}

func TestInviteKeepsTheFieldsOfTheAttendeesAlreadyThere(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[{"email":"ana@example.com","displayName":"Ana","optional":true,"responseStatus":"accepted"}]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	if _, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"marc@example.org"}); err != nil {
		t.Fatal(err)
	}
	patch := calls[len(calls)-1]
	for _, kept := range []string{`"displayName":"Ana"`, `"optional":true`, `"responseStatus":"accepted"`} {
		if !strings.Contains(patch.body, kept) {
			t.Fatalf("patch body = %s, want the attendee already there with %s", patch.body, kept)
		}
	}
}

func TestInviteAcceptsFiftyAddressesAndRefusesFiftyOne(t *testing.T) {
	addresses := func(count int) []string {
		out := make([]string, 0, count)
		for i := range count {
			out = append(out, "guest"+strconv.Itoa(i)+"@example.com")
		}
		return out
	}
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	result, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", addresses(maxInvitees))
	if err != nil {
		t.Fatalf("fifty addresses refused: %v", err)
	}
	if len(result.Invitees) != maxInvitees {
		t.Fatalf("invitees = %d, want %d", len(result.Invitees), maxInvitees)
	}
	calls = nil
	_, err = service.inviteAttendees(context.Background(), primaryCalendar, "ev1", addresses(maxInvitees+1))
	if !errors.Is(err, ErrInviteeInvalid) {
		t.Fatalf("fifty-one addresses: err = %v, want ErrInviteeInvalid", err)
	}
	if len(calls) != 0 {
		t.Fatalf("%d calls reached the service for fifty-one addresses", len(calls))
	}
}

func TestAForbiddenCreateIsTypedAsAccessDenied(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		writer.WriteHeader(http.StatusForbidden)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("err = %v, want ErrAccessDenied", err)
	}
}

func TestInviteSendsTheEtagItReadAndIsAcceptedWhenTheEventIsUnchanged(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"id":"ev1","etag":"\"v1\"","attendees":[]}`)
			return
		}
		if request.Header.Get("If-Match") != `"v1"` {
			writer.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	if _, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com"}); err != nil {
		t.Fatalf("err = %v, want the invitation accepted", err)
	}
}

func TestAChangedEventRefusedOnInviteIsTypedAsEventChanged(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"id":"ev1","etag":"\"v1\"","attendees":[]}`)
			return
		}
		if request.Header.Get("If-Match") != `"v2"` {
			writer.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	_, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com"})
	if !errors.Is(err, ErrEventChanged) {
		t.Fatalf("err = %v, want ErrEventChanged when the etag read no longer matches", err)
	}
}

func TestAQuotaRefusalIsTypedAsQuotaExceeded(t *testing.T) {
	for _, reason := range []string{"rateLimitExceeded", "userRateLimitExceeded", "quotaExceeded", "dailyLimitExceeded"} {
		body := `{"error":{"errors":[{"domain":"usageLimits","reason":"` + reason + `"}]}}`
		service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
			if request.Method == http.MethodGet {
				reply(t, writer, `{"items":[]}`)
				return
			}
			writer.WriteHeader(http.StatusForbidden)
			reply(t, writer, body)
		})
		_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
		if !errors.Is(err, ErrQuotaExceeded) {
			t.Fatalf("reason %s: err = %v, want ErrQuotaExceeded", reason, err)
		}
	}
}

func TestAForbiddenRefusalWithAnotherReasonIsTypedAsAccessDenied(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[]}`)
			return
		}
		writer.WriteHeader(http.StatusForbidden)
		reply(t, writer, `{"error":{"errors":[{"domain":"calendar","reason":"insufficientPermissions"}]}}`)
	})
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", testWindow(t), nil)
	if !errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrAccessDenied and not a quota", err)
	}
}

func TestTheInviteHandlerTakesItsCalendarFromThePath(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	calendar, err := contracts.ParseScopedPath(primaryCalendar)
	if err != nil {
		t.Fatal(err)
	}
	call := contracts.OperationCall{
		Paths:  map[string]contracts.ScopedPath{paramCalendar: calendar},
		Values: map[string]string{paramEvent: "ev1", paramEmails: "ana@example.com"},
	}
	if _, err := inviteCall(context.Background(), service, call); err != nil {
		t.Fatalf("invite refused: %v", err)
	}
	patch := calls[len(calls)-1]
	if patch.method != http.MethodPatch || patch.path != "/calendars/primary/events/ev1" {
		t.Fatalf("invite call = %s %s, want PATCH of the event in the calendar named by the path", patch.method, patch.path)
	}
}

func TestInviteAddsOneAttendeeForAddressesThatDifferOnlyByCase(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[]}`)
			return
		}
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1"}`)
	})
	result, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"Ana@example.com", "ana@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Invitees) != 1 {
		t.Fatalf("invitees = %v, want one attendee", result.Invitees)
	}
	patch := calls[len(calls)-1]
	if strings.Count(patch.body, `"email"`) != 1 {
		t.Fatalf("patch body = %s, want a single attendee", patch.body)
	}
}

func TestInviteSkipsAnAddressAlreadyInvitedUnderAnotherCase(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[{"email":"ana@example.com"}]}`)
	})
	result, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ANA@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Added {
		t.Fatalf("result says an invitation was added for an invitee already there: %+v", result)
	}
	for _, call := range calls {
		if call.method != http.MethodGet {
			t.Fatalf("a %s reached the service for an invitee already there", call.method)
		}
	}
}

func TestInviteRefusesAnEventWithoutItsVersionBeforeAnyPatch(t *testing.T) {
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"id":"ev1","attendees":[]}`)
	})
	_, err := service.inviteAttendees(context.Background(), primaryCalendar, "ev1", []string{"ana@example.com"})
	if !errors.Is(err, ErrEventUnversioned) {
		t.Fatalf("err = %v, want ErrEventUnversioned", err)
	}
	for _, call := range calls {
		if call.method == http.MethodPatch {
			t.Fatalf("a PATCH went out without an etag: %+v", call)
		}
	}
}
