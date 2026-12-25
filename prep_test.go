package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-mail/mailapi"
)

var errNoParticipant = errors.New("the search names no participant")

type mailPeer struct {
	queries []mailapi.MailSearchQuery
	found   []mailapi.MailMetadata
	err     error
}

func (m *mailPeer) SearchMailMetadata(_ context.Context, query mailapi.MailSearchQuery) ([]mailapi.MailMetadata, error) {
	m.queries = append(m.queries, query)
	if err := query.Validate(); err != nil {
		return nil, err
	}
	if len(query.Participants) == 0 {
		return nil, errNoParticipant
	}
	return m.found, m.err
}

type peerTable struct {
	peers map[string]any
	asked []string
}

func (t *peerTable) Peer(_ context.Context, name contracts.ConnectorName) (any, error) {
	t.asked = append(t.asked, name.String())
	value, held := t.peers[name.String()]
	if !held {
		return nil, &contracts.PeerAbsentError{Peer: name}
	}
	return value, nil
}

func mustName(t *testing.T, raw string) contracts.ConnectorName {
	t.Helper()
	name, err := contracts.ParseConnectorName(raw)
	if err != nil {
		t.Fatalf("ParseConnectorName(%q): %v", raw, err)
	}
	return name
}

func prepConfig(t *testing.T, settings map[string]string, peers contracts.PeerResolver) contracts.ConnectorConfig {
	t.Helper()
	return contracts.ConnectorConfig{Instance: mustName(t, "agenda"), Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: settings}, Peers: peers}
}

func TestPrepLeadIsThirtyMinutesUnlessTheOperatorSetsItWithinBounds(t *testing.T) {
	cases := map[string]struct {
		raw  string
		want time.Duration
		err  bool
	}{
		"default":      {raw: "", want: 30 * time.Minute},
		"chosen":       {raw: "45", want: 45 * time.Minute},
		"maximum":      {raw: "720", want: 720 * time.Minute},
		"zero":         {raw: "0", err: true},
		"too long":     {raw: "721", err: true},
		"not a number": {raw: "soon", err: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			config := prepConfig(t, map[string]string{settingPrepMinutes: tc.raw}, nil)
			got, err := prepLead(config)
			if tc.err {
				if !errors.Is(err, ErrPrepMinutes) {
					t.Fatalf("prepLead(%q) error = %v, want ErrPrepMinutes", tc.raw, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("prepLead(%q) = %v, %v, want %v", tc.raw, got, err, tc.want)
			}
		})
	}
}

func TestAMeetingIsPreparedOnlyInsideTheLeadWindow(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	lead := 30 * time.Minute
	cases := map[string]struct {
		start  time.Time
		allDay bool
		due    bool
	}{
		"in twenty minutes":   {start: now.Add(20 * time.Minute), due: true},
		"exactly at the lead": {start: now.Add(lead), due: true},
		"beyond the lead":     {start: now.Add(lead + time.Minute)},
		"already started":     {start: now.Add(-time.Minute)},
		"an all day event":    {start: now.Add(10 * time.Minute), allDay: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			event := calendarEvent{Title: "Point budget", Start: tc.start, AllDay: tc.allDay}
			if got := isPrepDue(event, now, lead); got != tc.due {
				t.Fatalf("isPrepDue = %v, want %v", got, tc.due)
			}
		})
	}
}

func TestNoDeclaredMailInstanceMeansNoCall(t *testing.T) {
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	config := prepConfig(t, nil, peers)
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	answer, err := linkedMails(context.Background(), config, event, []string{"ana@example.test"})
	if err != nil {
		t.Fatalf("linkedMails without a declared instance: %v", err)
	}
	if len(answer.mails) != 0 || len(answer.absent) != 0 || answer.searched || len(peers.asked) != 0 {
		t.Fatalf("linkedMails without a declared instance = %+v asking %v, want nothing", answer, peers.asked)
	}
}

