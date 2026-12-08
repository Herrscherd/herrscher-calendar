package calendar

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const testCalendar = "primary"

func TestARemindedMomentIsKeptAndListedForItsAccount(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	at := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	added, err := ledger.add(account, testCalendar, "  call\x07 the bank  ", at)
	if err != nil {
		t.Fatalf("add = %v", err)
	}
	if added.Title != "call the bank" || !added.At.Equal(at) || added.ID == "" {
		t.Fatalf("add = %+v, want the cleaned title at the moment with an identifier", added)
	}
	listed, err := ledger.list(account)
	if err != nil || len(listed) != 1 || listed[0].ID != added.ID {
		t.Fatalf("list = %+v, %v, want the reminder just kept", listed, err)
	}
}

func TestARemindWithoutAStateDirIsRefused(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{exposed: []string{testCalendar}}
	if _, err := ledger.add(account, testCalendar, "call", time.Now()); !errors.Is(err, ErrNoStateDir) {
		t.Fatalf("add without a state dir = %v, want ErrNoStateDir", err)
	}
}

func TestARemindOnAHiddenCalendarIsRefused(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	if _, err := ledger.add(account, "secret", "call", time.Now()); !errors.Is(err, ErrCalendarHidden) {
		t.Fatalf("add on a hidden calendar = %v, want ErrCalendarHidden", err)
	}
}

func TestAReminderWithoutATitleIsRefused(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	if _, err := ledger.add(account, testCalendar, " \x01 ", time.Now()); !errors.Is(err, ErrTitleInvalid) {
		t.Fatalf("add with an empty title = %v, want ErrTitleInvalid", err)
	}
}

func TestARemindTimeThatIsNotRFC3339IsRefused(t *testing.T) {
	ledger := &reminderLedger{}
	call := contracts.OperationCall{
		Paths:  map[string]contracts.ScopedPath{paramCalendar: {}},
		Values: map[string]string{paramTitle: "call", paramAt: "tomorrow morning"},
	}
	if _, err := ledger.remember(context.Background(), &service{state: t.TempDir(), exposed: []string{testCalendar}}, call); !errors.Is(err, ErrRemindAt) {
		t.Fatalf("remember with a loose time = %v, want ErrRemindAt", err)
	}
}

