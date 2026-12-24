package calendar

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const testToken = "ya29.test-token-value"

func tokenSecrets(t *testing.T) keptSecrets {
	t.Helper()
	return keptSecrets{contracts.ConnectorAccessToken: testToken}
}

func serve(t *testing.T, handler http.HandlerFunc) *service {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return newService(server.URL, tokenSecrets(t), []string{primaryCalendar})
}

func reply(t *testing.T, writer http.ResponseWriter, body string) {
	t.Helper()
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Errorf("write: %v", err)
	}
}

func testWindow(t *testing.T) window {
	t.Helper()
	return parisWindow(t, paris(t, 28, 0, 0), paris(t, 29, 0, 0))
}

func TestTheTokenTravelsOnlyInTheAuthorizationHeader(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		if strings.Contains(request.URL.String(), testToken) {
			t.Errorf("the token reached the URL: %s", request.URL)
		}
		reply(t, writer, `{"items":[]}`)
	})
	if _, err := service.calendarList(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAnAnswerRefusingTheTokenAsksForANewSignIn(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	})
	if _, err := service.calendarList(context.Background()); !errors.Is(err, ErrAccessRefused) {
		t.Fatalf("err = %v, want ErrAccessRefused", err)
	}
}

func TestAnErrorNeverRepeatsTheBodyOrTheToken(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
		reply(t, writer, "leaked "+testToken)
	})
	_, err := service.calendarList(context.Background())
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Status != http.StatusInternalServerError {
		t.Fatalf("err = %v, want a ServiceError with status 500", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("the error repeats the token: %v", err)
	}
}

func TestAnUnreachableServiceIsReportedWithoutItsAddress(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	service := newService(url, tokenSecrets(t), []string{primaryCalendar})
	_, err := service.calendarList(context.Background())
	if !errors.Is(err, ErrServiceUnreachable) {
		t.Fatalf("err = %v, want ErrServiceUnreachable", err)
	}
	if strings.Contains(err.Error(), url) {
		t.Fatalf("the error names the address: %v", err)
	}
}

func TestAMissingTokenStopsTheCall(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	t.Cleanup(server.Close)
	service := newService(server.URL, keptSecrets{}, []string{primaryCalendar})
	if _, err := service.calendarList(context.Background()); !errors.Is(err, contracts.ErrConnectorSecretMissing) {
		t.Fatalf("err = %v, want ErrConnectorSecretMissing", err)
	}
	if called {
		t.Fatal("the service was called without a token")
	}
}

func TestEveryPageOfTheCalendarListIsFollowed(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("pageToken") == "" {
			reply(t, writer, `{"items":[{"id":"a@example.test"}],"nextPageToken":"next"}`)
			return
		}
		if request.URL.Query().Get("pageToken") != "next" {
			t.Errorf("pageToken = %q", request.URL.Query().Get("pageToken"))
		}
		reply(t, writer, `{"items":[{"id":"b@example.test"}]}`)
	})
	entries, err := service.calendarList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].ID != "a@example.test" || entries[1].ID != "b@example.test" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestEventsCarryTheWindowAndAreConverted(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/calendars/primary/events" {
			t.Errorf("path = %s", request.URL.Path)
		}
		query := request.URL.Query()
		if query.Get("singleEvents") != "true" || query.Get("orderBy") != "startTime" {
			t.Errorf("query = %s", request.URL.RawQuery)
		}
		reply(t, writer, `{"items":[
			{"id":"1","summary":"Standup","start":{"dateTime":"2027-03-28T09:00:00+02:00"},"end":{"dateTime":"2027-03-28T09:30:00+02:00"}},
			{"id":"2","summary":"Holiday","start":{"date":"2027-03-28"},"end":{"date":"2027-03-29"},"transparency":"transparent"},
			{"id":"3","status":"cancelled","start":{"dateTime":"2027-03-28T11:00:00+02:00"},"end":{"dateTime":"2027-03-28T12:00:00+02:00"}}
		]}`)
	})
	events, err := service.events(context.Background(), primaryCalendar, testWindow(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	if !events[0].Start.Equal(paris(t, 28, 9, 0)) || events[0].AllDay {
		t.Fatalf("timed event = %+v", events[0])
	}
	if !events[1].AllDay || events[1].Transparency != transparencyTransparent {
		t.Fatalf("all day event = %+v", events[1])
	}
	if events[2].Status != statusCancelled {
		t.Fatalf("cancelled event = %+v", events[2])
	}
}

func TestAnEventWithoutAValidTimeIsRefused(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[{"id":"1","start":{"dateTime":"not a date"},"end":{"dateTime":"2027-03-28T09:30:00+02:00"}}]}`)
	})
	if _, err := service.events(context.Background(), primaryCalendar, testWindow(t)); !errors.Is(err, ErrResponseInvalid) {
		t.Fatalf("err = %v, want ErrResponseInvalid", err)
	}
}

func TestAnEventWithNoTimeAtAllIsRefused(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":[{"id":"1","start":{},"end":{}}]}`)
	})
	if _, err := service.events(context.Background(), primaryCalendar, testWindow(t)); !errors.Is(err, ErrResponseInvalid) {
		t.Fatalf("err = %v, want ErrResponseInvalid", err)
	}
}

func TestInvalidJSONIsRefused(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"items":`)
	})
	if _, err := service.calendarList(context.Background()); !errors.Is(err, ErrResponseInvalid) {
		t.Fatalf("err = %v, want ErrResponseInvalid", err)
	}
}

func TestAnOversizedAnswerIsRefusedWithoutBeingRead(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		chunk := []byte(strings.Repeat("a", 1<<20))
		for range 5 {
			if _, err := writer.Write(chunk); err != nil {
				t.Errorf("write: %v", err)
			}
		}
	})
	if _, err := service.calendarList(context.Background()); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	followed := false
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/elsewhere" {
			followed = true
			reply(t, writer, `{"items":[]}`)
			return
		}
		http.Redirect(writer, request, "/elsewhere", http.StatusFound)
	})
	_, err := service.calendarList(context.Background())
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Status != http.StatusFound {
		t.Fatalf("err = %v, want a ServiceError with status 302", err)
	}
	if followed {
		t.Fatal("the redirect was followed")
	}
}

func TestTheExposedCalendarsAreACopy(t *testing.T) {
	service := newService("http://unused.test", tokenSecrets(t), []string{primaryCalendar, "work@example.test"})
	exposed := service.exposedCalendars()
	exposed[0] = "changed"
	if service.exposedCalendars()[0] != primaryCalendar {
		t.Fatal("the exposed list was shared with the caller")
	}
}

func TestPrimaryIsSeenThroughTheWordPrimary(t *testing.T) {
	service := newService("http://unused.test", tokenSecrets(t), []string{primaryCalendar})
	if !service.sees(calendarEntry{ID: "me@example.test", Primary: true}) {
		t.Fatal("the primary calendar is not seen through primary")
	}
	if service.sees(calendarEntry{ID: "work@example.test"}) {
		t.Fatal("a calendar not exposed is seen")
	}
}

func TestTheTitleIsCleanedAndCapped(t *testing.T) {
	if got := cleanText("a\x00b\tc\u2028\u2029"); got != "abc" {
		t.Fatalf("cleanText = %q, want abc", got)
	}
	long := strings.Repeat("é", maxTextRunes+10)
	if got := cleanText(long); len([]rune(got)) != maxTextRunes {
		t.Fatalf("title has %d runes, want %d", len([]rune(got)), maxTextRunes)
	}
}
