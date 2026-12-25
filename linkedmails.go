package calendar

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	contracts "github.com/Herrscherd/herrscher-contracts"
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

func linkedMails(ctx context.Context, config contracts.ConnectorConfig, event calendarEvent, attendees []emailAddress) (linkedAnswer, error) {
	instances, err := declaredMailInstances(config.Settings)
	if err != nil {
		return linkedAnswer{}, err
	}
	subject := normalizeSubject(event.Title)
	if len(instances) == 0 || len(attendees) == 0 || subject == "" || config.Peers == nil {
		return linkedAnswer{}, nil
	}
	query := mailapi.MailSearchQuery{
		Participants: addressTexts(attendees[:min(len(attendees), maxSearchedAttendees)]),
		Subject:      subject,
		From:         event.Start.Add(-relatedMailWindow),
		To:           event.Start,
		Limit:        mailapi.MaxMailSearchResults,
	}
	var batches [][]mailapi.MailMetadata
	var absent []string
	for _, instance := range instances {
		found, err := searchMail(ctx, config.Peers, instance, query)
		if errors.Is(err, contracts.ErrPeerAbsent) {
			absent = append(absent, instance.String())
			continue
		}
		if err != nil {
			return linkedAnswer{}, err
		}
		batches = append(batches, found)
	}
	var related []mailapi.MailMetadata
	for _, mail := range mergeMails(batches) {
		if isRelatedMail(event.Start, event.Title, attendees, summaryOf(mail)) {
			related = append(related, mail)
		}
	}
	return linkedAnswer{mails: related[:min(len(related), maxLinkedMails)], absent: absent, searched: true}, nil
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

func searchMail(ctx context.Context, peers contracts.PeerResolver, instance contracts.ConnectorName, query mailapi.MailSearchQuery) ([]mailapi.MailMetadata, error) {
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

func attendeeAddresses(raws []json.RawMessage) []emailAddress {
	var addresses []emailAddress
	for _, raw := range raws {
		attendee, err := decodeAttendee(raw)
		if err != nil {
			continue
		}
		address, err := parseEmailAddress(attendee.Email)
		if err != nil {
			continue
		}
		addresses = append(addresses, address)
	}
	return addresses
}
