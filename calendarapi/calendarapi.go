// Package calendarapi holds the types a peer needs to ask a calendar for free slots.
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
	// ErrFreeSlotAccess reports that the account refuses its calendars: the operator signs in again or restores the rights.
	ErrFreeSlotAccess = errors.New("the calendar account refuses to have its calendars read")
	// ErrFreeSlotUnavailable reports any other failure to read the calendars: the same search may succeed later.
	ErrFreeSlotUnavailable = errors.New("the calendars cannot be read for now")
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

// FreeSlots is the answer to a [FreeSlotQuery]: the earliest free periods in chronological order, dated in the location of From. Each one runs from one busy period to the next, clipped to the window, so it may be longer than the minimum.
type FreeSlots struct {
	Slots []Period
	// Partial is true when a calendar was refused or unreadable while another was read: a slot may be taken in the one left out.
	Partial bool
	// SyncedAt is zero when the calendars were read for this search, and otherwise the time of the earlier reading the answer comes from.
	SyncedAt time.Time
}

// FreeSlotFinder answers a [FreeSlotQuery] with periods only, never a title, a participant or a calendar name. It refuses a query that Validate refuses, with the same error. One calendar refused or unreadable while another is read makes the answer Partial, not an error. A failure of the whole search is [ErrFreeSlotAccess] for a refusal, the error of ctx when it ended, and [ErrFreeSlotUnavailable] for the rest: none names a calendar or a file.
type FreeSlotFinder interface {
	FindFreeSlots(ctx context.Context, query FreeSlotQuery) (FreeSlots, error)
}