func TestADueReminderIsReturnedUntilAcknowledged(t *testing.T) {
	ledger := &reminderLedger{}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	state := instanceDir(dir, config.Instance)
	makeStateDir(t, state)
	account := &service{state: state, exposed: []string{testCalendar}}
	due, err := ledger.add(account, testCalendar, "send the report", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	notices, err := ledger.due(context.Background(), config, nil)
	if err != nil || len(notices) != 1 {
		t.Fatalf("due = %+v, %v, want one notice", notices, err)
	}
	if notices[0].ID != due.ID || notices[0].Key != keyReminderDue || notices[0].Params["Title"] != "send the report" {
		t.Fatalf("notice = %+v, want the reminder identifier, the due key and the title", notices[0])
	}
	again, err := ledger.due(context.Background(), config, nil)
	if err != nil || len(again) != 1 {
		t.Fatalf("due before any acknowledgement = %+v, %v, want the notice again", again, err)
	}
	if err = ledger.acknowledge(context.Background(), config, nil, []string{due.ID}); err != nil {
		t.Fatal(err)
	}
	after, err := ledger.due(context.Background(), config, nil)
	if err != nil || len(after) != 0 {
		t.Fatalf("due after the acknowledgement = %+v, %v, want nothing to announce", after, err)
	}
	listed, err := ledger.list(account)
	if err != nil || len(listed) != 1 || listed[0].ID != due.ID || !listed[0].Fired {
		t.Fatalf("list after the acknowledgement = %+v, %v, want the reminder kept as fired", listed, err)
	}
}

func TestAnUnacknowledgedReminderSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	config := syncConfig(t, dir)
	state := instanceDir(dir, config.Instance)
	makeStateDir(t, state)
	account := &service{state: state, exposed: []string{testCalendar}}
	if _, err := (&reminderLedger{}).add(account, testCalendar, "call", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	restarted := &reminderLedger{}
	notices, err := restarted.due(context.Background(), config, nil)
	if err != nil || len(notices) != 1 {
		t.Fatalf("due after a restart = %+v, %v, want the unacknowledged reminder", notices, err)
	}
}

func TestAcknowledgingAnUnknownIdentifierChangesNothing(t *testing.T) {
	ledger := &reminderLedger{}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	state := instanceDir(dir, config.Instance)
	makeStateDir(t, state)
	account := &service{state: state, exposed: []string{testCalendar}}
	if _, err := ledger.add(account, testCalendar, "call", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := ledger.acknowledge(context.Background(), config, nil, []string{"unknown"}); err != nil {
		t.Fatal(err)
	}
	notices, err := ledger.due(context.Background(), config, nil)
	if err != nil || len(notices) != 1 {
		t.Fatalf("due = %+v, %v, want the reminder still pending", notices, err)
	}
}

func TestAFutureReminderIsNotAnnouncedYet(t *testing.T) {
	ledger := &reminderLedger{}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	state := instanceDir(dir, config.Instance)
	makeStateDir(t, state)
	account := &service{state: state, exposed: []string{testCalendar}}
	if _, err := ledger.add(account, testCalendar, "later", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	notices, err := ledger.due(context.Background(), config, nil)
	if err != nil || len(notices) != 0 {
		t.Fatalf("due before the time = %+v, %v, want nothing", notices, err)
	}
}

func TestOnlyRemindersInTheWindowAreEvents(t *testing.T) {
	ledger := &reminderLedger{}
	state := t.TempDir()
	account := &service{state: state, exposed: []string{testCalendar}}
	inside := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	if _, err := ledger.add(account, testCalendar, "inside", inside); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.add(account, testCalendar, "after", inside.AddDate(0, 0, 3)); err != nil {
		t.Fatal(err)
	}
	win := window{from: inside.Add(-time.Hour), to: inside.Add(time.Hour), zone: time.UTC}
	events, err := ledger.eventsWithin(state, win)
	if err != nil || len(events) != 1 {
		t.Fatalf("eventsWithin = %+v, %v, want the one reminder of the window", events, err)
	}
	if events[0].Title != "inside" || events[0].Calendar != testCalendar || events[0].Origin != originReminder || !events[0].Start.Equal(inside) {
		t.Fatalf("event = %+v, want the reminder as a reminder event", events[0])
	}
}

func TestARemovedReminderIsFoundOnlyByItsIdentifier(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	added, err := ledger.add(account, testCalendar, "call", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, unknownErr := ledger.remove(account, "unknown"); !errors.Is(unknownErr, ErrNotFound) {
		t.Fatalf("remove of an unknown identifier = %v, want ErrNotFound", unknownErr)
	}
	removed, err := ledger.remove(account, added.ID)
	if err != nil || removed.ID != added.ID {
		t.Fatalf("remove = %+v, %v, want the reminder removed", removed, err)
	}
	listed, err := ledger.list(account)
	if err != nil || len(listed) != 0 {
		t.Fatalf("list after removal = %+v, %v, want none", listed, err)
	}
}

func TestTheAccountKeepsAtMostTheMaximumNumberOfReminders(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	for range maxReminders {
		if _, err := ledger.add(account, testCalendar, "call", time.Now()); err != nil {
			t.Fatalf("add within the maximum = %v", err)
		}
	}
	if _, err := ledger.add(account, testCalendar, "one too many", time.Now()); !errors.Is(err, ErrRemindersFull) {
		t.Fatalf("add past the maximum = %v, want ErrRemindersFull", err)
	}
}

func TestAReminderBeforeTheWindowIsNotAnEvent(t *testing.T) {
	ledger := &reminderLedger{}
	state := t.TempDir()
	account := &service{state: state, exposed: []string{testCalendar}}
	at := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	if _, err := ledger.add(account, testCalendar, "call", at); err != nil {
		t.Fatal(err)
	}
	atStart, err := ledger.eventsWithin(state, window{from: at, to: at.Add(time.Hour)})
	if err != nil || len(atStart) != 1 {
		t.Fatalf("events from the reminder moment = %+v, %v, want the reminder", atStart, err)
	}
	afterStart, err := ledger.eventsWithin(state, window{from: at.Add(time.Minute), to: at.Add(time.Hour)})
	if err != nil || len(afterStart) != 0 {
		t.Fatalf("events from a later start = %+v, %v, want none", afterStart, err)
	}
}

func TestFreeSlotsKeepClearOfAReminderForOneMinute(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	dir := t.TempDir()
	account := unreachableAccount(t, dir)
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true}
	if err := writeSnapshot(account.state, snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	ledger := &reminderLedger{}
	at := now.Add(time.Hour)
	if _, err := ledger.add(account, testCalendar, "call", at); err != nil {
		t.Fatal(err)
	}
	call := windowCall(map[string]string{
		paramFrom:    now.Format(time.RFC3339),
		paramTo:      now.Add(3 * time.Hour).Format(time.RFC3339),
		paramZone:    "UTC",
		paramMinutes: "30",
	})
	output, err := freeSlots(ledger)(context.Background(), account, call)
	if err != nil {
		t.Fatalf("freeSlots: %v", err)
	}
	slots, ok := output.Data.([]freeSlot)
	if !ok || len(slots) != 2 {
		t.Fatalf("free slots = %+v, want the gap before the reminder and the gap after its minute", output.Data)
	}
	if !slots[0].End.Equal(at) || !slots[1].Start.Equal(at.Add(occupationBlock)) {
		t.Fatalf("free slots = %+v, want them to stop at the reminder and resume after one minute", slots)
	}
}

func TestACleanedTitleLosesInvisibleFormatCharacters(t *testing.T) {
	ledger := &reminderLedger{}
	account := &service{state: t.TempDir(), exposed: []string{testCalendar}}
	added, err := ledger.add(account, testCalendar, "a\u202Eb\u2066c", time.Now())
	if err != nil {
		t.Fatalf("add = %v", err)
	}
	if added.Title != "abc" {
		t.Fatalf("title = %q, want the bidi overrides dropped", added.Title)
	}
}

func TestARemindAfterItsStateDirIsRemovedIsRefusedWithoutRecreatingIt(t *testing.T) {
	ledger := &reminderLedger{}
	state := filepath.Join(t.TempDir(), "gone")
	account := &service{state: state, exposed: []string{testCalendar}}
	if _, err := ledger.add(account, testCalendar, "call", time.Now()); !errors.Is(err, ErrNoStateDir) {
		t.Fatalf("add after the state dir vanished = %v, want ErrNoStateDir", err)
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state dir stat = %v, want it not recreated", err)
	}
}

func makeStateDir(t *testing.T, state string) {
	t.Helper()
	if err := os.MkdirAll(state, stateDirMode); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedRenameLeavesNoTemporaryFile(t *testing.T) {
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(state, remindersName), stateDirMode); err != nil {
		t.Fatal(err)
	}
	if err := (&reminderLedger{}).save(state, nil); err == nil {
		t.Fatal("save over a directory = nil, want the rename error")
	}
	entries, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != remindersName {
		t.Fatalf("state directory holds %v after a failed rename, want only the blocking directory", entries)
	}
}

func TestRemindWaitsForAnInstanceBeingForgotten(t *testing.T) {
	ledger := &reminderLedger{}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	state := instanceDir(dir, config.Instance)
	makeStateDir(t, state)
	account := &service{state: state, exposed: []string{testCalendar}}
	entered := make(chan struct{})
	release := make(chan struct{})
	forgetting := ledger.guardForget(func(context.Context, contracts.ConnectorConfig) error {
		close(entered)
		<-release
		return nil
	})
	forgotten := make(chan error, 1)
	go func() { forgotten <- forgetting(context.Background(), config) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the forget never started")
	}
	added := make(chan error, 1)
	go func() {
		_, err := ledger.add(account, testCalendar, "call", time.Now().Add(time.Hour))
		added <- err
	}()
	select {
	case err := <-added:
		t.Fatalf("a reminder was added while the instance was being forgotten: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-forgotten; err != nil {
		t.Fatal(err)
	}
	if err := <-added; err != nil {
		t.Fatalf("add after the forget = %v, want no error", err)
	}
}
