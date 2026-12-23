package calendar

import (
	"encoding/json"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func invitationText(view contracts.TextView) (string, error) {
	var result invitationView
	if err := json.Unmarshal(view.Data, &result); err != nil {
		return "", err
	}
	if result.Status == statusCancelled {
		return strings.Join([]string{
			view.Text("calendar.invitation.title", map[string]any{"Title": result.Title}),
			view.Text("calendar.invitation.cancelled", nil),
		}, "\n"), nil
	}
	lines := []string{
		view.Text("calendar.invitation.title", map[string]any{"Title": result.Title}),
		view.Text("calendar.invitation.organizer", map[string]any{"Organizer": result.Organizer}),
		view.Text("calendar.invitation.when", map[string]any{"Start": result.Start.Format(time.RFC3339), "End": result.End.Format(time.RFC3339)}),
		view.Text("calendar.invitation.response", map[string]any{"Response": responseLabel(view, result.Response)}),
	}
	if result.Location != "" {
		lines = append(lines, view.Text("calendar.invitation.location", map[string]any{"Location": result.Location}))
	}
	if result.Recurring {
		lines = append(lines, view.Text("calendar.invitation.series", nil))
	}
	if result.SeriesOver {
		return strings.Join(append(lines, view.Text("calendar.invitation.series_over", nil)), "\n"), nil
	}
	if result.NextOccurrence != nil {
		lines = append(lines, view.Text("calendar.invitation.next_occurrence", map[string]any{"Start": result.NextOccurrence.Format(time.RFC3339)}))
	}
	if result.AttendeesIncomplete {
		lines = append(lines, view.Text("calendar.invitation.attendees_incomplete", nil))
	}
	if result.ConflictsUntil != nil {
		lines = append(lines, view.Text("calendar.invitation.checked_until", map[string]any{"Until": result.ConflictsUntil.Format(time.RFC3339)}))
	}
	if len(result.Conflicts) == 0 {
		return strings.Join(append(lines, view.Text("calendar.invitation.no_conflict", nil)), "\n"), nil
	}
	lines = append(lines, view.Text("calendar.invitation.conflicts", nil))
	for index := range result.Conflicts {
		lines = append(lines, eventLine(view, &result.Conflicts[index]))
	}
	return strings.Join(lines, "\n"), nil
}

func respondText(view contracts.TextView) (string, error) {
	var result respondResult
	if err := json.Unmarshal(view.Data, &result); err != nil {
		return "", err
	}
	key := "calendar.respond.written"
	if !result.Changed {
		key = "calendar.respond.unchanged"
	}
	lines := []string{view.Text(key, map[string]any{"Response": responseLabel(view, result.Response)})}
	if result.Recurring {
		lines = append(lines, view.Text("calendar.respond.series", nil))
	}
	return strings.Join(lines, "\n"), nil
}

func responseLabel(view contracts.TextView, status string) string {
	key := "calendar.response.none"
	switch status {
	case "accepted":
		key = "calendar.response.accepted"
	case responseDeclined:
		key = "calendar.response.declined"
	case "tentative":
		key = "calendar.response.tentative"
	case "needsAction":
		key = "calendar.response.needs_action"
	}
	return view.Text(key, nil)
}
