package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	settingMailInstances = "mail_instances"
	settingPrepMinutes   = "prep_minutes"
	defaultPrepMinutes   = 30
	maxPrepMinutes       = 720
	maxLinkedMails       = 10
	maxPreparedEvents    = 500
	prepLedgerName       = "prep.json"
	prepPrefix           = "prep:"
	absentPrefix         = "absent:"
	keyMeetingPrep       = "calendar.notice.meeting_prep"
	keyMailAbsent        = "calendar.notice.mail_absent"
	placeholderCalendar  = "Calendar"
	placeholderMail      = "Mail"
	placeholderMails     = "Mails"
	attendeeEmailField   = "email"
)

// ErrPrepMinutes reports a prep_minutes setting that is not a whole number of minutes between 1 and 720.
var ErrPrepMinutes = errors.New("the prep_minutes setting is not a number of minutes between 1 and 720")

type prepLedgerDocument struct {
	Prepared   []string `json:"prepared,omitempty"`
	AbsentSeen []string `json:"absent_seen,omitempty"`
}

type prepper struct {
	mu sync.Mutex
}

type linkedAnswer struct {
	mails  []contracts.MailMetadata
	absent []string
}

func prepLead(config contracts.ConnectorConfig) (time.Duration, error) {
	raw := strings.TrimSpace(config.Settings.Get(settingPrepMinutes))
	if raw == "" {
		return defaultPrepMinutes * time.Minute, nil
	}
	minutes, err := strconv.Atoi(raw)
	if err != nil || minutes < 1 || minutes > maxPrepMinutes {
		return 0, ErrPrepMinutes
	}
	return time.Duration(minutes) * time.Minute, nil
}

func (p *prepper) due(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) ([]contracts.OperatorNotice, error) {
	if config.Dir == "" {
		return nil, nil
	}
	lead, err := prepLead(config)
	if err != nil {
		return nil, err
	}
	state := instanceDir(config.Dir, config.Instance)
	p.mu.Lock()
	ledger, err := p.load(state)
	p.mu.Unlock()
	if err != nil {
		return nil, err
	}
	account, err := newAccountService(googleBase, config, secrets)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	raws, err := account.rawEventsOfExposed(ctx, window{from: now, to: now.Add(lead), zone: time.Local})
	if err != nil {
		return nil, err
	}
	var notices []contracts.OperatorNotice
	var absentNow []string
	searched := false
	for index := range raws {
		event, err := convertEvent(raws[index], time.Local)
		if err != nil {
			return nil, err
		}
		if !isPrepDue(event, now, lead) {
			continue
		}
		key := prepKey(event)
		if slices.Contains(ledger.Prepared, key) {
			continue
		}
		attendees := attendeeAddresses(raws[index].Event.Attendees)
		answer, err := linkedMails(ctx, config, event, attendees)
		if err != nil {
			return nil, err
		}
		searched = searched || config.Mail != nil
		absentNow = append(absentNow, answer.absent...)
		notices = append(notices, contracts.OperatorNotice{
			ID:     prepPrefix + key,
			Key:    keyMeetingPrep,
			Params: map[string]any{placeholderTitle: event.Title, placeholderAt: event.Start.Format(time.RFC3339), placeholderMails: len(answer.mails)},
		})
	}
	if searched && len(absentNow) == 0 && len(ledger.AbsentSeen) > 0 {
		if err := p.clearAbsent(state, ledger); err != nil {
			return nil, err
		}
	}
	return append(notices, absentNotices(config, ledger, absentNow)...), nil
}

func (p *prepper) clearAbsent(state string, ledger prepLedgerDocument) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	ledger.AbsentSeen = nil
	return p.save(state, ledger)
}

func isPrepDue(event calendarEvent, now time.Time, lead time.Duration) bool {
	return !event.AllDay && event.Title != "" && event.Start.After(now) && !event.Start.After(now.Add(lead))
}

func prepKey(event calendarEvent) string {
	return event.Calendar + "|" + event.ID + "|" + event.Start.UTC().Format(time.RFC3339)
}

