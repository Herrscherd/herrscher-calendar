package calendar

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func allDayServer(t *testing.T, startDay, endDay string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, fmt.Sprintf(`{"items":[{"id":"holiday","summary":"holiday","start":{"date":%q},"end":{"date":%q}}]}`, startDay, endDay))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func sameEvents(left, right []calendarEvent) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		a, b := left[index], right[index]
		if a.Calendar != b.Calendar || a.ID != b.ID || a.Title != b.Title || a.AllDay != b.AllDay {
			return false
		}
		if !a.Start.Equal(b.Start) || !a.End.Equal(b.End) {
			return false
		}
		if a.Start.Location().String() != b.Start.Location().String() {
			return false
		}
	}
	return true
}

func TestAllDayEventsAgreeBetweenTheSnapshotAndTheLiveReadInEachZone(t *testing.T) {
	for _, name := range []string{"America/New_York", "Europe/Paris"} {
		t.Run(name, func(t *testing.T) {
			day := time.Now().AddDate(0, 0, 2).UTC()
			startDay := day.Format(allDayLayout)
			base := allDayServer(t, startDay, day.AddDate(0, 0, 1).Format(allDayLayout))
			dir := t.TempDir()
			config := syncConfig(t, dir)
			if err := (&syncer{base: base}).sync(t.Context(), config, tokenSecrets(t)); err != nil {
				t.Fatalf("sync = %v", err)
			}
			from := time.Now()
			win := window{from: from, to: from.Add(4 * 24 * time.Hour), zone: mustLocation(t, name)}
			assertSnapshotAgreesWithLive(t, base, config, dir, win, startDay)
		})
	}
}

func assertSnapshotAgreesWithLive(t *testing.T, base string, config contracts.ConnectorConfig, dir string, win window, startDay string) {
	t.Helper()
	snap, err := readSnapshotFile(instanceDir(dir, config.Instance))
	if err != nil {
		t.Fatalf("readSnapshotFile = %v", err)
	}
	stored, err := snap.within(win)
	if err != nil {
		t.Fatalf("snapshot within = %v", err)
	}
	account, err := newAccountService(base, config, tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService = %v", err)
	}
	live, err := account.eventsOfExposed(t.Context(), win)
	if err != nil {
		t.Fatalf("live = %v", err)
	}
	if !sameEvents(stored, live) {
		t.Fatalf("snapshot = %+v\nlive = %+v\nwant identical answers", stored, live)
	}
	want, err := time.ParseInLocation(allDayLayout, startDay, win.zone)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || !live[0].AllDay || !live[0].Start.Equal(want) {
		t.Fatalf("live = %+v, want one all day event starting at local midnight %v", live, want)
	}
}

func TestTheNewYorkSpringForwardDayIsAnAllDayEventOfTwentyThreeHours(t *testing.T) {
	zone := mustLocation(t, "America/New_York")
	win := window{from: time.Date(2027, 3, 13, 0, 0, 0, 0, zone), to: time.Date(2027, 3, 16, 0, 0, 0, 0, zone), zone: zone}
	base := allDayServer(t, "2027-03-14", "2027-03-15")
	account, err := newAccountService(base, syncConfig(t, t.TempDir()), tokenSecrets(t))
	if err != nil {
		t.Fatalf("newAccountService = %v", err)
	}
	live, err := account.eventsOfExposed(t.Context(), win)
	if err != nil {
		t.Fatalf("live = %v", err)
	}
	assertSpringForwardDay(t, live, zone)
	snap := snapshot{Complete: true, From: win.from, To: win.to, Events: []rawEvent{{
		Calendar: "holiday",
		Event: googleEvent{
			ID: "holiday", Summary: "holiday",
			Start: googleTime{Date: "2027-03-14"}, End: googleTime{Date: "2027-03-15"},
		},
	}}}
	stored, err := snap.within(win)
	if err != nil {
		t.Fatalf("snapshot within = %v", err)
	}
	assertSpringForwardDay(t, stored, zone)
}

func assertSpringForwardDay(t *testing.T, events []calendarEvent, zone *time.Location) {
	t.Helper()
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one all day event", events)
	}
	event := events[0]
	if !event.AllDay {
		t.Fatalf("event = %+v, want an all day event", event)
	}
	if want := time.Date(2027, 3, 14, 0, 0, 0, 0, zone); !event.Start.Equal(want) {
		t.Fatalf("start = %v, want local midnight %v", event.Start, want)
	}
	if got := event.End.Sub(event.Start); got != 23*time.Hour {
		t.Fatalf("duration = %v, want 23h on the spring forward day", got)
	}
}
