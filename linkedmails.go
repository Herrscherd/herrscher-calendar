package calendar

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
	"github.com/Herrscherd/herrscher-mail/mailapi"
)

const (
	settingMailInstances = "mail_instances"
	maxLinkedMails       = 10
	maxSearchedAttendees = 50
)

type linkedAnswer struct {
	mails    []mailapi.MailMetadata
	absent   []string
	searched bool
	partial  bool
}

type meetingGuests struct {
	people  []emailAddress
	rooms   []emailAddress
	omitted bool
}

func (g meetingGuests) searchedPeople() []emailAddress {
	return g.people[:min(len(g.people), maxSearchedAttendees)]
}

func declaredMailInstances(settings contracts.PluginConfig) ([]contracts.ConnectorName, error) {
	var names []contracts.ConnectorName
	for _, raw := range strings.Split(settings.Get(settingMailInstances), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		name, err := contracts.ParseConnectorName(raw)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func linkedMails(ctx context.Context, config connector.Config, event calendarEvent, guests meetingGuests) (linkedAnswer, error) {
	instances, err := declaredMailInstances(config.Settings)
	if err != nil {
		return linkedAnswer{}, err
	}
	subject := normalizeSubject(event.Title)
	if len(instances) == 0 || len(guests.people) == 0 || subject == "" || config.Peers == nil {
		return linkedAnswer{}, nil
	}
	query := mailapi.MailSearchQuery{
		Participants: addressTexts(guests.searchedPeople()),
		Subject:      subject,
		From:         event.Start.Add(-relatedMailWindow),
		To:           event.Start,
		Limit:        mailapi.MaxMailSearchResults,
	}
	partial := guests.omitted || len(guests.people) > maxSearchedAttendees
	var batches [][]mailapi.MailMetadata
	var absent []string
	for _, instance := range instances {
		found, err := searchMail(ctx, config.Peers, instance, query)
		if errors.Is(err, connector.ErrPeerAbsent) {
			absent = append(absent, instance.String())
			continue
		}
		if err != nil {
			return linkedAnswer{}, err
		}
		partial = partial || len(found) == query.Limit
		batches = append(batches, found)
	}
	invited := slices.Concat(guests.people, guests.rooms)
	var related []mailapi.MailMetadata
	for _, mail := range mergeMails(batches) {
		if isRelatedMail(event.Start, event.Title, invited, summaryOf(mail)) {
			related = append(related, mail)
		}
	}
	return linkedAnswer{
		mails:    related[:min(len(related), maxLinkedMails)],
		absent:   absent,
		searched: true,
		partial:  partial || len(related) > maxLinkedMails,
	}, nil
}

var errNotMailSearcher = errors.New("the peer declared as a mail instance does not search mail")

func mergeMails(batches [][]mailapi.MailMetadata) []mailapi.MailMetadata {
	seen := make(map[string]bool)
	var merged []mailapi.MailMetadata
	for _, mail := range slices.Concat(batches...) {
		if seen[mail.ID] {
			continue
		}
		seen[mail.ID] = true
		merged = append(merged, mail)
	}
	slices.SortStableFunc(merged, func(left, right mailapi.MailMetadata) int {
		return cmp.Or(right.Date.Compare(left.Date), cmp.Compare(left.ID, right.ID))
	})
	return merged
}

func searchMail(ctx context.Context, peers connector.PeerResolver, instance contracts.ConnectorName, query mailapi.MailSearchQuery) ([]mailapi.MailMetadata, error) {
	peer, err := peers.Peer(ctx, instance)
	if err != nil {
		return nil, err
	}
	searcher, ok := peer.(mailapi.MetadataSearcher)
	if !ok {
		return nil, errNotMailSearcher
	}
	found, err := searcher.SearchMailMetadata(ctx, query)
	return found[:min(len(found), query.Limit)], err
}

func summaryOf(mail mailapi.MailMetadata) mailSummary {
	participants := append([]string{mail.From}, mail.Recipients...)
	return mailSummary{Subject: mail.Subject, Participants: participants, Date: mail.Date}
}

func guestsOf(event googleEvent) meetingGuests {
	guests := meetingGuests{omitted: event.AttendeesOmitted}
	for _, raw := range event.Attendees {
		attendee, err := decodeAttendee(raw)
		if err != nil {
			continue
		}
		address, err := parseEmailAddress(attendee.Email)
		if err != nil {
			continue
		}
		if attendee.Resource {
			guests.rooms = append(guests.rooms, address)
			continue
		}
		guests.people = append(guests.people, address)
	}
	return guests
}
