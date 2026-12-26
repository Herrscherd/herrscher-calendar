// Package calendarapi holds the free slot types that a calendar connector offers its peers.
package calendarapi

import (
	"context"
	"errors"
	"time"
)

const (
	// MaxFreeSlots bounds how many free slots a search returns.
	MaxFreeSlots = 50
	// MaxFreeSlotWindow bounds the window a search covers.
	MaxFreeSlotWindow = 31 * 24 * time.Hour
)

var (
	// ErrFreeSlotWindow reports a search whose window does not end after it starts.
	ErrFreeSlotWindow = errors.New("a free slot search needs a window that ends after it starts")
	// ErrFreeSlotWindowTooLong reports a search whose window is longer than [MaxFreeSlotWindow].
	ErrFreeSlotWindowTooLong = errors.New("the window of a free slot search is too long")
	// ErrFreeSlotMinimum reports a search whose minimum duration is not positive.
	ErrFreeSlotMinimum = errors.New("a free slot search needs a positive minimum duration")
	// ErrFreeSlotLimit reports a search asking for no slot or more than [MaxFreeSlots].
	ErrFreeSlotLimit = errors.New("a free slot search asks for between 1 and the maximum number of slots")
	// ErrFreeSlotBusy reports a search given a busy period that does not end after it starts.
	ErrFreeSlotBusy = errors.New("a busy period of a free slot search ends after it starts")
)

// Period is a span of time, from Start included to End excluded.
type Period struct {
	Start time.Time
	End   time.Time
}

// FreeSlotQuery is a search for the periods of a window that last at least Minimum and overlap neither the calendars nor the Busy periods the caller already knows. The location of From is the time zone of the search: it bounds the all day events and dates the slots. A minimum longer than the window finds nothing, and Busy has no bound of its own.
type FreeSlotQuery struct {
	From    time.Time
	To      time.Time
	Minimum time.Duration
	Busy    []Period
	Limit   int
}

// Validate reports whether the query can be run.
func (q FreeSlotQuery) Validate() error {
	if !q.From.Before(q.To) {
		return ErrFreeSlotWindow
	}
	if q.To.Sub(q.From) > MaxFreeSlotWindow {
		return ErrFreeSlotWindowTooLong
	}
	if q.Minimum <= 0 {
		return ErrFreeSlotMinimum
	}
	if q.Limit < 1 || q.Limit > MaxFreeSlots {
		return ErrFreeSlotLimit
	}
	for _, busy := range q.Busy {
		if !busy.Start.Before(busy.End) {
			return ErrFreeSlotBusy
		}
	}
	return nil
}

// FreeSlots is the answer to a [FreeSlotQuery]: the earliest free periods in chronological order, dated in the location of From. Each one runs from one busy period to the next, clipped to the window, so it may be longer than the minimum. Partial is true when a calendar could not be read, so a slot may be taken in that calendar.
type FreeSlots struct {
	Slots   []Period
	Partial bool
}

// FreeSlotFinder answers a [FreeSlotQuery] with periods only, never a title, a participant or a calendar name. It refuses a query that Validate refuses, with the same error. A calendar connector offers it to its peers through the peer hook.
type FreeSlotFinder interface {
	FindFreeSlots(ctx context.Context, query FreeSlotQuery) (FreeSlots, error)
}
