package calendar

import (
	"testing"
	"time"
)

func TestEventsReadTheSnapshotOnlyWhenItCoversTheWindowFreshAndComplete(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name     string
		snap     snapshot
		window   window
		wantLive bool
	}{
		{
			name:   "fresh and covering",
			snap:   snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true},
			window: window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC},
		},
		{
			name:     "stale",
			snap:     snapshot{SyncedAt: now.Add(-staleAfter - time.Minute), From: now.Add(-staleAfter - time.Minute), To: now.Add(maxWindow), Complete: true},
			window:   window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC},
			wantLive: true,
		},
		{
			name:     "window beyond the synced range",
			snap:     snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true},
			window:   window{from: now, to: now.Add(maxWindow + time.Hour), zone: time.UTC},
			wantLive: true,
		},
		{
			name:     "truncated snapshot",
			snap:     snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: false},
			window:   window{from: now, to: now.Add(2 * time.Hour), zone: time.UTC},
			wantLive: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			calendarSync := eventsServer(t, 2, &requests)
			dir := t.TempDir()
			config := syncConfig(t, dir)
			if err := writeSnapshot(instanceDir(dir, config.Instance), tc.snap); err != nil {
				t.Fatalf("writeSnapshot: %v", err)
			}
			account, err := newAccountService(calendarSync.base, config, tokenSecrets(t))
			if err != nil {
				t.Fatalf("newAccountService: %v", err)
			}
			if _, err := account.eventsWithin(t.Context(), tc.window); err != nil {
				t.Fatalf("eventsWithin: %v", err)
			}
			if live := requests > 0; live != tc.wantLive {
				t.Fatalf("live read = %v, want %v", live, tc.wantLive)
			}
		})
	}
}

func TestEventsFromTheSnapshotAreConvertedToTheRequestedZone(t *testing.T) {
	now := time.Now()
	var requests int
	calendarSync := eventsServer(t, 0, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	start := now.Add(time.Hour).UTC()
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []calendarEvent{
		{ID: "inside", Start: start, End: start.Add(time.Hour)},
		{ID: "after", Start: now.Add(5 * time.Hour), End: now.Add(6 * time.Hour)},
	}}
	if err := writeSnapshot(instanceDir(dir, config.Instance), snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	account, err := newAccountService(calendarSync.base, config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	events, err := account.eventsWithin(t.Context(), window{from: now, to: now.Add(2 * time.Hour), zone: paris})
	if err != nil {
		t.Fatalf("eventsWithin: %v", err)
	}
	if requests != 0 {
		t.Fatalf("the covered window called the service %d times", requests)
	}
	if len(events) != 1 || events[0].ID != "inside" {
		t.Fatalf("events = %+v, want only the event overlapping the window", events)
	}
	if events[0].Start.Location() != paris || !events[0].Start.Equal(start) {
		t.Fatalf("start = %v, want the same instant in the requested zone", events[0].Start)
	}
}

func TestFreeReadsTheSnapshotWhenItCovers(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	var requests int
	calendarSync := eventsServer(t, 0, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	busyStart := now.Add(time.Hour)
	snap := snapshot{SyncedAt: now, From: now, To: now.Add(maxWindow), Complete: true, Events: []calendarEvent{
		{ID: "busy", Start: busyStart, End: busyStart.Add(time.Hour)},
	}}
	if err := writeSnapshot(instanceDir(dir, config.Instance), snap); err != nil {
		t.Fatalf("writeSnapshot: %v", err)
	}
	account, err := newAccountService(calendarSync.base, config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService: %v", err)
	}
	call := windowCall(map[string]string{
		paramFrom:    now.Format(time.RFC3339),
		paramTo:      now.Add(3 * time.Hour).Format(time.RFC3339),
		paramZone:    "UTC",
		paramMinutes: "30",
	})
	output, err := findFree(t.Context(), account, call)
	if err != nil {
		t.Fatalf("findFree: %v", err)
	}
	if requests != 0 {
		t.Fatalf("free called the service %d times on a covered window", requests)
	}
	slots, ok := output.Data.([]freeSlot)
	if !ok || len(slots) != 2 {
		t.Fatalf("free slots = %+v, want the two gaps around the busy hour", output.Data)
	}
}
