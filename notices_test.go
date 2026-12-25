package calendar

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

var errMailDown = errors.New("the mail instance does not answer")

func meetingWithAna(id, title string, start time.Time) googleEvent {
	meeting := timedMeeting(id, title, start)
	meeting.Attendees = []json.RawMessage{json.RawMessage(`{"email":"ana@example.test"}`)}
	return meeting
}

func noticeIDs(notices []contracts.OperatorNotice) []string {
	ids := make([]string, 0, len(notices))
	for _, notice := range notices {
		ids = append(ids, notice.ID)
	}
	return ids
}

func TestAFailedMailSearchHoldsBackOnlyItsOwnMeeting(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, clock, config := newPrepRig(t, now)
	config.Settings.Settings = map[string]string{settingMailInstances: "gmail"}
	gmail := &mailPeer{}
	config.Peers = &peerTable{peers: map[string]any{"gmail": gmail}}
	cancelledAt := now.Add(25 * time.Minute)
	calendar.set(timedMeeting("cancelled", "Point annulé", cancelledAt))
	announced := mustDue(t, prep, config)
	if len(announced) != 1 {
		t.Fatalf("first round = %+v, want the meeting announced", announced)
	}
	if err := prep.acknowledge(t.Context(), config, nil, noticeIDs(announced)); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}

	clock.now = now.Add(prepRefresh)
	startsAt := now.Add(30 * time.Minute)
	calendar.set(meetingWithAna("failing", "Recherche en panne", startsAt), meetingWithAna("ready", "Point budget", startsAt))
	gmail.failures = map[string]error{"Recherche en panne": errMailDown}
	notices, err := prep.due(t.Context(), config, tokenSecrets(t))
	if !errors.Is(err, errMailDown) {
		t.Fatalf("err = %v, want the failed search reported", err)
	}
	want := []string{
		announced[0].ID,
		prepPrefix + prepKey(calendarEvent{Calendar: primaryCalendar, ID: "ready", Start: startsAt}),
	}
	if got := noticeIDs(notices); !slices.Equal(got, want) || !notices[0].Withdraw || notices[1].Withdraw {
		t.Fatalf("notices = %+v, want the withdrawal then the meeting whose search answered", notices)
	}
	if acknowledgeErr := prep.acknowledge(t.Context(), config, nil, noticeIDs(notices)); acknowledgeErr != nil {
		t.Fatalf("acknowledge: %v", acknowledgeErr)
	}

	gmail.failures = nil
	late := mustDue(t, prep, config)
	if got := noticeIDs(late); len(got) != 1 || got[0] != prepPrefix+prepKey(calendarEvent{Calendar: primaryCalendar, ID: "failing", Start: startsAt}) {
		t.Fatalf("notices once the search answers = %+v, want only the meeting held back", late)
	}
}

func TestAFailureOfOneSourceKeepsTheNoticesOfTheOther(t *testing.T) {
	now := time.Now()
	prep, calendar, _, config := newPrepRig(t, now)
	calendar.set(timedMeeting("m1", "Point budget", now.Add(20*time.Minute)))
	config.Settings.Settings = map[string]string{settingCalendars: testCalendar}
	reminders := &reminderLedger{}
	state := instanceDir(config.Dir, config.Instance)
	kept, err := reminders.add(&service{state: state, exposed: []string{testCalendar}}, testCalendar, "send the report", now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	notify := notifyBoth(reminders, prep)

	both, err := notify(t.Context(), config, tokenSecrets(t))
	if err != nil || len(both) != 2 || both[0].ID != kept.ID {
		t.Fatalf("notices = %+v, %v, want the reminder then the meeting", both, err)
	}

	withoutPrep := notifyBoth(reminders, &prepper{base: "http://127.0.0.1:0", now: prep.now})
	alone, err := withoutPrep(t.Context(), config, tokenSecrets(t))
	if err == nil || len(alone) != 1 || alone[0].ID != kept.ID {
		t.Fatalf("notices without a calendar = %+v, %v, want the reminder and the failure", alone, err)
	}

	if writeErr := os.WriteFile(filepath.Join(state, remindersName), []byte("{"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	prepared, err := notify(t.Context(), config, tokenSecrets(t))
	if err == nil || len(prepared) != 1 || prepared[0].ID != both[1].ID {
		t.Fatalf("notices with an unreadable reminder file = %+v, %v, want the meeting and the failure", prepared, err)
	}
}

func TestAnUnreadableAttendeeDoesNotHideTheMeeting(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	prep, calendar, _, config := newPrepRig(t, now)
	meeting := timedMeeting("m1", "Point budget", now.Add(20*time.Minute))
	meeting.Attendees = []json.RawMessage{json.RawMessage(`{"email":["unreadable"]}`), json.RawMessage(`{"email":"ana@example.test"}`)}
	calendar.set(meeting)
	config.Settings.Settings = map[string]string{settingMailInstances: "gmail"}
	config.Peers = &peerTable{peers: map[string]any{"gmail": &mailPeer{}}}
	if notices := mustDue(t, prep, config); len(notices) != 1 {
		t.Fatalf("notices = %+v, want the meeting announced", notices)
	}
}