func TestLinkedMailsAskTheDeclaredInstanceAndKeepOnlyRelatedMail(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	related := mailapi.MailMetadata{ID: "m1", Subject: "Re: Point budget", From: "ana@example.test", Recipients: []string{"op@example.test"}, Date: start.Add(-time.Hour)}
	unrelated := mailapi.MailMetadata{ID: "m2", Subject: "Point budget", From: "stranger@example.test", Recipients: []string{"op@example.test"}, Date: start.Add(-time.Hour)}
	gmail := &mailPeer{found: []mailapi.MailMetadata{related, unrelated}}
	peers := &peerTable{peers: map[string]any{"gmail": gmail}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	event := calendarEvent{Title: "Point budget", Start: start}
	answer, err := linkedMails(context.Background(), config, event, []string{"ana@example.test", "op@example.test"})
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(gmail.queries) != 1 || gmail.queries[0].Subject != "Point budget" || gmail.queries[0].Limit != mailapi.MaxMailSearchResults {
		t.Fatalf("queries = %+v, want one search on the title with the largest limit", gmail.queries)
	}
	if got := strings.Join(gmail.queries[0].Participants, " "); got != "ana@example.test op@example.test" {
		t.Fatalf("participants = %q, want the attendees of the meeting", got)
	}
	if len(answer.mails) != 1 || answer.mails[0].ID != "m1" {
		t.Fatalf("linked mails = %+v, want only m1", answer.mails)
	}
}

func TestAMeetingWithoutAttendeesSearchesNoMail(t *testing.T) {
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	answer, err := linkedMails(t.Context(), config, event, nil)
	if err != nil {
		t.Fatalf("linkedMails without attendees: %v", err)
	}
	if len(answer.mails) != 0 || answer.searched || len(peers.asked) != 0 {
		t.Fatalf("linkedMails without attendees = %+v asking %v, want no search", answer, peers.asked)
	}
}

func TestUnrelatedMailsNeverCrowdOutTheLinkedOnes(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	found := make([]mailapi.MailMetadata, 0, 2*maxLinkedMails+1)
	for index := range maxLinkedMails {
		found = append(found, mailapi.MailMetadata{
			ID: fmt.Sprintf("stranger%d", index), Subject: "Point budget", From: "stranger@example.test",
			Recipients: []string{"op@example.test"}, Date: start.Add(-time.Hour),
		})
	}
	for index := range maxLinkedMails + 1 {
		found = append(found, mailapi.MailMetadata{
			ID: fmt.Sprintf("linked%d", index), Subject: "Point budget", From: "ana@example.test",
			Recipients: []string{"op@example.test"}, Date: start.Add(-time.Duration(index+2) * time.Hour),
		})
	}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, &peerTable{peers: map[string]any{"gmail": &mailPeer{found: found}}})
	answer, err := linkedMails(t.Context(), config, calendarEvent{Title: "Point budget", Start: start}, []string{"ana@example.test", "op@example.test"})
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(answer.mails) != maxLinkedMails || answer.mails[0].ID != "linked0" || answer.mails[maxLinkedMails-1].ID != "linked9" {
		t.Fatalf("linked mails = %+v, want the %d most recent linked ones", answer.mails, maxLinkedMails)
	}
}

func TestTheSearchNamesABoundedNumberOfAttendees(t *testing.T) {
	gmail := &mailPeer{}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, &peerTable{peers: map[string]any{"gmail": gmail}})
	attendees := make([]string, 0, maxSearchedAttendees+1)
	for index := range maxSearchedAttendees + 1 {
		attendees = append(attendees, fmt.Sprintf("guest%d@example.test", index))
	}
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	if _, err := linkedMails(t.Context(), config, event, attendees); err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(gmail.queries) != 1 || !slices.Equal(gmail.queries[0].Participants, attendees[:maxSearchedAttendees]) {
		t.Fatalf("queries = %+v, want one search naming the first %d attendees", gmail.queries, maxSearchedAttendees)
	}
}

