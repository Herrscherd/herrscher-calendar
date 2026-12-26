package calendarapi_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Herrscherd/herrscher-calendar/calendarapi"
)

func TestValidateReportsWhatMakesAQueryUnusable(t *testing.T) {
	t.Parallel()
	from := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tests := map[string]struct {
		change func(*calendarapi.FreeSlotQuery)
		want   error
	}{
		"complete query":        {change: func(*calendarapi.FreeSlotQuery) {}},
		"nothing busy":          {change: func(q *calendarapi.FreeSlotQuery) { q.Busy = nil }},
		"longest window":        {change: func(q *calendarapi.FreeSlotQuery) { q.To = q.From.Add(calendarapi.MaxFreeSlotWindow) }},
		"window without length": {change: func(q *calendarapi.FreeSlotQuery) { q.To = q.From }, want: calendarapi.ErrFreeSlotWindow},
		"window reversed":       {change: func(q *calendarapi.FreeSlotQuery) { q.To = q.From.Add(-time.Hour) }, want: calendarapi.ErrFreeSlotWindow},
		"window too long": {
			change: func(q *calendarapi.FreeSlotQuery) { q.To = q.From.Add(calendarapi.MaxFreeSlotWindow + time.Nanosecond) },
			want:   calendarapi.ErrFreeSlotWindowTooLong,
		},
		"no minimum":            {change: func(q *calendarapi.FreeSlotQuery) { q.Minimum = 0 }, want: calendarapi.ErrFreeSlotMinimum},
		"negative minimum":      {change: func(q *calendarapi.FreeSlotQuery) { q.Minimum = -time.Minute }, want: calendarapi.ErrFreeSlotMinimum},
		"shortest minimum":      {change: func(q *calendarapi.FreeSlotQuery) { q.Minimum = time.Nanosecond }},
		"one slot":              {change: func(q *calendarapi.FreeSlotQuery) { q.Limit = 1 }},
		"limit below one":       {change: func(q *calendarapi.FreeSlotQuery) { q.Limit = 0 }, want: calendarapi.ErrFreeSlotLimit},
		"limit above the bound": {change: func(q *calendarapi.FreeSlotQuery) { q.Limit = calendarapi.MaxFreeSlots + 1 }, want: calendarapi.ErrFreeSlotLimit},
		"busy reversed":         {change: func(q *calendarapi.FreeSlotQuery) { q.Busy[1].End = q.Busy[1].Start.Add(-time.Minute) }, want: calendarapi.ErrFreeSlotBusy},
		"busy without length":   {change: func(q *calendarapi.FreeSlotQuery) { q.Busy[1].End = q.Busy[1].Start }, want: calendarapi.ErrFreeSlotBusy},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			query := calendarapi.FreeSlotQuery{
				From:    from,
				To:      from.Add(time.Hour),
				Minimum: time.Minute,
				Busy:    []calendarapi.Period{{Start: from, End: from.Add(time.Minute)}, {Start: from, End: from.Add(time.Minute)}},
				Limit:   calendarapi.MaxFreeSlots,
			}
			test.change(&query)
			if err := query.Validate(); !errors.Is(err, test.want) {
				t.Errorf("Validate() = %v, want %v", err, test.want)
			}
		})
	}
}
