package calendar

import (
	"testing"
	"time"
)

func TestNormalizeSubjectIgnoresReplyPrefixesCaseAndSpacing(t *testing.T) {
	cases := map[string]string{
		"Re: Point  budget":           "point budget",
		"RE: TR: fwd:   Point budget": "point budget",
		"Fw: point budget":            "point budget",
		"Tr: Point Budget":            "point budget",
		"RE : Point budget":           "point budget",
		"TR : RE : Point budget":      "point budget",
		"RE\u00a0: Point budget":      "point budget",
		"RE\u202f: Point budget":      "point budget",
		"Point budget":                "point budget",
		"Point: budget":               "point: budget",
		"Repas Re: budget":            "repas re: budget",
	}
	for subject, want := range cases {
		if got := normalizeSubject(subject); got != want {
			t.Errorf("normalizeSubject(%q) = %q, want %q", subject, got, want)
		}
	}
}

func TestRelatedMailNeedsSameSubjectWithinWindowBeforeStart(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	attendees := mustAddresses(t, "op@example.test", "ana@example.test")
	base := mailSummary{Subject: "Re: Point budget", Participants: []string{"ana@example.test", "op@example.test"}, Date: start.Add(-48 * time.Hour)}

	if !isRelatedMail(start, "Point budget", attendees, base) {
		t.Fatal("a reply with the same subject, same participants, two days before must be related")
	}
	tooOld := base
	tooOld.Date = start.Add(-15 * 24 * time.Hour)
	if isRelatedMail(start, "Point budget", attendees, tooOld) {
		t.Error("a mail older than 14 days must not be related")
	}
	afterStart := base
	afterStart.Date = start.Add(time.Minute)
	if isRelatedMail(start, "Point budget", attendees, afterStart) {
		t.Error("a mail sent at or after the start must not be related")
	}
	otherSubject := base
	otherSubject.Subject = "Point repas"
	if isRelatedMail(start, "Point budget", attendees, otherSubject) {
		t.Error("a mail with another subject must not be related")
	}
}

func TestRelatedMailRefusesForeignCorrespondent(t *testing.T) {
	start := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	attendees := mustAddresses(t, "op@example.test", "ana@example.test")
	mail := mailSummary{Subject: "Point budget", Participants: []string{"ana@example.test", "intrus@example.test"}, Date: start.Add(-time.Hour)}
	if isRelatedMail(start, "Point budget", attendees, mail) {
		t.Fatal("a mail with a correspondent outside the attendees must not be related")
	}
}

func TestOnlyParticipantsAcceptsSubsetAndRefusesEmpty(t *testing.T) {
	attendees := mustAddresses(t, "op@example.test", "ana@example.test")
	if !onlyParticipants([]string{"ANA@example.test "}, attendees) {
		t.Error("a strict subset of the attendees, compared case-insensitively, must be accepted")
	}
	if onlyParticipants(nil, attendees) {
		t.Error("a mail without any correspondent must not be related")
	}
}
