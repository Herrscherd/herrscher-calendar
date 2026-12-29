package calendar

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-calendar/calendarapi"
)

type calendarAnswer struct {
	status int
	body   string
}

func calendarsServer(t *testing.T, answers map[string]calendarAnswer) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/calendars/"), "/events")
		answer, held := answers[name]
		if !held {
			t.Errorf("unexpected request for %q", request.URL.Path)
		}
		if answer.status != 0 {
			writer.WriteHeader(answer.status)
		}
		reply(t, writer, answer.body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func timedEvent(from, to time.Time) calendarAnswer {
	return calendarAnswer{body: `{"items":[{"id":"e1","summary":"Point budget","start":{"dateTime":` + strconv.Quote(from.Format(time.RFC3339)) + `},"end":{"dateTime":` + strconv.Quote(to.Format(time.RFC3339)) + `}}]}`}
}

func finderOf(t *testing.T, base string, config connector.Config) calendarapi.FreeSlotFinder {
	t.Helper()
	value, err := connectorWith(base).Peer(t.Context(), config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("Peer: %v", err)
	}
	finder, ok := value.(calendarapi.FreeSlotFinder)
	if !ok {
		t.Fatalf("Peer = %T, want a free slot finder", value)
	}
	return finder
}

func morningQuery(t *testing.T) calendarapi.FreeSlotQuery {
	t.Helper()
	return calendarapi.FreeSlotQuery{
		From:    paris(t, 10, 8, 0),
		To:      paris(t, 10, 13, 0),
		Minimum: 30 * time.Minute,
		Limit:   calendarapi.MaxFreeSlots,
	}
}

func assertSlots(t *testing.T, got []calendarapi.Period, want ...calendarapi.Period) {
	t.Helper()
	same := func(left, right calendarapi.Period) bool {
		return left.Start.Equal(right.Start) && left.End.Equal(right.End)
	}
	if !slices.EqualFunc(got, want, same) {
		t.Fatalf("slots = %v, want %v", got, want)
	}
}

func TestAPeerFindsTheSlotsThatFreeAnswers(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{primaryCalendar: timedEvent(paris(t, 10, 9, 0), paris(t, 10, 10, 0))})
	config := prepConfig(t, nil, nil)
	account, err := newAccountService(base, config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	makeStateDir(t, account.state)
	ledger := &reminderLedger{}
	_, err = ledger.add(account, primaryCalendar, "call", paris(t, 10, 11, 0))
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	run := paris(t, 10, 12, 0)
	query := morningQuery(t)
	query.Busy = []calendarapi.Period{{Start: run, End: run.Add(occupationBlock)}}
	found, err := finderOf(t, base, config).FindFreeSlots(t.Context(), query)
	if err != nil {
		t.Fatalf("FindFreeSlots: %v", err)
	}
	if found.Partial {
		t.Fatal("the answer is partial though every calendar was read")
	}
	if !found.SyncedAt.IsZero() {
		t.Fatalf("SyncedAt = %v though the calendars were read for this search", found.SyncedAt)
	}
	assertSlots(t, found.Slots,
		calendarapi.Period{Start: paris(t, 10, 8, 0), End: paris(t, 10, 9, 0)},
		calendarapi.Period{Start: paris(t, 10, 10, 0), End: paris(t, 10, 11, 0)},
		calendarapi.Period{Start: paris(t, 10, 11, 1), End: paris(t, 10, 12, 0)},
		calendarapi.Period{Start: paris(t, 10, 12, 1), End: paris(t, 10, 13, 0)},
	)

	call := windowCall(map[string]string{
		paramFrom:    query.From.Format(time.RFC3339),
		paramTo:      query.To.Format(time.RFC3339),
		paramZone:    "Europe/Paris",
		paramMinutes: "30",
	})
	call.Occupations = []connector.Occupation{{Start: run, Title: "Tâche", Origin: connector.OccupationOriginSchedule}}
	output, err := freeSlots(ledger)(t.Context(), account, call)
	if err != nil {
		t.Fatalf("freeSlots: %v", err)
	}
	slots, ok := output.Data.([]freeSlot)
	if !ok {
		t.Fatalf("free answers %T", output.Data)
	}
	answered := make([]calendarapi.Period, 0, len(slots))
	for _, slot := range slots {
		answered = append(answered, calendarapi.Period{Start: slot.Start, End: slot.End})
	}
	assertSlots(t, answered, found.Slots...)
}

func TestTheLimitKeepsTheEarliestSlots(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{primaryCalendar: timedEvent(paris(t, 10, 9, 0), paris(t, 10, 10, 0))})
	query := morningQuery(t)
	query.Limit = 1
	found, err := finderOf(t, base, prepConfig(t, nil, nil)).FindFreeSlots(t.Context(), query)
	if err != nil {
		t.Fatalf("FindFreeSlots: %v", err)
	}
	assertSlots(t, found.Slots, calendarapi.Period{Start: paris(t, 10, 8, 0), End: paris(t, 10, 9, 0)})
}

