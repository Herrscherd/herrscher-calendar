package calendar

import (
	"slices"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const occupationBlock = time.Minute

type interval struct {
	start time.Time
	end   time.Time
}

func (i interval) duration() time.Duration { return i.end.Sub(i.start) }

func busyIntervals(events []calendarEvent) []interval {
	var busy []interval
	for index := range events {
		event := &events[index]
		if event.Status == statusCancelled || event.Declined || event.Transparency == transparencyTransparent {
			continue
		}
		if !event.End.After(event.Start) {
			continue
		}
		busy = append(busy, interval{start: event.Start, end: event.End})
	}
	return busy
}

func occupationIntervals(occupations []contracts.Occupation) []interval {
	busy := make([]interval, 0, len(occupations))
	for _, occupation := range occupations {
		busy = append(busy, interval{start: occupation.Start, end: occupation.Start.Add(occupationBlock)})
	}
	return busy
}

func (l *reminderLedger) freeWithin(state string, events []calendarEvent, held []interval, win window, minimum time.Duration) ([]interval, error) {
	remembered, err := l.eventsWithin(state, win)
	if err != nil {
		return nil, err
	}
	busy := slices.Concat(busyIntervals(events), busyIntervals(remembered), held)
	return freeWindows(busy, win, minimum), nil
}

func freeWindows(busy []interval, win window, minimum time.Duration) []interval {
	slices.SortFunc(busy, func(left, right interval) int {
		return left.start.Compare(right.start)
	})
	var free []interval
	cursor := win.from
	for _, period := range busy {
		if !period.start.Before(win.to) {
			break
		}
		if period.start.After(cursor) {
			free = appendIfAtLeast(free, interval{start: cursor, end: period.start}, minimum)
		}
		if period.end.After(cursor) {
			cursor = period.end
		}
	}
	if cursor.Before(win.to) {
		free = appendIfAtLeast(free, interval{start: cursor, end: win.to}, minimum)
	}
	return free
}

func appendIfAtLeast(free []interval, candidate interval, minimum time.Duration) []interval {
	if candidate.duration() >= minimum {
		return append(free, candidate)
	}
	return free
}
