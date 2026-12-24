package calendar

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"strconv"
	"time"
)

const (
	seriesLookahead   = 30 * 24 * time.Hour
	easternmostOffset = 14 * time.Hour
	dayEndSpread      = easternmostOffset - westernmostOffset
)

type seriesReading struct {
	next      calendarEvent
	found     bool
	until     time.Time
	conflicts []calendarEvent
}

func instancesPath(calendar, eventID string) string {
	return calendarEventsPath(calendar) + "/" + url.PathEscape(eventID) + "/instances"
}

func (s *service) collectPages(ctx context.Context, endpoint string, query url.Values, visit func([]googleEvent) bool) error {
	token := ""
	for range maxPages {
		var page eventsPage
		pageQuery := maps.Clone(query)
		if token != "" {
			pageQuery.Set("pageToken", token)
		}
		if err := s.get(ctx, endpoint, pageQuery, &page); err != nil {
			return err
		}
		if visit(page.Items) || page.NextPageToken == "" {
			return nil
		}
		token = page.NextPageToken
	}
	return ErrTooManyPages
}

func convertLive(calendar string, raws []googleEvent, zone *time.Location) ([]calendarEvent, error) {
	live := []calendarEvent{}
	for index := range raws {
		if isCancelled(raws[index]) {
			continue
		}
		event, err := convertEvent(rawEvent{Calendar: calendar, Event: raws[index]}, zone)
		if err != nil {
			return nil, err
		}
		live = append(live, event)
	}
	return live, nil
}

func (s *service) nextOccurrence(ctx context.Context, calendar, eventID string, now time.Time, dayEnd, zone *time.Location) (calendarEvent, bool, error) {
	query := url.Values{
		paramTimeMin:    {now.Add(-dayEndSpread).Format(time.RFC3339)},
		paramMaxResults: {strconv.Itoa(pageSize)},
	}
	var next calendarEvent
	var found bool
	var convertErr error
	err := s.collectPages(ctx, instancesPath(calendar, eventID), query, func(items []googleEvent) bool {
		next, found, convertErr = firstUnfinished(calendar, items, now, dayEnd, zone)
		return found || convertErr != nil
	})
	if failure := errors.Join(err, convertErr); failure != nil {
		return calendarEvent{}, false, failure
	}
	return next, found, nil
}

func firstUnfinished(calendar string, raws []googleEvent, now time.Time, dayEnd, zone *time.Location) (calendarEvent, bool, error) {
	for index := range raws {
		if isCancelled(raws[index]) {
			continue
		}
		over, err := isOver(raws[index], now, dayEnd)
		if err != nil {
			return calendarEvent{}, false, err
		}
		if !over {
			event, err := convertEvent(rawEvent{Calendar: calendar, Event: raws[index]}, zone)
			return event, err == nil, err
		}
	}
	return calendarEvent{}, false, nil
}

func isOver(event googleEvent, now time.Time, dayEnd *time.Location) (bool, error) {
	end, _, err := eventInstant(event.End, dayEnd)
	if err != nil {
		return false, err
	}
	return !end.After(now), nil
}

func (s *service) shownOccurrence(ctx context.Context, calendar, eventID string, now time.Time, zone *time.Location) (calendarEvent, bool, error) {
	next, found, err := s.nextOccurrence(ctx, calendar, eventID, now, zone, zone)
	if err != nil || found {
		return next, found, err
	}
	return s.nextOccurrence(ctx, calendar, eventID, now, westernmostZone(), zone)
}

func (s *service) instancesBetween(ctx context.Context, calendar, eventID string, win window) ([]calendarEvent, error) {
	query := url.Values{
		paramTimeMin:    {win.from.Format(time.RFC3339)},
		paramTimeMax:    {win.to.Format(time.RFC3339)},
		paramMaxResults: {strconv.Itoa(pageSize)},
	}
	var raws []googleEvent
	err := s.collectPages(ctx, instancesPath(calendar, eventID), query, func(items []googleEvent) bool {
		raws = append(raws, items...)
		return false
	})
	if err != nil {
		return nil, err
	}
	return convertLive(calendar, raws, win.zone)
}

func (s *service) readSeries(ctx context.Context, calendar string, master googleEvent, now time.Time, zone *time.Location) (seriesReading, error) {
	next, found, err := s.shownOccurrence(ctx, calendar, master.ID, now, zone)
	if err != nil || !found {
		return seriesReading{conflicts: []calendarEvent{}}, err
	}
	reading := seriesReading{next: next, found: true, until: next.Start.Add(seriesLookahead), conflicts: []calendarEvent{}}
	win := window{from: now, to: reading.until, zone: zone}
	occurrences, err := s.instancesBetween(ctx, calendar, master.ID, win)
	if err != nil {
		return seriesReading{}, err
	}
	busy, err := s.eventsOfExposed(ctx, win)
	if err != nil {
		return seriesReading{}, err
	}
	for index := range busy {
		if busy[index].ICalUID == master.ICalUID {
			continue
		}
		if overlapsAnyOccurrence(busy[index], occurrences) {
			reading.conflicts = append(reading.conflicts, busy[index])
		}
	}
	return reading, nil
}

func overlapsAnyOccurrence(event calendarEvent, occurrences []calendarEvent) bool {
	for index := range occurrences {
		occurrence := window{from: occurrences[index].Start, to: occurrences[index].End}
		if overlapsBusy([]calendarEvent{event}, nil, occurrence) {
			return true
		}
	}
	return false
}
