package calendar

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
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

func TestFreeRefusesToAnswerWhenTheOccupationsAreCapped(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("the service was asked %s %s although the occupations are capped", request.Method, request.URL)
		reply(t, writer, `{"items":[]}`)
	})
	call := contracts.OperationCall{
		Values:            map[string]string{paramFrom: "2026-12-07T09:00:00Z", paramTo: "2026-12-07T11:00:00Z", paramMinutes: "15"},
		OccupationsCapped: true,
	}
	if _, err := freeSlots(&reminderLedger{})(context.Background(), service, call); !errors.Is(err, ErrOccupationsCapped) {
		t.Fatalf("findFree err = %v, want ErrOccupationsCapped", err)
	}
}

func TestCreateRefusesToWriteWhenTheOccupationsAreCapped(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("the service was asked %s %s although the occupations are capped", request.Method, request.URL)
		reply(t, writer, `{"items":[]}`)
	})
	call := contracts.OperationCall{
		Values:            map[string]string{paramFrom: "2026-12-07T09:00:00Z", paramTo: "2026-12-07T11:00:00Z", paramTitle: "Point"},
		OccupationsCapped: true,
	}
	if _, err := createEventCall(context.Background(), service, call); !errors.Is(err, ErrOccupationsCapped) {
		t.Fatalf("createEventCall err = %v, want ErrOccupationsCapped", err)
	}
}

func TestAScheduledRunTakesTheSameTimeForCreateAsForFree(t *testing.T) {
	win := window{from: clock(9, 0), to: clock(11, 0), zone: time.UTC}
	cases := map[string]struct {
		start time.Time
		taken bool
	}{
		"inside the window":      {start: clock(10, 0), taken: true},
		"on the first minute":    {start: clock(9, 0), taken: true},
		"on the last minute":     {start: clock(10, 59), taken: true},
		"just before the window": {start: clock(8, 59), taken: false},
		"exactly at the end":     {start: clock(11, 0), taken: false},
	}
	for name, tc := range cases {
		occupations := []contracts.Occupation{{Start: tc.start, Title: "tâche", Origin: contracts.OccupationOriginSchedule}}
		free := freeWindows(occupationIntervals(occupations), win, time.Minute)
		if taken := overlapsBusy(nil, occupations, win); taken != tc.taken {
			t.Errorf("%s: overlapsBusy = %v, want %v", name, taken, tc.taken)
		}
		wholeWindowFree := len(free) == 1 && free[0].start.Equal(win.from) && free[0].end.Equal(win.to)
		if wholeWindowFree == tc.taken {
			t.Errorf("%s: free = %v, taken = %v, want the same answer as overlapsBusy", name, free, tc.taken)
		}
	}
}

func TestCreateRefusesATimeAScheduledRunTakes(t *testing.T) {
	var posts atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPost {
			posts.Add(1)
		}
		reply(t, writer, `{"items":[]}`)
	})
	win := testWindow(t)
	occupations := []contracts.Occupation{{Start: win.from.Add(30 * time.Minute), Title: "tâche", Origin: contracts.OccupationOriginSchedule}}
	_, err := service.createEvent(context.Background(), primaryCalendar, "Point", win, occupations)
	if !errors.Is(err, ErrEventConflict) {
		t.Fatalf("err = %v, want ErrEventConflict", err)
	}
	if posts.Load() != 0 {
		t.Fatalf("a time a scheduled run takes was written %d times", posts.Load())
	}
}

func clock(hour, minute int) time.Time {
	return time.Date(2026, time.December, 7, hour, minute, 0, 0, time.UTC)
}
