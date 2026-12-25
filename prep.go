package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-mail/mailapi"
)

const (
	settingMailInstances = "mail_instances"
	settingPrepMinutes   = "prep_minutes"
	defaultPrepMinutes   = 30
	maxPrepMinutes       = 720
	maxLinkedMails       = 10
	maxSearchedAttendees = 50
	maxPreparedEvents    = 500
	prepLedgerName       = "prep.json"
	prepRefresh          = 10 * time.Minute
	placeholderSessions  = "Sessions"
	prepPrefix           = "prep:"
	absentPrefix         = "absent:"
	keyMeetingPrep       = "calendar.notice.meeting_prep"
	keyMeetingPrepLinked = "calendar.notice.meeting_prep_sessions"
	keyMailAbsent        = "calendar.notice.mail_absent"
	placeholderCalendar  = "Calendar"
	placeholderMail      = "Mail"
	placeholderMails     = "Mails"
)

// ErrPrepMinutes reports a prep_minutes setting that is not a whole number of minutes between 1 and 720.
var ErrPrepMinutes = errors.New("the prep_minutes setting is not a number of minutes between 1 and 720")

// ErrLinkSession reports a link or unlink whose session is not a name of letters, digits, dashes or underscores, 64 characters at most.
var ErrLinkSession = errors.New("the session to link must be a name of letters, digits, dashes or underscores, 64 characters at most")

var sessionNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type prepLedgerDocument struct {
	Prepared   []string      `json:"prepared,omitempty"`
	Live       []string      `json:"live,omitempty"`
	AbsentSeen []string      `json:"absent_seen,omitempty"`
	Links      []sessionLink `json:"links,omitempty"`
}

type sessionLink struct {
	Event   string `json:"event"`
	Session string `json:"session"`
}

type windowCache struct {
	fetched time.Time
	lead    time.Duration
	raws    []rawEvent
}

type prepper struct {
	mu      sync.Mutex
	base    string
	now     func() time.Time
	windows map[string]windowCache
}

