package calendar

import (
	"slices"
	"testing"
	"time"
)

func parisWindow(t *testing.T, from, to time.Time) window {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return window{from: from, to: to, zone: zone}
}

func paris(t *testing.T, day, hour, minute int) time.Time {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2027, time.March, day, hour, minute, 0, 0, zone)
}

func busyEvent(start, end time.Time) calendarEvent {
	return calendarEvent{Start: start, End: end}
}

func assertWindows(t *testing.T, got []interval, want [][2]time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d windows %v, want %d", len(got), got, len(want))
	}
	for index := range want {
		if !got[index].start.Equal(want[index][0]) || !got[index].end.Equal(want[index][1]) {
			t.Fatalf("window %d = [%s, %s], want [%s, %s]", index, got[index].start, got[index].end, want[index][0], want[index][1])
		}
	}
}

func TestFreeWindowsAroundPlainEvents(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 18, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 9, 0), paris(t, 28, 10, 0)),
		busyEvent(paris(t, 28, 12, 0), paris(t, 28, 13, 0)),
	}
	got := freeWindows(busyIntervals(events), win, 60*time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 8, 0), paris(t, 28, 9, 0)},
		{paris(t, 28, 10, 0), paris(t, 28, 12, 0)},
		{paris(t, 28, 13, 0), paris(t, 28, 18, 0)},
	})
}

func TestOverlappingAndNestedEventsCountOnce(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 18, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 9, 0), paris(t, 28, 11, 0)),
		busyEvent(paris(t, 28, 10, 0), paris(t, 28, 10, 30)),
		busyEvent(paris(t, 28, 10, 45), paris(t, 28, 12, 0)),
	}
	got := freeWindows(busyIntervals(events), win, 30*time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 8, 0), paris(t, 28, 9, 0)},
		{paris(t, 28, 12, 0), paris(t, 28, 18, 0)},
	})
}

func TestBackToBackEventsLeaveNoGap(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 12, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 9, 0), paris(t, 28, 10, 0)),
		busyEvent(paris(t, 28, 10, 0), paris(t, 28, 11, 0)),
	}
	got := freeWindows(busyIntervals(events), win, time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 8, 0), paris(t, 28, 9, 0)},
		{paris(t, 28, 11, 0), paris(t, 28, 12, 0)},
	})
}

func TestAGapExactlyTheMinimumIsKeptAndOneMinuteLessIsNot(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 12, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 9, 0), paris(t, 28, 9, 59)),
		busyEvent(paris(t, 28, 10, 59), paris(t, 28, 12, 0)),
	}
	got := freeWindows(busyIntervals(events), win, 60*time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 8, 0), paris(t, 28, 9, 0)},
		{paris(t, 28, 9, 59), paris(t, 28, 10, 59)},
	})
	got = freeWindows(busyIntervals(events), win, 61*time.Minute)
	assertWindows(t, got, nil)
}

func TestAnAllDayEventBlocksItsWholeLocalDay(t *testing.T) {
	win := parisWindow(t, paris(t, 27, 12, 0), paris(t, 29, 12, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 0, 0), paris(t, 29, 0, 0)),
	}
	got := freeWindows(busyIntervals(events), win, time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 27, 12, 0), paris(t, 28, 0, 0)},
		{paris(t, 29, 0, 0), paris(t, 29, 12, 0)},
	})
}

func TestTheDayOfTheClockChangeHasItsRealLength(t *testing.T) {
	win := parisWindow(t, paris(t, 27, 12, 0), paris(t, 29, 12, 0))
	got := freeWindows(nil, win, time.Minute)
	assertWindows(t, got, [][2]time.Time{{paris(t, 27, 12, 0), paris(t, 29, 12, 0)}})
	if length := got[0].duration(); length != 47*time.Hour {
		t.Fatalf("duration across the change = %v, want 47h0m0s", length)
	}
	dayLength := paris(t, 29, 0, 0).Sub(paris(t, 28, 0, 0))
	if dayLength != 23*time.Hour {
		t.Fatalf("the clock change day lasts %v, want 23h0m0s", dayLength)
	}
}

func TestCancelledAndTransparentEventsDoNotBlock(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 10, 0))
	cancelled := busyEvent(paris(t, 28, 8, 0), paris(t, 28, 9, 0))
	cancelled.Status = statusCancelled
	transparent := busyEvent(paris(t, 28, 9, 0), paris(t, 28, 10, 0))
	transparent.Transparency = transparencyTransparent
	opaque := busyEvent(paris(t, 28, 9, 0), paris(t, 28, 9, 30))
	opaque.Transparency = "opaque"
	got := freeWindows(busyIntervals([]calendarEvent{cancelled, transparent, opaque}), win, time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 8, 0), paris(t, 28, 9, 0)},
		{paris(t, 28, 9, 30), paris(t, 28, 10, 0)},
	})
}

func TestEventsOutsideOrCrossingTheWindowAreClipped(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 9, 0), paris(t, 28, 12, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 6, 0), paris(t, 28, 10, 0)),
		busyEvent(paris(t, 28, 11, 0), paris(t, 28, 15, 0)),
		busyEvent(paris(t, 27, 9, 0), paris(t, 27, 10, 0)),
		busyEvent(paris(t, 29, 9, 0), paris(t, 29, 10, 0)),
	}
	got := freeWindows(busyIntervals(events), win, time.Minute)
	assertWindows(t, got, [][2]time.Time{
		{paris(t, 28, 10, 0), paris(t, 28, 11, 0)},
	})
}

func TestAnEventThatEndsBeforeItStartsBlocksNothing(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 9, 0))
	events := []calendarEvent{busyEvent(paris(t, 28, 8, 30), paris(t, 28, 8, 0))}
	got := freeWindows(busyIntervals(events), win, time.Minute)
	assertWindows(t, got, [][2]time.Time{{paris(t, 28, 8, 0), paris(t, 28, 9, 0)}})
}

func TestAFullyBusyWindowHasNoFreeWindow(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 9, 0))
	events := []calendarEvent{busyEvent(paris(t, 28, 7, 0), paris(t, 28, 10, 0))}
	if got := freeWindows(busyIntervals(events), win, time.Minute); len(got) != 0 {
		t.Fatalf("free = %v, want none", got)
	}
}

func TestBusyIntervalsAreSortedBeforeTheScan(t *testing.T) {
	win := parisWindow(t, paris(t, 28, 8, 0), paris(t, 28, 12, 0))
	events := []calendarEvent{
		busyEvent(paris(t, 28, 10, 0), paris(t, 28, 11, 0)),
		busyEvent(paris(t, 28, 9, 0), paris(t, 28, 10, 0)),
	}
	got := freeWindows(busyIntervals(events), win, time.Minute)
	starts := make([]time.Time, 0, len(got))
	for _, free := range got {
		starts = append(starts, free.start)
	}
	if !slices.IsSortedFunc(starts, func(left, right time.Time) int { return left.Compare(right) }) || len(got) != 2 {
		t.Fatalf("free = %v", got)
	}
}
