package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-mail/mailapi"
)

type mailPeer struct {
	queries  []mailapi.MailSearchQuery
	found    []mailapi.MailMetadata
	failures map[string]error
}

func (m *mailPeer) SearchMailMetadata(_ context.Context, query mailapi.MailSearchQuery) ([]mailapi.MailMetadata, error) {
	m.queries = append(m.queries, query)
	if err := query.Validate(); err != nil {
		return nil, err
	}
	return m.found, m.failures[query.Subject]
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

func TestNoDeclaredMailInstanceMeansNoCall(t *testing.T) {
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	config := prepConfig(t, nil, peers)
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	answer, err := linkedMails(context.Background(), config, event, mustAddresses(t, "ana@example.test"))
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
	forwarded := mailapi.MailMetadata{ID: "m3", Subject: "Point budget", From: "ana@example.test", Recipients: []string{"stranger@example.test"}, Date: start.Add(-time.Hour)}
	gmail := &mailPeer{found: []mailapi.MailMetadata{related, unrelated, forwarded}}
	peers := &peerTable{peers: map[string]any{"gmail": gmail}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	event := calendarEvent{Title: "Re: Point  Budget", Start: start}
	answer, err := linkedMails(context.Background(), config, event, mustAddresses(t, "ana@example.test", "op@example.test"))
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(gmail.queries) != 1 || gmail.queries[0].Subject != "point budget" || gmail.queries[0].Limit != mailapi.MaxMailSearchResults {
		t.Fatalf("queries = %+v, want one search on the normalized title with the largest limit", gmail.queries)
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

func TestAMeetingTitledWithReplyPrefixesOnlySearchesNoMail(t *testing.T) {
	peers := &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, peers)
	event := calendarEvent{Title: "Re: Fwd:", Start: time.Now().Add(10 * time.Minute)}
	answer, err := linkedMails(t.Context(), config, event, mustAddresses(t, "ana@example.test"))
	if err != nil {
		t.Fatalf("linkedMails without a subject: %v", err)
	}
	if answer.searched || len(peers.asked) != 0 {
		t.Fatalf("linkedMails without a subject = %+v asking %v, want no search", answer, peers.asked)
	}
}

func TestAnInstanceIsReadUpToTheLimitItWasAsked(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	found := make([]mailapi.MailMetadata, mailapi.MaxMailSearchResults+1)
	gmail := &mailPeer{found: found}
	query := mailapi.MailSearchQuery{Participants: []string{"ana@example.test"}, Subject: "point budget", From: start.Add(-time.Hour), To: start, Limit: mailapi.MaxMailSearchResults}
	peers := &peerTable{peers: map[string]any{testInstance: gmail}}
	read, err := searchMail(t.Context(), peers, prepConfig(t, nil, peers).Instance, query)
	if err != nil {
		t.Fatalf("searchMail: %v", err)
	}
	if len(read) != query.Limit {
		t.Fatalf("mails read = %d, want %d", len(read), query.Limit)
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
	answer, err := linkedMails(t.Context(), config, calendarEvent{Title: "Point budget", Start: start}, mustAddresses(t, "ana@example.test", "op@example.test"))
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(answer.mails) != maxLinkedMails || answer.mails[0].ID != "linked0" || answer.mails[maxLinkedMails-1].ID != "linked9" {
		t.Fatalf("linked mails = %+v, want the %d most recent linked ones", answer.mails, maxLinkedMails)
	}
}

func TestALinkedMailIsFoundBehindAFullAnswerFromAnotherInstance(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	strangers := make([]mailapi.MailMetadata, 0, mailapi.MaxMailSearchResults)
	for index := range mailapi.MaxMailSearchResults {
		strangers = append(strangers, mailapi.MailMetadata{
			ID: fmt.Sprintf("stranger%d", index), Subject: "Point budget", From: "stranger@example.test", Date: start.Add(-time.Hour),
		})
	}
	linked := mailapi.MailMetadata{ID: "linked", Subject: "Point budget", From: "ana@example.test", Date: start.Add(-2 * time.Hour)}
	peers := &peerTable{peers: map[string]any{
		"gmail": &mailPeer{found: strangers},
		"work":  &mailPeer{found: []mailapi.MailMetadata{linked}},
	}}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail,work"}, peers)
	answer, err := linkedMails(t.Context(), config, calendarEvent{Title: "Point budget", Start: start}, mustAddresses(t, "ana@example.test"))
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(answer.mails) != 1 || answer.mails[0].ID != linked.ID {
		t.Fatalf("linked mails = %+v, want the one held by the second instance", answer.mails)
	}
}

func TestMergedMailsAppearOnceNewestFirst(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	merged := mergeMails([][]mailapi.MailMetadata{
		{{ID: "a", Date: day}, {ID: "b", Date: day.Add(2 * time.Hour)}},
		{{ID: "b", Date: day.Add(2 * time.Hour)}, {ID: "d", Date: day.Add(time.Hour)}, {ID: "c", Date: day.Add(time.Hour)}},
	})
	ids := make([]string, 0, len(merged))
	for _, mail := range merged {
		ids = append(ids, mail.ID)
	}
	if got := strings.Join(ids, " "); got != "b c d a" {
		t.Fatalf("merged mails = %q, want each once, newest first", got)
	}
}

func TestTheSearchNamesAtMostFiftyAttendees(t *testing.T) {
	gmail := &mailPeer{}
	config := prepConfig(t, map[string]string{settingMailInstances: "gmail"}, &peerTable{peers: map[string]any{"gmail": gmail}})
	guests := make([]string, 0, 51)
	for index := range 51 {
		guests = append(guests, fmt.Sprintf("guest%d@example.test", index))
	}
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	if _, err := linkedMails(t.Context(), config, event, mustAddresses(t, guests...)); err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if len(gmail.queries) != 1 || !slices.Equal(gmail.queries[0].Participants, guests[:50]) {
		t.Fatalf("queries = %+v, want one search naming the first 50 attendees", gmail.queries)
	}
}

func TestAnAcknowledgedMeetingSearchesNoMailAgain(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meeting := timedMeeting("m1", "Point budget", now.Add(20*time.Minute))
	meeting.Attendees = []json.RawMessage{json.RawMessage(`{"email":"ana@example.test"}`)}
	calendar.set(meeting)
	config.Settings.Settings = map[string]string{settingMailInstances: "gmail"}
	gmail := &mailPeer{}
	config.Peers = &peerTable{peers: map[string]any{"gmail": gmail}}
	notices := mustDue(t, prep, config)
	if len(notices) != 1 || len(gmail.queries) != 1 {
		t.Fatalf("first round = %+v with %d searches, want one notice and one search", notices, len(gmail.queries))
	}
	if err := prep.acknowledge(t.Context(), config, nil, []string{notices[0].ID}); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	clock.now = now.Add(time.Minute)
	if again := mustDue(t, prep, config); len(again) != 0 || len(gmail.queries) != 1 {
		t.Fatalf("second round = %+v with %d searches, want no notice and no new search", again, len(gmail.queries))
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
		json.RawMessage(`{"email":"ana@x..test"}`),
		json.RawMessage(`{"email":"a(b)@example.test"}`),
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
	answer, err := linkedMails(context.Background(), config, calendarEvent{Title: "Point", Start: time.Now().Add(time.Minute)}, mustAddresses(t, "ana@example.test"))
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
	if _, err := linkedMails(context.Background(), config, calendarEvent{Title: "Point", Start: time.Now().Add(time.Minute)}, mustAddresses(t, "ana@example.test")); err != nil {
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
