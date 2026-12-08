package calendar

import (
	"context"
	"errors"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

type recordingBroker struct {
	calendar contracts.ConnectorName
	queries  []contracts.MailSearchQuery
	found    []contracts.MailMetadata
	err      error
}

func (b *recordingBroker) SearchPermittedMail(_ context.Context, calendar contracts.ConnectorName, query contracts.MailSearchQuery) ([]contracts.MailMetadata, error) {
	b.calendar = calendar
	b.queries = append(b.queries, query)
	return b.found, b.err
}

func mustName(t *testing.T, raw string) contracts.ConnectorName {
	t.Helper()
	name, err := contracts.ParseConnectorName(raw)
	if err != nil {
		t.Fatalf("ParseConnectorName(%q): %v", raw, err)
	}
	return name
}

func prepConfig(t *testing.T, settings map[string]string, mail contracts.MailMetadataBroker) contracts.ConnectorConfig {
	t.Helper()
	return contracts.ConnectorConfig{Instance: mustName(t, "agenda"), Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: settings}, Mail: mail}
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

func TestNoMailBrokerMeansNoSearch(t *testing.T) {
	config := prepConfig(t, nil, nil)
	event := calendarEvent{Title: "Point budget", Start: time.Now().Add(10 * time.Minute)}
	answer, err := linkedMails(context.Background(), config, event, []string{"ana@example.test"})
	if err != nil {
		t.Fatalf("linkedMails without a broker: %v", err)
	}
	if len(answer.mails) != 0 || len(answer.absent) != 0 {
		t.Fatalf("linkedMails without a broker = %+v, want nothing", answer)
	}
}

func TestLinkedMailsAskTheCalendarInstanceAndKeepOnlyRelatedMail(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	related := contracts.MailMetadata{ID: "m1", Subject: "Re: Point budget", From: "ana@example.test", Recipients: []string{"op@example.test"}, Date: start.Add(-time.Hour)}
	unrelated := contracts.MailMetadata{ID: "m2", Subject: "Point budget", From: "stranger@example.test", Recipients: []string{"op@example.test"}, Date: start.Add(-time.Hour)}
	broker := &recordingBroker{found: []contracts.MailMetadata{related, unrelated}}
	config := prepConfig(t, nil, broker)
	event := calendarEvent{Title: "Point budget", Start: start}
	attendees := []string{"ana@example.test", "op@example.test"}

	answer, err := linkedMails(context.Background(), config, event, attendees)
	if err != nil {
		t.Fatalf("linkedMails: %v", err)
	}
	if broker.calendar != config.Instance {
		t.Fatalf("searched on calendar %v, want %v", broker.calendar, config.Instance)
	}
	if len(broker.queries) != 1 || broker.queries[0].Subject != "Point budget" || broker.queries[0].Limit != maxLinkedMails {
		t.Fatalf("queries = %+v, want one search on the title with the linked mail limit", broker.queries)
	}
	if len(answer.mails) != 1 || answer.mails[0].ID != "m1" {
		t.Fatalf("linked mails = %+v, want only m1", answer.mails)
	}
}

func TestAnAbsentListedInstanceIsReportedBesideTheResults(t *testing.T) {
	absent := &contracts.PermittedMailAbsentError{Instance: mustName(t, "gmail-old")}
	broker := &recordingBroker{err: errors.Join(absent)}
	config := prepConfig(t, nil, broker)
	answer, err := linkedMails(context.Background(), config, calendarEvent{Title: "Point", Start: time.Now().Add(time.Minute)}, nil)
	if err != nil {
		t.Fatalf("an absent instance must not fail the preparation: %v", err)
	}
	if len(answer.absent) != 1 || answer.absent[0] != "gmail-old" {
		t.Fatalf("absent = %v, want [gmail-old]", answer.absent)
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