func TestAnAllDayEventIsBoundedInTheZoneOfTheQuery(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{primaryCalendar: {body: `{"items":[{"id":"e1","start":{"date":"2027-03-10"},"end":{"date":"2027-03-11"}}]}`}})
	query := morningQuery(t)
	query.To = paris(t, 11, 2, 0)
	found, err := finderOf(t, base, prepConfig(t, nil, nil)).FindFreeSlots(t.Context(), query)
	if err != nil {
		t.Fatalf("FindFreeSlots: %v", err)
	}
	assertSlots(t, found.Slots, calendarapi.Period{Start: paris(t, 11, 0, 0), End: paris(t, 11, 2, 0)})
	if got := found.Slots[0].Start.Location(); got != query.From.Location() {
		t.Fatalf("slots are dated in %v, want the zone of the query", got)
	}
}

func TestACalendarThatCannotBeReadMakesThePeerAnswerPartial(t *testing.T) {
	unreadable := map[string]calendarAnswer{
		"refused": {status: http.StatusForbidden, body: `{}`},
		"gone":    {status: http.StatusNotFound, body: `{}`},
		"garbled": {body: `not json`},
		"endless": {body: `{"items":[],"nextPageToken":"more"}`},
		"too big": {body: strings.Repeat(" ", maxResponseBytes+1)},
	}
	for name, answer := range unreadable {
		t.Run(name, func(t *testing.T) {
			base := calendarsServer(t, map[string]calendarAnswer{
				"team": answer,
				"home": timedEvent(paris(t, 10, 8, 0), paris(t, 10, 12, 0)),
			})
			config := prepConfig(t, map[string]string{settingCalendars: "team,home"}, nil)
			found, err := finderOf(t, base, config).FindFreeSlots(t.Context(), morningQuery(t))
			if err != nil {
				t.Fatalf("FindFreeSlots: %v", err)
			}
			if !found.Partial {
				t.Fatal("the answer does not say that a calendar could not be read")
			}
			assertSlots(t, found.Slots, calendarapi.Period{Start: paris(t, 10, 12, 0), End: paris(t, 10, 13, 0)})
		})
	}
}

func TestFreeRefusesToAnswerWithoutOneOfItsCalendars(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{
		"team": {status: http.StatusForbidden, body: `{}`},
		"home": {body: `{"items":[]}`},
	})
	account, err := newAccountService(base, prepConfig(t, map[string]string{settingCalendars: "team,home"}, nil), tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	win := parisWindow(t, paris(t, 10, 8, 0), paris(t, 10, 13, 0))
	if _, err := account.eventsWithin(t.Context(), win); !errors.Is(err, ErrAccessDenied) {
		t.Errorf("eventsWithin = %v, want ErrAccessDenied", err)
	}
	if _, err := account.eventsOfExposed(t.Context(), win); !errors.Is(err, ErrAccessDenied) {
		t.Errorf("eventsOfExposed = %v, want ErrAccessDenied", err)
	}
}

func keepCopy(t *testing.T, config connector.Config, query calendarapi.FreeSlotQuery, events ...rawEvent) time.Time {
	t.Helper()
	state := instanceDir(config.Dir, config.Instance)
	makeStateDir(t, state)
	snap := snapshot{SyncedAt: time.Now(), From: query.From, To: query.To, Complete: true, Events: events}
	if err := writeSnapshot(state, snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	return snap.SyncedAt
}

func assertFailure(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) || got.Error() != want.Error() {
		t.Fatalf("err = %v, want exactly %v", got, want)
	}
}

