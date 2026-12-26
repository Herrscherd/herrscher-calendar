package calendar

import (
	"errors"
	"fmt"
	"os"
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
	}
	started, unacknowledged := key("started", now), key("started-unacknowledged", now)
	present[started], present[unacknowledged] = true, true
	ledger.Prepared = append(slices.Clone(upcoming), started)
	ledger.Announcing = []string{unacknowledged}

	if !ledger.advance(now, present) {
		t.Fatal("dropping the started meetings left the ledger unsaved")
	}
	if !slices.Equal(ledger.Prepared, upcoming) || len(ledger.Announcing) != 0 || len(ledger.Withdrawing) != 0 {
		t.Fatalf("ledger = %d prepared, %v announcing, %v withdrawing, want the %d upcoming meetings alone", len(ledger.Prepared), ledger.Announcing, ledger.Withdrawing, len(upcoming))
	}
	if ledger.advance(now, present) {
		t.Fatal("a round that changes nothing asks for a save")
	}
}

func TestAWithdrawalAcknowledgedAgainDoesNotSilenceAMeetingThatComesBack(t *testing.T) {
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
	mustAcknowledge(t, prep, config, announced[0].ID)
	mustAcknowledge(t, prep, config, announced[0].ID)

	clock.now = now.Add(20 * time.Minute)
	calendar.set(meeting)
	if back := mustDue(t, prep, config); len(back) != 1 || back[0].Withdraw || back[0].ID != announced[0].ID {
		t.Fatalf("round once the meeting is back = %+v, want it announced again", back)
	}
}

func TestAMeetingCancelledBeforeItsAnnouncementIsAcknowledgedIsWithdrawnOnceItIs(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	calendar.set(timedMeeting("m1", "Point budget", now.Add(25*time.Minute)))
	announced := mustDue(t, prep, config)
	if len(announced) != 1 {
		t.Fatalf("first round = %+v, want one notice", announced)
	}
	clock.now = now.Add(10 * time.Minute)
	calendar.set()
	if early := mustDue(t, prep, config); len(early) != 0 {
		t.Fatalf("round before the acknowledgement = %+v, want nothing: the host may have posted no message", early)
	}
	mustAcknowledge(t, prep, config, announced[0].ID)
	if ids := withdrawnIDs(mustDue(t, prep, config)); !slices.Equal(ids, []string{announced[0].ID}) {
		t.Fatalf("withdrawn once acknowledged = %v, want [%s]", ids, announced[0].ID)
	}
}

func TestAWithdrawalIsReturnedUntilAcknowledgedEvenPastTheStart(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	calendar.set(timedMeeting("m1", "Point budget", now.Add(20*time.Minute)))
	announced := mustDue(t, prep, config)
	if len(announced) != 1 {
		t.Fatalf("first round = %+v, want one notice", announced)
	}
	mustAcknowledge(t, prep, config, announced[0].ID)
	calendar.set()
	for _, elapsed := range []time.Duration{10 * time.Minute, 30 * time.Minute} {
		clock.now = now.Add(elapsed)
		if ids := withdrawnIDs(mustDue(t, prep, config)); !slices.Equal(ids, []string{announced[0].ID}) {
			t.Fatalf("withdrawn after %v = %v, want [%s]", elapsed, ids, announced[0].ID)
		}
	}
	mustAcknowledge(t, prep, config, announced[0].ID)
	if after := mustDue(t, prep, config); len(after) != 0 {
		t.Fatalf("round after the withdrawal is acknowledged = %+v, want nothing", after)
	}
}

func TestAnAcknowledgementOfAMeetingNeverAnnouncedLeavesTheLedgerEmpty(t *testing.T) {
	config := prepConfig(t, nil, nil)
	state := instanceDir(config.Dir, config.Instance)
	makeStateDir(t, state)
	var prep prepper
	mustAcknowledge(t, &prep, config, prepPrefix+prepKey(calendarEvent{Calendar: "primary", ID: "unknown", Start: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}))
	ledger, err := prep.load(state)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(ledger.Announcing)+len(ledger.Prepared)+len(ledger.Withdrawing) != 0 {
		t.Fatalf("ledger = %+v, want no meeting", ledger)
	}
}

