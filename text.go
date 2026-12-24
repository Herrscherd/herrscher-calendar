package calendar

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

//go:embed locales
var localeFS embed.FS

type localeRoot struct{}

func (localeRoot) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	file, err := localeFS.Open(path.Join("locales", name))
	if err != nil {
		return nil, fmt.Errorf("calendar locales: %w", err)
	}
	return file, nil
}

func calendarsText(view contracts.TextView) (string, error) {
	var listings []calendarListing
	if err := json.Unmarshal(view.Data, &listings); err != nil {
		return "", err
	}
	if len(listings) == 0 {
		return view.Text("calendar.calendars.empty", nil), nil
	}
	lines := make([]string, 0, len(listings))
	for _, listing := range listings {
		state := view.Text("calendar.calendars.hidden", nil)
		if listing.Exposed {
			state = view.Text("calendar.calendars.exposed", nil)
		}
		lines = append(lines, strings.Join([]string{listing.Name, listing.ID, state}, "  "))
	}
	return strings.Join(lines, "\n"), nil
}

func eventsText(view contracts.TextView) (string, error) {
	var events []calendarEvent
	if err := json.Unmarshal(view.Data, &events); err != nil {
		return "", err
	}
	notice, err := notices(view)
	if err != nil {
		return "", err
	}
	if len(events) == 0 {
		return withNotice(notice, view.Text("calendar.events.empty", nil)), nil
	}
	lines := make([]string, 0, len(events))
	for index := range events {
		lines = append(lines, eventLine(view, &events[index]))
	}
	return withNotice(notice, strings.Join(lines, "\n")), nil
}

func eventLine(view contracts.TextView, event *calendarEvent) string {
	title := event.Title
	if title == "" {
		title = view.Text("calendar.events.untitled", nil)
	}
	when := event.Start.Format(time.RFC3339)
	if !event.End.IsZero() {
		when += "  " + event.End.Format(time.RFC3339)
	}
	if event.AllDay {
		when += "  " + view.Text("calendar.events.all_day", nil)
	}
	source := event.Calendar
	switch event.Origin {
	case contracts.OccupationOriginSchedule:
		source = view.Text("calendar.origin.schedule", nil)
	case originReminder:
		source = view.Text("calendar.origin.reminder", nil)
	}
	return strings.Join([]string{when, title, source}, "  ")
}

func createText(view contracts.TextView) (string, error) {
	var result creation
	if err := json.Unmarshal(view.Data, &result); err != nil {
		return "", err
	}
	key := "calendar.create.created"
	if result.Kept {
		key = "calendar.create.kept"
	}
	return view.Text(key, map[string]any{placeholderTitle: result.Event.Title, placeholderStart: result.Event.Start.Format(time.RFC3339)}), nil
}

func freeText(view contracts.TextView) (string, error) {
	var slots []freeSlot
	if err := json.Unmarshal(view.Data, &slots); err != nil {
		return "", err
	}
	notice, err := notices(view)
	if err != nil {
		return "", err
	}
	if len(slots) == 0 {
		return withNotice(notice, view.Text("calendar.free.empty", nil)), nil
	}
	lines := make([]string, 0, len(slots))
	for _, slot := range slots {
		length := view.Text("calendar.free.minutes", map[string]any{"Minutes": slot.Minutes})
		lines = append(lines, strings.Join([]string{slot.Start.Format(time.RFC3339), slot.End.Format(time.RFC3339), length}, "  "))
	}
	return withNotice(notice, strings.Join(lines, "\n")), nil
}

func notices(view contracts.TextView) (string, error) {
	if len(view.Meta) == 0 {
		return "", nil
	}
	var meta readMeta
	if err := json.Unmarshal(view.Meta, &meta); err != nil {
		return "", err
	}
	var lines []string
	if meta.Source == sourceSnapshot {
		lines = append(lines, view.Text("calendar.data.snapshot", map[string]any{"SyncedAt": meta.SyncedAt.Format(time.RFC3339)}))
	}
	if meta.OccupationsCapped {
		lines = append(lines, view.Text("calendar.events.occupations_capped", nil))
	}
	return strings.Join(lines, "\n"), nil
}

func remindText(view contracts.TextView) (string, error) {
	var added reminder
	if err := json.Unmarshal(view.Data, &added); err != nil {
		return "", err
	}
	return view.Text("calendar.remind.created", map[string]any{placeholderTitle: added.Title, placeholderAt: added.At.Format(time.RFC3339)}), nil
}

func remindersText(view contracts.TextView) (string, error) {
	var reminders []reminder
	if err := json.Unmarshal(view.Data, &reminders); err != nil {
		return "", err
	}
	if len(reminders) == 0 {
		return view.Text("calendar.reminders.empty", nil), nil
	}
	lines := make([]string, 0, len(reminders))
	for _, item := range reminders {
		state := view.Text("calendar.reminders.pending", nil)
		if item.Fired {
			state = view.Text("calendar.reminders.fired", nil)
		}
		lines = append(lines, view.Text("calendar.reminders.line", map[string]any{placeholderAt: item.At.Format(time.RFC3339), placeholderTitle: item.Title, "State": state}))
	}
	return strings.Join(lines, "\n"), nil
}

func unremindText(view contracts.TextView) (string, error) {
	var removed reminder
	if err := json.Unmarshal(view.Data, &removed); err != nil {
		return "", err
	}
	return view.Text("calendar.unremind.removed", map[string]any{placeholderTitle: removed.Title}), nil
}

func withNotice(notice, body string) string {
	if notice == "" {
		return body
	}
	return notice + "\n" + body
}
