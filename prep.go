package calendar

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	settingPrepMinutes   = "prep_minutes"
	defaultPrepMinutes   = 30
	maxPrepMinutes       = 720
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
	Announcing  []string      `json:"announcing,omitempty"`
	Prepared    []string      `json:"prepared,omitempty"`
	Withdrawing []string      `json:"withdrawing,omitempty"`
	AbsentSeen  []string      `json:"absent_seen,omitempty"`
	Links       []sessionLink `json:"links,omitempty"`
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
	ledger, err := p.reconcile(state, now, present)
	if err != nil {
		return nil, err
	}
	var notices []contracts.OperatorNotice
	for _, key := range ledger.Withdrawing {
		notices = append(notices, withdrawNotice(key))
	}
	round, searchErr := dueMeetings(ctx, config, raws, events, ledger, now, lead)
	notices = append(notices, round.notices...)
	announceErr := p.recordAnnouncements(state, round.announced)
	absent, absenceErr := p.absenceNotices(state, config, ledger, round)
	return append(notices, absent...), errors.Join(searchErr, announceErr, absenceErr)
}

func (p *prepper) recordAnnouncements(state string, keys []string) error {
	return p.update(state, func(ledger *prepLedgerDocument) bool { return ledger.announce(keys) })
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
	notices   []contracts.OperatorNotice
	announced []string
	absent    []string
	searched  bool
}

func dueMeetings(ctx context.Context, config contracts.ConnectorConfig, raws []rawEvent, events []calendarEvent, ledger prepLedgerDocument, now time.Time, lead time.Duration) (dueRound, error) {
	var round dueRound
	var failures error
	for index := range events {
		event := events[index]
		if !isPrepDue(event, now, lead) {
			continue
		}
		key := prepKey(event)
		if ledger.holds(key) {
			continue
		}
		answer, err := linkedMails(ctx, config, event, attendeeAddresses(raws[index].Event.Attendees))
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		round.searched = round.searched || answer.searched
		round.absent = append(round.absent, answer.absent...)
		round.announced = append(round.announced, key)
		round.notices = append(round.notices, meetingNotice(key, event, len(answer.mails), ledger.sessionsOf(event)))
	}
	return round, failures
}

func (p *prepper) forgetAbsence(state string) error {
	return p.update(state, func(ledger *prepLedgerDocument) bool {
		ledger.AbsentSeen = nil
		return true
	})
}

func (p *prepper) reconcile(state string, now time.Time, present map[string]bool) (prepLedgerDocument, error) {
	var reconciled prepLedgerDocument
	err := p.update(state, func(ledger *prepLedgerDocument) bool {
		changed := ledger.advance(now, present)
		reconciled = *ledger
		return changed
	})
	return reconciled, err
}

func (l *prepLedgerDocument) advance(now time.Time, present map[string]bool) bool {
	announcing, prepared := len(l.Announcing), len(l.Prepared)
	started := func(key string) bool { return !startsAfter(key, now) }
	absent := func(key string) bool { return !present[key] }
	for _, list := range []*[]string{&l.Announcing, &l.Prepared} {
		*list = slices.DeleteFunc(*list, started)
		for _, key := range *list {
			if absent(key) {
				l.Withdrawing = append(l.Withdrawing, key)
			}
		}
		*list = slices.DeleteFunc(*list, absent)
	}
	return len(l.Announcing) != announcing || len(l.Prepared) != prepared
}

func (l *prepLedgerDocument) announce(keys []string) bool {
	announcing := len(l.Announcing)
	for _, key := range keys {
		if !slices.Contains(l.Announcing, key) {
			l.Announcing = append(l.Announcing, key)
		}
	}
	return len(l.Announcing) != announcing
}

func (l *prepLedgerDocument) holds(key string) bool {
	return slices.Contains(l.Prepared, key) || slices.Contains(l.Withdrawing, key)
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

func (p *prepper) acknowledge(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets, ids []string) error {
	if config.Dir == "" || len(ids) == 0 {
		return nil
	}
	return p.update(instanceDir(config.Dir, config.Instance), func(ledger *prepLedgerDocument) bool {
		for _, noticeID := range ids {
			if acknowledge, ok := prepAcknowledgement(noticeID); ok {
				acknowledge(ledger)
			}
		}
		return true
	})
}

func isPrepNotice(noticeID string) bool {
	_, ok := prepAcknowledgement(noticeID)
	return ok
}

func prepAcknowledgement(noticeID string) (func(*prepLedgerDocument), bool) {
	if key, ok := strings.CutPrefix(noticeID, prepPrefix); ok {
		return func(ledger *prepLedgerDocument) { ledger.acknowledgeMeeting(key) }, true
	}
	if instance, ok := strings.CutPrefix(noticeID, absentPrefix); ok {
		return func(ledger *prepLedgerDocument) { ledger.AbsentSeen = append(ledger.AbsentSeen, instance) }, true
	}
	return nil, false
}

func (l *prepLedgerDocument) acknowledgeMeeting(key string) {
	acknowledged := func(item string) bool { return item == key }
	if slices.Contains(l.Announcing, key) {
		l.Prepared = append(l.Prepared, key)
	}
	l.Announcing = slices.DeleteFunc(l.Announcing, acknowledged)
	l.Withdrawing = slices.DeleteFunc(l.Withdrawing, acknowledged)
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

func (p *prepper) load(state string) (prepLedgerDocument, error) {
	return loadLedger[prepLedgerDocument](state, prepLedgerName)
}

func (p *prepper) save(state string, ledger prepLedgerDocument) error {
	return saveLedger(state, prepLedgerName, ledger)
}