func TestAMailBetweenTheOperatorAndAnAttendeeIsCountedInTheNotice(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	meeting := timedMeeting("m1", "Point budget", meetingAt)
	meeting.Attendees = []json.RawMessage{
		json.RawMessage(`{"email":"op@example.test","self":true,"organizer":true,"responseStatus":"accepted"}`),
		json.RawMessage(`{"email":["unreadable"]}`),
		json.RawMessage(`{"email":"salle de réunion"}`),
		json.RawMessage(`{"responseStatus":"accepted"}`),
		json.RawMessage(`{"email":"ana@example.test","optional":true,"responseStatus":"needsAction"}`),
	}
	calendar.set(meeting)
	config.Settings.Settings = map[string]string{settingMailInstances: "gmail"}
	gmail := &mailPeer{found: []mailapi.MailMetadata{
		{ID: "m1", Subject: "Re: Point budget", From: "ana@example.test", Recipients: []string{"op@example.test"}, Date: meetingAt.Add(-time.Hour)},
	}}
	config.Peers = &peerTable{peers: map[string]any{"gmail": gmail}}

	notices := mustDue(t, prep, config)
	if len(notices) != 1 || notices[0].Params[placeholderMails] != 1 {
		t.Fatalf("notices = %+v, want one notice counting one mail", notices)
	}
	if got := strings.Join(gmail.queries[0].Participants, " "); got != "op@example.test ana@example.test" {
		t.Fatalf("participants = %q, want the attendees that have an address", got)
	}
}

func TestAnAbsentDeclaredInstanceIsReportedBesideTheResults(t *testing.T) {
	peers := &peerTable{peers: make(map[string]any)}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail-old"}, peers)
	answer, err := linkedMails(context.Background(), config, calendarEvent{Title: "Point", Start: time.Now().Add(time.Minute)}, []string{"ana@example.test"})
	if err != nil {
		t.Fatalf("an absent instance must not fail the preparation: %v", err)
	}
	if len(answer.absent) != 1 || answer.absent[0] != "gmail-old" {
		t.Fatalf("absent = %v, want [gmail-old]", answer.absent)
	}
}

func TestAnUnlistedInstanceIsNeverQueried(t *testing.T) {
	other := &mailPeer{}
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}, "autre": other}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	if _, err := linkedMails(context.Background(), config, calendarEvent{Title: "Point", Start: time.Now().Add(time.Minute)}, []string{"ana@example.test"}); err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(peers.asked) != 1 || peers.asked[0] != "gmail" || len(other.queries) != 0 {
		t.Fatalf("asked %v and searched the unlisted instance %d times, want only gmail", peers.asked, len(other.queries))
	}
}

func TestMailInstancesAreTheDeclaredPeers(t *testing.T) {
	names, err := declaredMailInstances(contracts.PluginConfig{Settings: map[string]string{settingMailInstances: "gmail, gmail-old,"}})
	if err != nil || len(names) != 2 || names[0].String() != "gmail" || names[1].String() != "gmail-old" {
		t.Fatalf("declared = %v (%v), want gmail and gmail-old", names, err)
	}
	if _, err := declaredMailInstances(contracts.PluginConfig{Settings: map[string]string{settingMailInstances: "Bad Name!"}}); err == nil {
		t.Fatal("an invalid instance name must be refused")
	}
}

func TestAnAbsentInstanceIsNotifiedOnceUntilItIsAcknowledged(t *testing.T) {
	config := prepConfig(t, nil, nil)
	ledger := prepLedgerDocument{}
	first := absentNotices(config, ledger, []string{"gmail-old", "gmail-old"})
	if len(first) != 1 || first[0].ID != absentPrefix+"gmail-old" || first[0].Key != keyMailAbsent {
		t.Fatalf("first notices = %+v, want one absence for gmail-old", first)
	}
	ledger.AbsentSeen = []string{"gmail-old"}
	if again := absentNotices(config, ledger, []string{"gmail-old"}); len(again) != 0 {
		t.Fatalf("notices after acknowledgement = %+v, want none", again)
	}
}