func TestAMeetingAnnouncedBeforeItsLedgerCanBeWrittenIsSettledOnceItCan(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	state := instanceDir(config.Dir, config.Instance)
	if err := os.RemoveAll(state); err != nil {
		t.Fatalf("remove the state directory: %v", err)
	}
	calendar.set(timedMeeting("m1", "Point budget", now.Add(25*time.Minute)))
	announced, err := prep.due(t.Context(), config, tokenSecrets(t))
	if !errors.Is(err, ErrNoStateDir) || len(announced) != 1 {
		t.Fatalf("round without a state directory = %+v, %v, want the notice and ErrNoStateDir", announced, err)
	}
	if err := prep.acknowledge(t.Context(), config, nil, []string{announced[0].ID}); !errors.Is(err, ErrNoStateDir) {
		t.Fatalf("acknowledge without a state directory = %v, want ErrNoStateDir", err)
	}

	makeStateDir(t, state)
	if again := mustDue(t, prep, config); len(again) != 1 || again[0].ID != announced[0].ID {
		t.Fatalf("round once the directory exists = %+v, want the same notice", again)
	}
	mustAcknowledge(t, prep, config, announced[0].ID)
	if after := mustDue(t, prep, config); len(after) != 0 {
		t.Fatalf("round after the acknowledgement = %+v, want nothing", after)
	}
}

func TestAMeetingCancelledBeforeItsLedgerCanBeWrittenIsWithdrawnOnceAcknowledged(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	state := instanceDir(config.Dir, config.Instance)
	if err := os.RemoveAll(state); err != nil {
		t.Fatalf("remove the state directory: %v", err)
	}
	calendar.set(timedMeeting("m1", "Point budget", now.Add(25*time.Minute)))
	announced, err := prep.due(t.Context(), config, tokenSecrets(t))
	if !errors.Is(err, ErrNoStateDir) || len(announced) != 1 {
		t.Fatalf("round without a state directory = %+v, %v, want the notice and ErrNoStateDir", announced, err)
	}

	calendar.set()
	prep.now = func() time.Time { return now.Add(prepRefresh) }
	if early, err := prep.due(t.Context(), config, tokenSecrets(t)); !errors.Is(err, ErrNoStateDir) || len(early) != 0 {
		t.Fatalf("round after the cancellation, still without a directory = %+v, %v, want ErrNoStateDir alone", early, err)
	}
	makeStateDir(t, state)
	mustAcknowledge(t, prep, config, announced[0].ID)
	withdrawn := mustDue(t, prep, config)
	if len(withdrawn) != 1 || withdrawn[0].ID != announced[0].ID || !withdrawn[0].Withdraw {
		t.Fatalf("round once the announcement is acknowledged = %+v, want the withdrawal of %s", withdrawn, announced[0].ID)
	}
	mustAcknowledge(t, prep, config, withdrawn[0].ID)
	if after := mustDue(t, prep, config); len(after) != 0 {
		t.Fatalf("round after the acknowledgement = %+v, want nothing", after)
	}
}

func TestAnAcknowledgementSettlesAnAnnouncementItsLedgerMissed(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	state := instanceDir(config.Dir, config.Instance)
	if err := os.RemoveAll(state); err != nil {
		t.Fatalf("remove the state directory: %v", err)
	}
	calendar.set(timedMeeting("m1", "Point budget", now.Add(25*time.Minute)))
	announced, err := prep.due(t.Context(), config, tokenSecrets(t))
	if !errors.Is(err, ErrNoStateDir) || len(announced) != 1 {
		t.Fatalf("round without a state directory = %+v, %v, want the notice and ErrNoStateDir", announced, err)
	}

	makeStateDir(t, state)
	mustAcknowledge(t, prep, config, announced[0].ID)
	if after := mustDue(t, prep, config); len(after) != 0 {
		t.Fatalf("round after the acknowledgement = %+v, want nothing", after)
	}
}
