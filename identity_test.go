package calendar

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	ownedConfirmed = `"status":"confirmed","organizer":{"self":true}`
	outcomeKept    = "kept"
	outcomeCreated = "created"
	outcomeClash   = "conflict"
)

func bookingItem(id string, start, end time.Time, fields string) string {
	return `{"id":"` + id + `","summary":"` + bookTitle + `","start":{"dateTime":"` + start.Format(time.RFC3339) +
		`"},"end":{"dateTime":"` + end.Format(time.RFC3339) + `"},` + fields + `}`
}

type identityOperation func(*service, window) (bool, error)

type identityCase struct {
	name    string
	items   func(win window) []string
	outcome string
}

func identityCases() []identityCase {
	return []identityCase{
		{
			name: "le même événement est gardé",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.to, ownedConfirmed)}
			},
			outcome: outcomeKept,
		},
		{
			name: "le même événement, titre entouré d'espaces chez le service",
			items: func(win window) []string {
				return []string{strings.Replace(bookingItem("other1", win.from, win.to, ownedConfirmed), bookTitle, " "+bookTitle+" ", 1)}
			},
			outcome: outcomeKept,
		},
		{
			name: "même titre et même début, fin différente",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.from.Add(30*time.Minute), ownedConfirmed)}
			},
			outcome: outcomeClash,
		},
		{
			name: "même titre et même début, chevauchement d'un autre événement",
			items: func(win window) []string {
				return []string{
					bookingItem("other1", win.from, win.from.Add(30*time.Minute), ownedConfirmed),
					eventJSON("busy1", win.from.Add(30*time.Minute), win.from.Add(60*time.Minute)),
				}
			},
			outcome: outcomeClash,
		},
		{
			name: "annulé",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.to, `"status":"cancelled","organizer":{"self":true}`)}
			},
			outcome: outcomeCreated,
		},
		{
			name: "transparent",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.to, `"status":"confirmed","transparency":"transparent","organizer":{"self":true}`)}
			},
			outcome: outcomeCreated,
		},
		{
			name: "occurrence d'une série",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.to, `"status":"confirmed","recurringEventId":"series1","organizer":{"self":true}`)}
			},
			outcome: outcomeClash,
		},
		{
			name: "organisé par un autre",
			items: func(win window) []string {
				return []string{bookingItem("other1", win.from, win.to, `"status":"confirmed","organizer":{"self":false}`)}
			},
			outcome: outcomeClash,
		},
		{
			name: "journée entière",
			items: func(window) []string {
				return []string{`{"id":"other1","summary":"` + bookTitle + `","status":"confirmed","organizer":{"self":true},` +
					`"start":{"date":"2027-03-28"},"end":{"date":"2027-03-29"}}`}
			},
			outcome: outcomeClash,
		},
	}
}

func agendaServer(t *testing.T, items []string, posts *atomic.Int32) *service {
	t.Helper()
	return serve(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPost:
			posts.Add(1)
			win := testWindow(t)
			reply(t, writer, bookingItem("created1", win.from, win.to, ownedConfirmed))
		case request.Method == http.MethodPatch:
			reply(t, writer, `{"etag":"\"v2\"","id":"other1"}`)
		case strings.HasSuffix(request.URL.Path, "/events"):
			reply(t, writer, `{"items":[`+strings.Join(items, ",")+`]}`)
		default:
			reply(t, writer, `{"etag":"\"v1\"","id":"other1","attendees":[]}`)
		}
	})
}

func TestTheSameEventRuleIsTheSameForCreateAndBook(t *testing.T) {
	operations := map[string]identityOperation{
		"create": func(service *service, win window) (bool, error) {
			result, err := service.createEvent(context.Background(), primaryCalendar, bookTitle, win, nil)
			return result.Kept, err
		},
		"book": func(service *service, win window) (bool, error) {
			result, err := service.bookEvent(context.Background(), primaryCalendar, bookTitle, win, nil, []string{"ana@example.com"})
			return result.Kept, err
		},
	}
	for _, testCase := range identityCases() {
		for name, operation := range operations {
			t.Run(name+" "+testCase.name, func(t *testing.T) {
				runIdentityCase(t, operation, testCase)
			})
		}
	}
}

func runIdentityCase(t *testing.T, operation identityOperation, testCase identityCase) {
	t.Helper()
	var posts atomic.Int32
	win := testWindow(t)
	service := agendaServer(t, testCase.items(win), &posts)
	kept, err := operation(service, win)
	checkIdentityOutcome(t, testCase.outcome, kept, err, posts.Load())
}

func checkIdentityOutcome(t *testing.T, outcome string, kept bool, err error, posts int32) {
	t.Helper()
	switch outcome {
	case outcomeKept:
		if err != nil || !kept || posts != 0 {
			t.Fatalf("kept=%v err=%v posts=%d, want the event kept without a write", kept, err, posts)
		}
	case outcomeCreated:
		if err != nil || kept || posts != 1 {
			t.Fatalf("kept=%v err=%v posts=%d, want a new event written once", kept, err, posts)
		}
	case outcomeClash:
		if !errors.Is(err, ErrEventConflict) || posts != 0 {
			t.Fatalf("err=%v posts=%d, want ErrEventConflict without a write", err, posts)
		}
	default:
		t.Fatalf("unknown expected outcome %q", outcome)
	}
}