type linkedAnswer struct {
	mails    []mailapi.MailMetadata
	absent   []string
	searched bool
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

func (p *prepper) clock() time.Time {
	if p.now == nil {
		return time.Now()
	}
	return p.now()
}

func (p *prepper) endpoint() string {
	if p.base == "" {
		return googleBase
	}
	return p.base
}

func (p *prepper) events(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets, lead time.Duration, now time.Time) ([]rawEvent, error) {
	name := config.Instance.String()
	p.mu.Lock()
	cached, ok := p.windows[name]
	p.mu.Unlock()
	if ok && cached.lead == lead && now.Sub(cached.fetched) < prepRefresh {
		return cached.raws, nil
	}
	account, err := newAccountService(p.endpoint(), config, secrets)
	if err != nil {
		return nil, err
	}
	raws, err := account.rawEventsOfExposed(ctx, window{from: now, to: now.Add(lead + prepRefresh), zone: time.Local})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.windows == nil {
		p.windows = make(map[string]windowCache)
	}
	p.windows[name] = windowCache{fetched: now, lead: lead, raws: raws}
	return raws, nil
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
	now := p.clock()
	raws, err := p.events(ctx, config, secrets, lead, now)
	if err != nil {
		return nil, err
	}
	events, present, err := convertEvents(raws)
	if err != nil {
		return nil, err
	}
	withdrawn, err := p.reconcileLive(state, now, present)
	if err != nil {
		return nil, err
	}
	ledger, err := p.snapshot(state)
	if err != nil {
		return nil, err
	}
	var notices []contracts.OperatorNotice
	for _, key := range withdrawn {
		notices = append(notices, withdrawNotice(key))
	}
	round, err := dueMeetings(ctx, config, raws, events, ledger, now, lead)
	if err != nil {
		return nil, err
	}
	notices = append(notices, round.notices...)
	absent, err := p.absenceNotices(state, config, ledger, round)
	if err != nil {
		return nil, err
	}
	return append(notices, absent...), nil
}

func (p *prepper) absenceNotices(state string, config contracts.ConnectorConfig, ledger prepLedgerDocument, round dueRound) ([]contracts.OperatorNotice, error) {
	if round.searched && len(round.absent) == 0 && len(ledger.AbsentSeen) > 0 {
		if err := p.forgetAbsence(state); err != nil {
			return nil, err
		}
	}
	return absentNotices(config, ledger, round.absent), nil
}

func convertEvents(raws []rawEvent) ([]calendarEvent, map[string]bool, error) {
	events := make([]calendarEvent, len(raws))
	present := make(map[string]bool, len(raws))
	for index := range raws {
		event, err := convertEvent(raws[index], time.Local)
		if err != nil {
			return nil, nil, err
		}
		events[index] = event
		present[prepKey(event)] = true
	}
	return events, present, nil
}

type dueRound struct {
	notices  []contracts.OperatorNotice
	absent   []string
	searched bool
}

func dueMeetings(ctx context.Context, config contracts.ConnectorConfig, raws []rawEvent, events []calendarEvent, ledger prepLedgerDocument, now time.Time, lead time.Duration) (dueRound, error) {
	var round dueRound
	for index := range events {
		event := events[index]
		if !isPrepDue(event, now, lead) {
			continue
		}
		key := prepKey(event)
		if slices.Contains(ledger.Prepared, key) {
			continue
		}
		answer, err := linkedMails(ctx, config, event, attendeeAddresses(raws[index].Event.Attendees))
		if err != nil {
			return dueRound{}, err
		}
		round.searched = round.searched || answer.searched
		round.absent = append(round.absent, answer.absent...)
		round.notices = append(round.notices, meetingNotice(key, event, len(answer.mails), ledger.sessionsOf(event)))
	}
	return round, nil
}

func (p *prepper) forgetAbsence(state string) error {
	return p.update(state, func(ledger *prepLedgerDocument) bool {
		ledger.AbsentSeen = nil
		return true
	})
}

func (p *prepper) reconcileLive(state string, now time.Time, present map[string]bool) ([]string, error) {
	var withdrawn []string
	err := p.update(state, func(ledger *prepLedgerDocument) bool {
		before := len(ledger.Live)
		ledger.Live = slices.DeleteFunc(ledger.Live, func(key string) bool {
			return !startsAfter(key, now)
		})
		for _, key := range ledger.Live {
			if !present[key] {
				withdrawn = append(withdrawn, key)
			}
		}
		return len(ledger.Live) != before
	})
	return withdrawn, err
}

func startsAfter(key string, now time.Time) bool {
	_, start, ok := splitPrepKey(key)
	return ok && start.After(now)
}

func splitPrepKey(key string) (string, time.Time, bool) {
	cut := strings.LastIndex(key, "|")
	if cut < 0 {
		return "", time.Time{}, false
	}
	start, err := time.Parse(time.RFC3339, key[cut+1:])
	return key[:cut], start, err == nil
}

func eventOf(key string) string {
	if event, _, ok := splitPrepKey(key); ok {
		return event
	}
	return key
}

func meetingNotice(key string, event calendarEvent, mails int, sessions []string) contracts.OperatorNotice {
	linked := strings.Join(sessions, ", ")
	noticeKey := keyMeetingPrep
	if linked != "" {
		noticeKey = keyMeetingPrepLinked
	}
	return contracts.OperatorNotice{
		ID:  prepPrefix + key,
		Key: noticeKey,
		Params: map[string]any{
			placeholderTitle:    event.Title,
			placeholderAt:       event.Start.Format(time.RFC3339),
			placeholderMails:    mails,
			placeholderSessions: linked,
		},
	}
}

func withdrawNotice(key string) contracts.OperatorNotice {
	return contracts.OperatorNotice{ID: prepPrefix + key, Key: keyMeetingPrep, Withdraw: true}
}

func isPrepDue(event calendarEvent, now time.Time, lead time.Duration) bool {
	return !event.AllDay && event.Title != "" && event.Start.After(now) && !event.Start.After(now.Add(lead))
}

func prepKey(event calendarEvent) string {
	return event.Calendar + "|" + event.ID + "|" + event.Start.UTC().Format(time.RFC3339)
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

func linkedMails(ctx context.Context, config contracts.ConnectorConfig, event calendarEvent, attendees []string) (linkedAnswer, error) {
	instances, err := declaredMailInstances(config.Settings)
	if err != nil {
		return linkedAnswer{}, err
	}
	if len(instances) == 0 || len(attendees) == 0 || config.Peers == nil {
		return linkedAnswer{}, nil
	}
	query := mailapi.MailSearchQuery{
		Participants: attendees[:min(len(attendees), maxSearchedAttendees)],
		Subject:      event.Title,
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
	for _, mail := range mailapi.MergeMailMetadata(batches, mailapi.MaxMailSearchResults) {
		if isRelatedMail(event.Start, event.Title, attendees, summaryOf(mail)) {
			related = append(related, mail)
		}
	}
	return linkedAnswer{mails: related[:min(len(related), maxLinkedMails)], absent: absent, searched: true}, nil
}

var errNotMailSearcher = errors.New("the peer declared as a mail instance does not search mail")

func searchMail(ctx context.Context, peers contracts.PeerResolver, instance contracts.ConnectorName, query mailapi.MailSearchQuery) ([]mailapi.MailMetadata, error) {
	peer, err := peers.Peer(ctx, instance)
	if err != nil {
		return nil, err
	}
	searcher, ok := peer.(mailapi.MetadataSearcher)
	if !ok {
		return nil, errNotMailSearcher
	}
	return searcher.SearchMailMetadata(ctx, query)
}

func summaryOf(mail mailapi.MailMetadata) mailSummary {
	participants := append([]string{mail.From}, mail.Recipients...)
	return mailSummary{Thread: mail.Thread, Subject: mail.Subject, Participants: participants, Date: mail.Date}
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
		attendee, err := decodeAttendee(raw)
		if err == nil && validEmail(attendee.Email) {
			addresses = append(addresses, attendee.Email)
		}
	}
	return addresses
}

func (p *prepper) acknowledge(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets, ids []string) error {
	if config.Dir == "" || len(ids) == 0 {
		return nil
	}
	return p.update(instanceDir(config.Dir, config.Instance), func(ledger *prepLedgerDocument) bool {
		for _, noticeID := range ids {
			switch {
			case strings.HasPrefix(noticeID, prepPrefix):
				ledger.acknowledgeMeeting(strings.TrimPrefix(noticeID, prepPrefix))
			case strings.HasPrefix(noticeID, absentPrefix):
				ledger.AbsentSeen = append(ledger.AbsentSeen, strings.TrimPrefix(noticeID, absentPrefix))
			}
		}
		return true
	})
}

func (l *prepLedgerDocument) acknowledgeMeeting(key string) {
	if slices.Contains(l.Live, key) {
		l.Live = slices.DeleteFunc(l.Live, func(item string) bool { return item == key })
		l.Prepared = slices.DeleteFunc(l.Prepared, func(item string) bool { return item == key })
		return
	}
	l.Prepared = appendBounded(l.Prepared, key, maxPreparedEvents)
	l.Live = appendBounded(l.Live, key, maxPreparedEvents)
}

func (l *prepLedgerDocument) sessionsOf(event calendarEvent) []string {
	var sessions []string
	for _, link := range l.Links {
		if link.Event == event.Calendar+"|"+event.ID {
			sessions = append(sessions, link.Session)
		}
	}
	return sessions
}

func linkOperations(prep *prepper) []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationLink, Help: "calendar.op.link", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), meetingParam(), sessionParam()},
		}, messaged(prep.link)),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationUnlink, Help: "calendar.op.unlink", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), meetingParam(), sessionParam()},
		}, messaged(prep.unlink)),
	}
}

func meetingParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramMeeting, Help: "calendar.param.meeting", Role: contracts.ParamValue, Required: true}
}

func sessionParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramSession, Help: "calendar.param.session", Role: contracts.ParamValue, Required: true}
}

func (p *prepper) link(_ context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	link, err := sessionLinkOf(account, call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	err = p.update(account.state, func(ledger *prepLedgerDocument) bool {
		if !slices.Contains(ledger.Links, link) {
			ledger.Links = append(ledger.Links, link)
		}
		return true
	})
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: link}, nil
}

func (p *prepper) unlink(_ context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	link, err := sessionLinkOf(account, call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	err = p.update(account.state, func(ledger *prepLedgerDocument) bool {
		ledger.Links = slices.DeleteFunc(ledger.Links, func(item sessionLink) bool { return item == link })
		return true
	})
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: link}, nil
}

func sessionLinkOf(account *service, call contracts.OperationCall) (sessionLink, error) {
	meeting, _ := call.Value(paramMeeting)
	session, _ := call.Value(paramSession)
	if account.state == "" {
		return sessionLink{}, ErrNoStateDir
	}
	if !sessionNamePattern.MatchString(session) {
		return sessionLink{}, ErrLinkSession
	}
	return sessionLink{Event: eventOf(meeting), Session: session}, nil
}

func (p *prepper) update(state string, edit func(*prepLedgerDocument) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	ledger, err := p.load(state)
	if err != nil {
		return err
	}
	if !edit(&ledger) {
		return nil
	}
	return p.save(state, ledger)
}

func (p *prepper) snapshot(state string) (prepLedgerDocument, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.load(state)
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