func TestAnAbsentInstanceIsNotifiedAgainWhenItIsAbsentAfterBeingFound(t *testing.T) {
	config := prepConfig(t, nil, nil)
	state := instanceDir(config.Dir, config.Instance)
	makeStateDir(t, state)
	var prep prepper
	absentRound := dueRound{searched: true, absent: []string{"gmail-old"}}
	presentRound := dueRound{searched: true}
	noticesFor := func(round dueRound) []contracts.OperatorNotice {
		t.Helper()
		ledger, err := prep.load(state)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		notices, err := prep.absenceNotices(state, config, ledger, round)
		if err != nil {
			t.Fatalf("absenceNotices: %v", err)
		}
		return notices
	}
	if got := noticesFor(absentRound); len(got) != 1 {
		t.Fatalf("first absence: %d notices, want 1", len(got))
	}
	if err := prep.acknowledge(context.Background(), config, nil, []string{absentPrefix + "gmail-old"}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if got := noticesFor(absentRound); len(got) != 0 {
		t.Fatalf("still absent after acknowledgement: %d notices, want 0", len(got))
	}
	if got := noticesFor(presentRound); len(got) != 0 {
		t.Fatalf("found again: %d notices, want 0", len(got))
	}
	if got := noticesFor(absentRound); len(got) != 1 {
		t.Fatalf("absent again after being found: %d notices, want 1", len(got))
	}
}

func TestPreparationIsNotRepostedOnceAcknowledged(t *testing.T) {
	config := prepConfig(t, nil, nil)
	makeStateDir(t, instanceDir(config.Dir, config.Instance))
	var prep prepper
	key := prepKey(calendarEvent{Calendar: "primary", ID: "e1", Start: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)})
	if err := prep.acknowledge(context.Background(), config, nil, []string{prepPrefix + key, absentPrefix + "gmail-old"}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	ledger, err := prep.load(instanceDir(config.Dir, config.Instance))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(ledger.Prepared) != 1 || ledger.Prepared[0] != key {
		t.Fatalf("prepared = %v, want [%s]", ledger.Prepared, key)
	}
	if len(ledger.AbsentSeen) != 1 || ledger.AbsentSeen[0] != "gmail-old" {
		t.Fatalf("absent seen = %v, want [gmail-old]", ledger.AbsentSeen)
	}
}

func TestPreparedEventsAreBoundedInTheLedger(t *testing.T) {
	var items []string
	for range maxPreparedEvents + 5 {
		items = appendBounded(items, "k", maxPreparedEvents)
	}
	if len(items) != maxPreparedEvents {
		t.Fatalf("ledger kept %d events, want %d", len(items), maxPreparedEvents)
	}
}

type fakeCalendar struct {
	mu     sync.Mutex
	events []googleEvent
	hits   int
}

func (f *fakeCalendar) ServeHTTP(writer http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits++
	raw, err := json.Marshal(eventsPage{Items: f.events})
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	if _, err := writer.Write(raw); err != nil {
		panic(err)
	}
}

func (f *fakeCalendar) set(events ...googleEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = events
}

func (f *fakeCalendar) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func timedMeeting(id, title string, start time.Time) googleEvent {
	return googleEvent{ID: id, Status: "confirmed", Summary: title, Transparency: "opaque", Start: googleTime{DateTime: start.Format(time.RFC3339)}, End: googleTime{DateTime: start.Add(time.Hour).Format(time.RFC3339)}}
}

type prepClock struct {
	now time.Time
}

func (c *prepClock) at() time.Time { return c.now }

func newPrepRig(t *testing.T, start time.Time) (*prepper, *fakeCalendar, *prepClock, contracts.ConnectorConfig) {
	t.Helper()
	calendar := &fakeCalendar{}
	server := httptest.NewServer(calendar)
	t.Cleanup(server.Close)
	clock := &prepClock{now: start}
	config := prepConfig(t, nil, nil)
	makeStateDir(t, instanceDir(config.Dir, config.Instance))
	return &prepper{base: server.URL, now: clock.at}, calendar, clock, config
}

func mustDue(t *testing.T, prep *prepper, config contracts.ConnectorConfig) []contracts.OperatorNotice {
	t.Helper()
	notices, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	return notices
}

func preparedKeys(notices []contracts.OperatorNotice) map[string]bool {
	keys := make(map[string]bool)
	for _, notice := range notices {
		if !notice.Withdraw {
			keys[notice.ID] = true
		}
	}
	return keys
}

func withdrawnIDs(notices []contracts.OperatorNotice) []string {
	var ids []string
	for _, notice := range notices {
		if notice.Withdraw {
			ids = append(ids, notice.ID)
		}
	}
	return ids
}

func TestAMovedMeetingWithdrawsItsNoticeAndAnnouncesTheNewStart(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt))

	first, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil || len(first) != 1 {
		t.Fatalf("first round = %+v, %v, want one notice", first, err)
	}
	oldID := first[0].ID
	if err = prep.acknowledge(t.Context(), config, nil, []string{oldID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}

	clock.now = now.Add(10 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt.Add(10*time.Minute)))
	second, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("second round: %v", err)
	}
	if ids := withdrawnIDs(second); len(ids) != 1 || ids[0] != oldID {
		t.Fatalf("withdrawn = %v, want [%s]", ids, oldID)
	}
	posted := preparedKeys(second)
	if len(posted) != 1 || posted[oldID] {
		t.Fatalf("posted = %v, want exactly the new start", posted)
	}
}

