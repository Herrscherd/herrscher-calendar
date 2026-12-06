package calendar

import (
	"errors"
	"slices"
	"strings"
	"unicode"
)

const (
	// Family is the first word of the connector's verbs.
	Family = "calendar"

	kindGoogle        = "google"
	settingCalendars  = "calendars"
	settingClientID   = "client_id"
	primaryCalendar   = "primary"
	maxCalendarID     = 256
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleExchangeURL = "https://oauth2.googleapis.com/token"
	calendarListScope = "https://www.googleapis.com/auth/calendar.calendarlist.readonly"
	eventsScope       = "https://www.googleapis.com/auth/calendar.events.readonly"
)

// ErrCalendarSetting reports a calendars setting that names no usable calendar.
var ErrCalendarSetting = errors.New("the calendars setting names no usable calendar")

func parseCalendars(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{primaryCalendar}, nil
	}
	var calendars []string
	for part := range strings.SplitSeq(raw, ",") {
		calendarID := strings.TrimSpace(part)
		if !safeCalendarID(calendarID) {
			return nil, ErrCalendarSetting
		}
		if !slices.Contains(calendars, calendarID) {
			calendars = append(calendars, calendarID)
		}
	}
	return calendars, nil
}

func safeCalendarID(id string) bool {
	return id != "" && len(id) <= maxCalendarID && !strings.ContainsFunc(id, func(char rune) bool {
		return unicode.IsSpace(char) || unicode.IsControl(char) || char == '/'
	})
}