func linkedMails(ctx context.Context, config contracts.ConnectorConfig, event calendarEvent, attendees []string) (linkedAnswer, error) {
	if config.Mail == nil {
		return linkedAnswer{}, nil
	}
	query := contracts.MailSearchQuery{Subject: event.Title, From: event.Start.Add(-relatedMailWindow), To: event.Start, Limit: maxLinkedMails}
	found, err := config.Mail.SearchPermittedMail(ctx, config.Instance, query)
	absent := absentInstances(err)
	if err != nil && len(absent) == 0 {
		return linkedAnswer{}, err
	}
	var related []contracts.MailMetadata
	for _, mail := range found {
		if isRelatedMail(event.Start, event.Title, attendees, summaryOf(mail)) {
			related = append(related, mail)
		}
	}
	return linkedAnswer{mails: related, absent: absent}, nil
}

func summaryOf(mail contracts.MailMetadata) mailSummary {
	participants := append([]string{mail.From}, mail.Recipients...)
	return mailSummary{Thread: mail.Thread, Subject: mail.Subject, Participants: participants, Date: mail.Date}
}

func absentInstances(err error) []string {
	if err == nil {
		return nil
	}
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		var names []string
		for _, inner := range joined.Unwrap() {
			names = append(names, absentInstances(inner)...)
		}
		return names
	}
	var absent *contracts.PermittedMailAbsentError
	if errors.As(err, &absent) {
		return []string{absent.Instance.String()}
	}
	return nil
}

func absentNotices(config contracts.ConnectorConfig, ledger prepLedgerDocument, absentNow []string) []contracts.OperatorNotice {
	if len(absentNow) == 0 {
		return nil
	}
	var notices []contracts.OperatorNotice
	for _, name := range slices.Compact(slices.Sorted(slices.Values(absentNow))) {
		if slices.Contains(ledger.AbsentSeen, name) {
			continue
		}
		notices = append(notices, contracts.OperatorNotice{
			ID:     absentPrefix + name,
			Key:    keyMailAbsent,
			Params: map[string]any{placeholderCalendar: config.Instance.String(), placeholderMail: name},
		})
	}
	return notices
}

func attendeeAddresses(raws []json.RawMessage) []string {
	var addresses []string
	for _, raw := range raws {
		var attendee map[string]string
		if err := json.Unmarshal(raw, &attendee); err != nil {
			continue
		}
		if address := attendee[attendeeEmailField]; address != "" {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func (p *prepper) acknowledge(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets, ids []string) error {
	if config.Dir == "" || len(ids) == 0 {
		return nil
	}
	state := instanceDir(config.Dir, config.Instance)
	p.mu.Lock()
	defer p.mu.Unlock()
	ledger, err := p.load(state)
	if err != nil {
		return err
	}
	for _, id := range ids {
		switch {
		case strings.HasPrefix(id, prepPrefix):
			ledger.Prepared = appendBounded(ledger.Prepared, strings.TrimPrefix(id, prepPrefix), maxPreparedEvents)
		case strings.HasPrefix(id, absentPrefix):
			ledger.AbsentSeen = append(ledger.AbsentSeen, strings.TrimPrefix(id, absentPrefix))
		}
	}
	return p.save(state, ledger)
}

func appendBounded(items []string, item string, limit int) []string {
	items = append(items, item)
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	return items
}

func (p *prepper) load(state string) (prepLedgerDocument, error) {
	raw, err := readInRoot(state, prepLedgerName)
	if errors.Is(err, fs.ErrNotExist) {
		return prepLedgerDocument{}, nil
	}
	if err != nil {
		return prepLedgerDocument{}, err
	}
	var ledger prepLedgerDocument
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return prepLedgerDocument{}, err
	}
	return ledger, nil
}

func (p *prepper) save(state string, ledger prepLedgerDocument) error {
	raw, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	directory, err := os.OpenRoot(state)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoStateDir
	}
	if err != nil {
		return err
	}
	return errors.Join(writeInRoot(directory, prepLedgerName, raw), directory.Close())
}