func TestAPeerGetsNoAnswerWhenTheAccountCannotBeRead(t *testing.T) {
	free := calendarAnswer{body: `{"items":[]}`}
	tests := map[string]struct {
		team, home calendarAnswer
		want       error
	}{
		"every calendar denied":  {team: calendarAnswer{status: http.StatusForbidden}, home: calendarAnswer{status: http.StatusNotFound}, want: calendarapi.ErrFreeSlotAccess},
		"every calendar gone":    {team: calendarAnswer{status: http.StatusNotFound}, home: calendarAnswer{status: http.StatusNotFound}, want: calendarapi.ErrFreeSlotAccess},
		"every calendar garbled": {team: calendarAnswer{body: `not json`}, home: calendarAnswer{body: `not json`}, want: calendarapi.ErrFreeSlotUnavailable},
		"access refused":         {team: free, home: calendarAnswer{status: http.StatusUnauthorized}, want: calendarapi.ErrFreeSlotAccess},
		"quota spent":            {team: free, home: calendarAnswer{status: http.StatusForbidden, body: `{"error":{"errors":[{"reason":"quotaExceeded"}]}}`}, want: calendarapi.ErrFreeSlotUnavailable},
		"service failing":        {team: free, home: calendarAnswer{status: http.StatusServiceUnavailable}, want: calendarapi.ErrFreeSlotUnavailable},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			base := calendarsServer(t, map[string]calendarAnswer{"team": test.team, "home": test.home})
			config := prepConfig(t, map[string]string{settingCalendars: "team,home"}, nil)
			query := morningQuery(t)
			keepCopy(t, config, query)
			_, err := finderOf(t, base, config).FindFreeSlots(t.Context(), query)
			assertFailure(t, err, test.want)
		})
	}
}

func TestAPeerIsToldToSignInAgainWhenTheHostHoldsNoToken(t *testing.T) {
	account, err := newAccountService(calendarsServer(t, nil), prepConfig(t, nil, nil), keptSecrets{})
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	_, err = accountSlots{account: account, reminders: &reminderLedger{}}.FindFreeSlots(t.Context(), morningQuery(t))
	assertFailure(t, err, calendarapi.ErrFreeSlotAccess)
}

func TestAnAnswerFromTheLocalCopyCarriesItsAge(t *testing.T) {
	config := prepConfig(t, nil, nil)
	query := morningQuery(t)
	synced := keepCopy(t, config, query, rawAt("stored", paris(t, 10, 8, 0), paris(t, 10, 12, 0)))
	found, err := finderOf(t, closedServer(t), config).FindFreeSlots(t.Context(), query)
	if err != nil {
		t.Fatalf("FindFreeSlots: %v", err)
	}
	if !found.SyncedAt.Equal(synced) {
		t.Errorf("SyncedAt = %v, want the time of the copy %v", found.SyncedAt, synced)
	}
	assertSlots(t, found.Slots, calendarapi.Period{Start: paris(t, 10, 12, 0), End: paris(t, 10, 13, 0)})
}

func TestAnEndedSearchIsNotAnsweredFromTheLocalCopy(t *testing.T) {
	config := prepConfig(t, nil, nil)
	query := morningQuery(t)
	keepCopy(t, config, query)
	finder := finderOf(t, closedServer(t), config)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := finder.FindFreeSlots(cancelled, query)
	assertFailure(t, err, context.Canceled)

	expired, release := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer release()
	_, err = finder.FindFreeSlots(expired, query)
	assertFailure(t, err, context.DeadlineExceeded)
}

func TestAnUnreadableStateNeverShowsItsPathToAPeer(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{primaryCalendar: {body: `{"items":[]}`}})
	config := prepConfig(t, nil, nil)
	if err := os.WriteFile(instanceDir(config.Dir, config.Instance), nil, stateFileMode); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := finderOf(t, base, config).FindFreeSlots(t.Context(), morningQuery(t))
	assertFailure(t, err, calendarapi.ErrFreeSlotUnavailable)
}

func TestAnUnusableQueryReachesNoCalendar(t *testing.T) {
	base := calendarsServer(t, nil)
	query := morningQuery(t)
	query.Limit = 0
	if _, err := finderOf(t, base, prepConfig(t, nil, nil)).FindFreeSlots(t.Context(), query); !errors.Is(err, calendarapi.ErrFreeSlotLimit) {
		t.Fatalf("FindFreeSlots = %v, want ErrFreeSlotLimit", err)
	}
}

func TestACalendarThatDeclaresTheMailAskingItNeverCallsItBack(t *testing.T) {
	base := calendarsServer(t, map[string]calendarAnswer{primaryCalendar: timedEvent(paris(t, 10, 9, 0), paris(t, 10, 10, 0))})
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	declared, err := connectorWith(base).DeclaredPeers(config.Settings)
	if err != nil || !slices.Equal(declared, []contracts.ConnectorName{mustName(t, "gmail")}) {
		t.Fatalf("DeclaredPeers = %v, %v, want the mail instance", declared, err)
	}
	if _, err := finderOf(t, base, config).FindFreeSlots(t.Context(), morningQuery(t)); err != nil {
		t.Fatalf("FindFreeSlots: %v", err)
	}
	if len(peers.asked) != 0 {
		t.Fatalf("the search asked for the peers %v, want none", peers.asked)
	}
}
