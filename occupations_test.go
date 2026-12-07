package calendar

import (
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func TestAnOccupationBlocksOneMinuteOfTheWindow(t *testing.T) {
	win := window{from: clock(9, 0), to: clock(11, 0), zone: time.UTC}
	occupations := []contracts.Occupation{{Start: clock(10, 0), Title: "tâche", Origin: contracts.OccupationOriginSchedule}}
	free := freeWindows(occupationIntervals(occupations), win, 5*time.Minute)
	want := []interval{{start: clock(9, 0), end: clock(10, 0)}, {start: clock(10, 1), end: clock(11, 0)}}
	if len(free) != len(want) {
		t.Fatalf("free = %v, want %v", free, want)
	}
	for index := range want {
		if !free[index].start.Equal(want[index].start) || !free[index].end.Equal(want[index].end) {
			t.Fatalf("free[%d] = %v, want %v", index, free[index], want[index])
		}
	}
}

func TestEventsTextNamesAScheduledRunAndTheCap(t *testing.T) {
	view := noticeView(`[{"title":"tâche","start":"2026-12-07T10:00:00Z","origin":"schedule"}]`, `{"occupations_capped":true}`)
	text, err := eventsText(view)
	if err != nil {
		t.Fatalf("eventsText = %v", err)
	}
	want := "calendar.events.occupations_capped\n2026-12-07T10:00:00Z  tâche  calendar.origin.schedule"
	if text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
}

func TestCreateTextSaysWhetherTheEventWasKept(t *testing.T) {
	cases := map[string]string{
		`{"event":{"title":"Point","start":"2026-12-07T10:00:00Z"},"kept":true}`:  "calendar.create.kept",
		`{"event":{"title":"Point","start":"2026-12-07T10:00:00Z"},"kept":false}`: "calendar.create.created",
	}
	for data, want := range cases {
		text, err := createText(noticeView(data, ``))
		if err != nil {
			t.Fatalf("createText(%s) = %v", data, err)
		}
		if text != want {
			t.Errorf("createText(%s) = %q, want %q", data, text, want)
		}
	}
}

func clock(hour, minute int) time.Time {
	return time.Date(2026, time.December, 7, hour, minute, 0, 0, time.UTC)
}