func TestACancelledMeetingWithdrawsItsNoticeAndNothingElse(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	calendar.set(timedMeeting("m1", "Point budget", now.Add(20*time.Minute)))
	first, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil || len(first) != 1 {
		t.Fatalf("first round = %+v, %v, want one notice", first, err)
	}
	if err = prep.acknowledge(t.Context(), config, nil, []string{first[0].ID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}

	clock.now = now.Add(10 * time.Minute)
	calendar.set()
	second, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("second round: %v", err)
	}
	if len(second) != 1 || !second[0].Withdraw || second[0].ID != first[0].ID {
		t.Fatalf("second round = %+v, want only the withdrawal of %s", second, first[0].ID)
	}

	if err = prep.acknowledge(t.Context(), config, nil, []string{second[0].ID}); err != nil {
		t.Fatalf("acknowledge withdrawal: %v", err)
	}
	clock.now = now.Add(15 * time.Minute)
	third, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil || len(third) != 0 {
		t.Fatalf("after the withdrawal was acknowledged = %+v, %v, want nothing", third, err)
	}
}

func TestAWithdrawalAcknowledgedAsAlreadyAbsentIsNotRepeatedAndAMeetingMovedBackIsAnnouncedAgain(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt))
	first := mustDue(t, prep, config)
	if err := prep.acknowledge(t.Context(), config, nil, []string{first[0].ID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	clock.now = now.Add(10 * time.Minute)
	calendar.set()
	withdrawal := mustDue(t, prep, config)
	if err := prep.acknowledge(t.Context(), config, nil, []string{withdrawal[0].ID}); err != nil {
		t.Fatalf("acknowledge withdrawal: %v", err)
	}
	clock.now = now.Add(21 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt.Add(5*time.Minute)))
	back, err := prep.due(t.Context(), config, tokenSecrets(t))
	if err != nil || len(withdrawnIDs(back)) != 0 || len(preparedKeys(back)) != 1 {
		t.Fatalf("meeting back at its start = %+v, %v, want one new announcement and no withdrawal", back, err)
	}
}

func linkCall(meeting, session string) contracts.OperationCall {
	return contracts.OperationCall{Values: map[string]string{paramMeeting: meeting, paramSession: session}}
}

func TestALinkedSessionIsListedInTheNoticeOfItsMeeting(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt))
	meeting := prepKey(calendarEvent{Calendar: "primary", ID: "m1", Start: meetingAt})
	account := &service{state: instanceDir(config.Dir, config.Instance)}
	if _, err := prep.link(t.Context(), account, linkCall(meeting, "revue")); err != nil {
		t.Fatalf("link: %v", err)
	}
	notices := mustDue(t, prep, config)
	if len(notices) != 1 || notices[0].Params[placeholderSessions] != "revue" {
		t.Fatalf("notices = %+v, want one notice listing the session revue", notices)
	}
}

func TestAMovedMeetingKeepsItsLinkedSessions(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt))
	first := mustDue(t, prep, config)
	meeting := prepKey(calendarEvent{Calendar: "primary", ID: "m1", Start: meetingAt})
	account := &service{state: instanceDir(config.Dir, config.Instance)}
	if _, err := prep.link(t.Context(), account, linkCall(meeting, "revue")); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := prep.acknowledge(t.Context(), config, nil, []string{first[0].ID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	clock.now = now.Add(10 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt.Add(10*time.Minute)))
	second := mustDue(t, prep, config)
	var announced []contracts.OperatorNotice
	for _, notice := range second {
		if !notice.Withdraw {
			announced = append(announced, notice)
		}
	}
	if len(announced) != 1 || announced[0].Params[placeholderSessions] != "revue" {
		t.Fatalf("notices after the move = %+v, want the new notice still listing the session revue", second)
	}
}

