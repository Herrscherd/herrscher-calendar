package calendar

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func closedServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	return server.URL
}

func unreachableAccount(t *testing.T, dir string) *service {
	t.Helper()
	account, err := newAccountService(closedServer(t), syncConfig(t, dir), tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	return account
}

func rawAt(id string, start, end time.Time) rawEvent {
	return rawEvent{Calendar: primaryCalendar, Event: googleEvent{
		ID:      id,
		Summary: id,
		Start:   googleTime{DateTime: start.Format(time.RFC3339Nano)},
		End:     googleTime{DateTime: end.Format(time.RFC3339Nano)},
	}}
}

func TestEventsAreReadLiveEvenWithAFreshCoveringSnapshot(t *testing.T) {
	now := time.Now()
	var requests int
	calendarSync := eventsServer(t, 2, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []rawEvent{rawAt("stored", now.Add(time.Hour), now.Add(2*time.Hour))}}
	if err := writeSnapshot(instanceDir(dir, config.Instance), snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	account, err := newAccountService(calendarSync.base, config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	reading, err := account.eventsWithin(t.Context(), window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC})
	if err != nil {
		t.Fatalf("eventsWithin: %v", err)
	}
	if requests == 0 || reading.cached {
		t.Fatalf("live calls = %d, cached = %v: a reachable service is read live, not from the snapshot", requests, reading.cached)
	}
}

func TestEventsFallBackToTheSnapshotOnlyWhenGoogleIsUnreachable(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	account := unreachableAccount(t, dir)
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []rawEvent{rawAt("stored", now.Add(time.Hour), now.Add(2*time.Hour))}}
	if err := writeSnapshot(account.state, snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	reading, err := account.eventsWithin(t.Context(), window{from: now, to: now.Add(3 * time.Hour), zone: time.UTC})
	if err != nil {
		t.Fatalf("eventsWithin: %v", err)
	}
	if !reading.cached || len(reading.events) != 1 || reading.events[0].ID != "stored" {
		t.Fatalf("reading = %+v, want the stored event from the snapshot", reading)
	}
	if !reading.syncedAt.Equal(now) {
		t.Fatalf("syncedAt = %v, want %v", reading.syncedAt, now)
	}
}

func TestTheFallbackRefusesASnapshotThatDoesNotCoverTheAnswer(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		snap snapshot
		win  window
	}{
		{
			name: "stale",
			snap: snapshot{SyncedAt: now.Add(-staleAfter - time.Minute), From: now.Add(-staleAfter - time.Minute), To: now.Add(maxWindow), Complete: true},
			win:  window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC},
		},
		{
			name: "window beyond the synced range",
			snap: snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true},
			win:  window{from: now, to: now.Add(maxWindow + time.Hour), zone: time.UTC},
		},
		{
			name: "incomplete snapshot",
			snap: snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: false},
			win:  window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			account := unreachableAccount(t, dir)
			if err := writeSnapshot(account.state, tc.snap); err != nil {
				t.Fatalf("writeSnapshot: %v", err)
			}
			if _, err := account.eventsWithin(t.Context(), tc.win); !errors.Is(err, ErrServiceUnreachable) {
				t.Fatalf("eventsWithin = %v, want ErrServiceUnreachable: the snapshot must not answer", err)
			}
		})
	}
}

func TestTheSnapshotIsConvertedToTheRequestedZone(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	account := unreachableAccount(t, dir)
	start := now.Add(time.Hour).UTC()
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []rawEvent{
		rawAt("inside", start, start.Add(time.Hour)),
		rawAt("after", now.Add(5*time.Hour), now.Add(6*time.Hour)),
	}}
	if err := writeSnapshot(account.state, snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	paris := mustLocation(t, "Europe/Paris")
	reading, err := account.eventsWithin(t.Context(), window{from: now, to: now.Add(2 * time.Hour), zone: paris})
	if err != nil {
		t.Fatalf("eventsWithin: %v", err)
	}
	if len(reading.events) != 1 || reading.events[0].ID != "inside" {
		t.Fatalf("events = %+v, want only the event overlapping the window", reading.events)
	}
	if reading.events[0].Start.Location() != paris || !reading.events[0].Start.Equal(start) {
		t.Fatalf("start = %v, want the same instant in the requested zone", reading.events[0].Start)
	}
}

func TestFreeFallsBackToTheSnapshotAndStatesItsAge(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	dir := t.TempDir()
	account := unreachableAccount(t, dir)
	busyStart := now.Add(time.Hour)
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []rawEvent{
		rawAt("busy", busyStart, busyStart.Add(time.Hour)),
	}}
	if err := writeSnapshot(account.state, snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	call := windowCall(map[string]string{
		paramFrom:    now.Format(time.RFC3339),
		paramTo:      now.Add(3 * time.Hour).Format(time.RFC3339),
		paramZone:    "UTC",
		paramMinutes: "30",
	})
	output, err := freeSlots(&reminderLedger{})(t.Context(), account, call)
	if err != nil {
		t.Fatalf("findFree: %v", err)
	}
	slots, ok := output.Data.([]freeSlot)
	if !ok || len(slots) != 2 {
		t.Fatalf("free slots = %+v, want the two gaps around the busy hour", output.Data)
	}
	meta, ok := output.Meta.(readMeta)
	if !ok || meta.Source != sourceSnapshot || !meta.SyncedAt.Equal(now) {
		t.Fatalf("meta = %+v, want the snapshot source and its sync time", output.Meta)
	}
}

func TestAnswerReadLiveHasNoSnapshotMeta(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, 0, &requests)
	account, err := newAccountService(calendarSync.base, syncConfig(t, t.TempDir()), tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	output, err := freeSlots(&reminderLedger{})(t.Context(), account, windowCall(map[string]string{
		paramFrom:    time.Now().Format(time.RFC3339),
		paramTo:      time.Now().Add(time.Hour).Format(time.RFC3339),
		paramMinutes: "30",
	}))
	if err != nil {
		t.Fatalf("findFree: %v", err)
	}
	if output.Meta != nil {
		t.Fatalf("live answer carries meta %+v, want none", output.Meta)
	}
}

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%s): %v", name, err)
	}
	return zone
}
