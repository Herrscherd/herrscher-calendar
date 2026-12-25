package calendar

import (
	"fmt"
	"slices"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func mustAcknowledge(t *testing.T, prep *prepper, config contracts.ConnectorConfig, id string) {
	t.Helper()
	if err := prep.acknowledge(t.Context(), config, nil, []string{id}); err != nil {
		t.Fatalf("acknowledge %s: %v", id, err)
	}
}

func TestAnAnnouncementAcknowledgedTwiceIsNeitherRepeatedNorForgotten(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	calendar.set(timedMeeting("m1", "Point budget", now.Add(25*time.Minute)))
	first := mustDue(t, prep, config)
	if len(first) != 1 {
		t.Fatalf("first round = %+v, want one notice", first)
	}
	mustAcknowledge(t, prep, config, first[0].ID)
	mustAcknowledge(t, prep, config, first[0].ID)

	clock.now = now.Add(time.Minute)
	if again := mustDue(t, prep, config); len(again) != 0 {
		t.Fatalf("round after a repeated acknowledgement = %+v, want nothing", again)
	}
	clock.now = now.Add(11 * time.Minute)
	calendar.set()
	if ids := withdrawnIDs(mustDue(t, prep, config)); !slices.Equal(ids, []string{first[0].ID}) {
		t.Fatalf("withdrawn once cancelled = %v, want [%s]", ids, first[0].ID)
	}
}

func TestAMeetingBackBeforeItsWithdrawalIsAcknowledgedIsAnnouncedOnceItIs(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	meeting := timedMeeting("m1", "Point budget", now.Add(29*time.Minute))
	calendar.set(meeting)
	announced := mustDue(t, prep, config)
	if len(announced) != 1 {
		t.Fatalf("first round = %+v, want one notice", announced)
	}
	mustAcknowledge(t, prep, config, announced[0].ID)

	clock.now = now.Add(10 * time.Minute)
	calendar.set()
	if ids := withdrawnIDs(mustDue(t, prep, config)); !slices.Equal(ids, []string{announced[0].ID}) {
		t.Fatalf("withdrawn once cancelled = %v, want [%s]", ids, announced[0].ID)
	}
	clock.now = now.Add(20 * time.Minute)
	calendar.set(meeting)
	back := mustDue(t, prep, config)
	if ids := withdrawnIDs(back); !slices.Equal(ids, []string{announced[0].ID}) || len(back) != 1 {
		t.Fatalf("round before the withdrawal is acknowledged = %+v, want the withdrawal alone", back)
	}
	mustAcknowledge(t, prep, config, announced[0].ID)
	if again := mustDue(t, prep, config); len(again) != 1 || again[0].Withdraw || again[0].ID != announced[0].ID {
		t.Fatalf("round after the withdrawal is acknowledged = %+v, want the meeting announced again", again)
	}
}

func TestTheLedgerForgetsAMeetingOnlyOnceItHasStarted(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	key := func(id string, start time.Time) string {
		return prepKey(calendarEvent{Calendar: "primary", ID: id, Start: start})
	}
	var ledger prepLedgerDocument
	present := make(map[string]bool)
	var upcoming []string
	for index := range 600 {
		meeting := key(fmt.Sprintf("m%d", index), now.Add(time.Hour))
		upcoming = append(upcoming, meeting)
		present[meeting] = true
		ledger.acknowledgeMeeting(meeting)
	}
	started := key("started", now)
	present[started] = true
	ledger.acknowledgeMeeting(started)
	ledger.Withdrawing = []string{key("cancelled", now)}

	if !ledger.reconcile(now, present) {
		t.Fatal("dropping the started meetings left the ledger unsaved")
	}
	if !slices.Equal(ledger.Prepared, upcoming) || len(ledger.Withdrawing) != 0 {
		t.Fatalf("ledger = %d prepared, %v withdrawing, want the %d upcoming meetings alone", len(ledger.Prepared), ledger.Withdrawing, len(upcoming))
	}
	if ledger.reconcile(now, present) {
		t.Fatal("a round that changes nothing asks for a save")
	}
}
