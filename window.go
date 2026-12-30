package calendar

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Herrscherd/herrscher-contracts/connector"

	"github.com/Herrscherd/herrscher-calendar/calendarapi"
)

const (
	paramFrom    = "from"
	paramTo      = "to"
	paramZone    = "zone"
	paramMinutes = "minutes"
	defaultZone  = "UTC"
	maxWindow    = calendarapi.MaxFreeSlotWindow
	maxMinutes   = 24 * 60
)

var (
	// ErrWindowInvalid reports a window whose bounds are not RFC 3339 times or whose end is not after its start.
	ErrWindowInvalid = errors.New("the window needs two RFC 3339 times, the end after the start")
	// ErrWindowTooLong reports a window longer than the 31 days a call may read.
	ErrWindowTooLong = errors.New("the window is longer than 31 days")
	// ErrZoneUnknown reports a time zone name the host's time zone database does not know, or "Local", which names the server's own zone.
	ErrZoneUnknown = errors.New("the time zone is not a known IANA name")
	// ErrOccupationsCapped reports a free answer refused because the host listed too many of its occupations to tell which times are free.
	ErrOccupationsCapped = errors.New("the host lists too many occupations in this window to tell its free windows")
	// ErrMinutesInvalid reports a duration that is not a whole number of minutes between 1 and a day.
	ErrMinutesInvalid = errors.New("the minutes must be a whole number between 1 and 1440")
)

type window struct {
	from time.Time
	to   time.Time
	zone *time.Location
}

func readWindow(call connector.OperationCall) (window, error) {
	fromText, hasFrom := call.Value(paramFrom)
	toText, hasTo := call.Value(paramTo)
	if !hasFrom || !hasTo {
		return window{}, ErrWindowInvalid
	}
	from, err := time.Parse(time.RFC3339, fromText)
	if err != nil {
		return window{}, fmt.Errorf("%w: %w", ErrWindowInvalid, err)
	}
	until, err := time.Parse(time.RFC3339, toText)
	if err != nil {
		return window{}, fmt.Errorf("%w: %w", ErrWindowInvalid, err)
	}
	if !until.After(from) {
		return window{}, ErrWindowInvalid
	}
	if until.Sub(from) > maxWindow {
		return window{}, ErrWindowTooLong
	}
	zone, err := readZone(call)
	if err != nil {
		return window{}, err
	}
	return window{from: from, to: until, zone: zone}, nil
}

func readZone(call connector.OperationCall) (*time.Location, error) {
	name, given := call.Value(paramZone)
	if !given || name == "" {
		name = defaultZone
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrZoneUnknown, err)
	}
	if zone == time.Local {
		return nil, ErrZoneUnknown
	}
	return zone, nil
}

func readMinutes(call connector.OperationCall) (time.Duration, error) {
	raw, given := call.Value(paramMinutes)
	if !given {
		return 0, ErrMinutesInvalid
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes < 1 || minutes > maxMinutes {
		return 0, ErrMinutesInvalid
	}
	return time.Duration(minutes) * time.Minute, nil
}