func TestUnlinkRemovesOnlyTheNamedSessionOfItsMeeting(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt), timedMeeting("m2", "Autre point", meetingAt.Add(time.Hour)))
	first := prepKey(calendarEvent{Calendar: "primary", ID: "m1", Start: meetingAt})
	other := prepKey(calendarEvent{Calendar: "primary", ID: "m2", Start: meetingAt.Add(time.Hour)})
	account := &service{state: instanceDir(config.Dir, config.Instance)}
	for _, meeting := range []string{first, other} {
		if _, err := prep.link(t.Context(), account, linkCall(meeting, "revue")); err != nil {
			t.Fatalf("link %s: %v", meeting, err)
		}
	}
	if _, err := prep.unlink(t.Context(), account, linkCall(first, "autre")); err != nil {
		t.Fatalf("unlink of a session that is not linked: %v", err)
	}
	if _, err := prep.unlink(t.Context(), account, linkCall(first, "revue")); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	ledger, err := prep.snapshot(account.state)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if got := ledger.sessionsOf(calendarEvent{Calendar: "primary", ID: "m1"}); len(got) != 0 {
		t.Fatalf("sessions of the unlinked meeting = %v, want none", got)
	}
	if got := ledger.sessionsOf(calendarEvent{Calendar: "primary", ID: "m2"}); len(got) != 1 || got[0] != "revue" {
		t.Fatalf("sessions of the other meeting = %v, want [revue]", got)
	}
}

func TestAnUnlinkedSessionIsNoLongerListedInTheNotice(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meetingAt := now.Add(20 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt))
	first := mustDue(t, prep, config)
	meeting := prepKey(calendarEvent{Calendar: "primary", ID: "m1", Start: meetingAt})
	account := &service{state: instanceDir(config.Dir, config.Instance)}
	if _, err := prep.link(t.Context(), account, linkCall(meeting, "revue")); err != nil {
		t.Fatalf("link: %v", err)
	}
	if _, err := prep.unlink(t.Context(), account, linkCall(meeting, "revue")); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if err := prep.acknowledge(t.Context(), config, nil, []string{first[0].ID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	clock.now = now.Add(10 * time.Minute)
	calendar.set(timedMeeting("m1", "Point budget", meetingAt.Add(10*time.Minute)))
	for _, notice := range mustDue(t, prep, config) {
		if notice.Withdraw {
			continue
		}
		if notice.Params[placeholderSessions] == "revue" {
			t.Fatalf("notice after unlink still lists the session revue: %+v", notice)
		}
	}
}

func TestLinkRefusesASessionNameThatIsEmptyOrMalformed(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, _, _, config := newPrepRig(t, now)
	account := &service{state: instanceDir(config.Dir, config.Instance)}
	meeting := prepKey(calendarEvent{Calendar: "primary", ID: "m1", Start: now.Add(time.Hour)})
	for _, session := range []string{"", "-revue", "revue session", "revue/x", strings.Repeat("a", 65)} {
		if _, err := prep.link(t.Context(), account, linkCall(meeting, session)); !errors.Is(err, ErrLinkSession) {
			t.Fatalf("link of the session %q: %v, want ErrLinkSession", session, err)
		}
	}
	if _, err := prep.link(t.Context(), account, linkCall(meeting, strings.Repeat("a", 64))); err != nil {
		t.Fatalf("link of a 64-character session name: %v", err)
	}
}

func TestGoogleIsCalledOncePerRefreshWindowOverAnHour(t *testing.T) {
	start := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, start)
	calendar.set(timedMeeting("m1", "Point budget", start.Add(45*time.Minute)))
	for minute := range 60 {
		clock.now = start.Add(time.Duration(minute) * time.Minute)
		if _, err := prep.due(t.Context(), config, tokenSecrets(t)); err != nil {
			t.Fatalf("due at minute %d: %v", minute, err)
		}
	}
	if got, want := calendar.count(), 6; got != want {
		t.Fatalf("Google was called %d times over an hour, want %d (one per %v)", got, want, prepRefresh)
	}
}
