package calendar

import (
	"strings"
	"time"
)

const relatedMailWindow = 14 * 24 * time.Hour

var subjectPrefixes = []string{"re:", "fwd:", "fw:", "tr:"}

type mailSummary struct {
	Thread       string
	Subject      string
	Participants []string
	Date         time.Time
}

func normalizeSubject(subject string) string {
	normalized := strings.Join(strings.Fields(strings.ToLower(subject)), " ")
	for stripped := true; stripped; {
		stripped = false
		for _, prefix := range subjectPrefixes {
			if rest, found := strings.CutPrefix(normalized, prefix); found {
				normalized = strings.TrimSpace(rest)
				stripped = true
			}
		}
	}
	return normalized
}

func isRelatedMail(start time.Time, title string, attendees []string, mail mailSummary) bool {
	if mail.Date.Before(start.Add(-relatedMailWindow)) || !mail.Date.Before(start) {
		return false
	}
	if normalizeSubject(mail.Subject) != normalizeSubject(title) {
		return false
	}
	return onlyParticipants(mail.Participants, attendees)
}

func onlyParticipants(correspondents, attendees []string) bool {
	if len(correspondents) == 0 {
		return false
	}
	known := make(map[string]bool, len(attendees))
	for _, attendee := range attendees {
		known[strings.ToLower(strings.TrimSpace(attendee))] = true
	}
	for _, correspondent := range correspondents {
		if !known[strings.ToLower(strings.TrimSpace(correspondent))] {
			return false
		}
	}
	return true
}
