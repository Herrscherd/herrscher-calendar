package calendar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const (
	operationRemind    = "remind"
	operationReminders = "reminders"
	operationUnremind  = "unremind"
	paramAt            = "at"
	paramReminder      = "reminder"
	originReminder     = "reminder"
	remindersName      = "reminders.json"
	maxReminders       = 200
	reminderIDBytes    = 8
	remindEvery        = time.Minute
	placeholderTitle   = "Title"
	placeholderAt      = "At"
	placeholderStart   = "Start"
)

var (
	// ErrRemindAt reports a reminder whose time is not an RFC 3339 instant.
	ErrRemindAt = errors.New("the reminder needs a time in RFC 3339")
	// ErrRemindersFull reports a reminder asked while the account already keeps as many as it can.
	ErrRemindersFull = errors.New("the account already keeps the maximum number of reminders")
)

type reminder struct {
	ID       string    `json:"id"`
	Calendar string    `json:"calendar"`
	Title    string    `json:"title"`
	At       time.Time `json:"at"`
	Fired    bool      `json:"fired,omitempty"`
}

type reminderLedger struct {
	mu sync.Mutex
}

func (l *reminderLedger) load(state string) ([]reminder, error) {
	return loadLedger[[]reminder](state, remindersName)
}

func (l *reminderLedger) save(state string, reminders []reminder) error {
	return saveLedger(state, remindersName, reminders)
}

func (l *reminderLedger) add(account *service, calendar, title string, moment time.Time) (reminder, error) {
	if !account.exposes(calendar) {
		return reminder{}, ErrCalendarHidden
	}
	if account.state == "" {
		return reminder{}, ErrNoStateDir
	}
	cleaned := strings.TrimSpace(cleanText(title))
	if cleaned == "" {
		return reminder{}, ErrTitleInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reminders, err := l.load(account.state)
	if err != nil {
		return reminder{}, err
	}
	if len(reminders) >= maxReminders {
		return reminder{}, ErrRemindersFull
	}
	identifier, err := newReminderID()
	if err != nil {
		return reminder{}, err
	}
	added := reminder{ID: identifier, Calendar: calendar, Title: cleaned, At: moment}
	return added, l.save(account.state, append(reminders, added))
}

func (l *reminderLedger) remove(account *service, identifier string) (reminder, error) {
	if account.state == "" {
		return reminder{}, ErrNoStateDir
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reminders, err := l.load(account.state)
	if err != nil {
		return reminder{}, err
	}
	index := slices.IndexFunc(reminders, func(item reminder) bool { return item.ID == identifier })
	if index < 0 {
		return reminder{}, ErrNotFound
	}
	removed := reminders[index]
	return removed, l.save(account.state, slices.Delete(reminders, index, index+1))
}

func (l *reminderLedger) list(account *service) ([]reminder, error) {
	if account.state == "" {
		return nil, ErrNoStateDir
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.load(account.state)
}

func (l *reminderLedger) eventsWithin(state string, win window) ([]calendarEvent, error) {
	if state == "" {
		return nil, nil
	}
	l.mu.Lock()
	reminders, err := l.load(state)
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var events []calendarEvent
	for _, item := range reminders {
		if !item.At.Before(win.from) && item.At.Before(win.to) {
			events = append(events, calendarEvent{Calendar: item.Calendar, Title: item.Title, Start: item.At, End: item.At.Add(occupationBlock), Origin: originReminder})
		}
	}
	return events, nil
}

func (l *reminderLedger) due(_ context.Context, config connector.Config, _ connector.Secrets) ([]connector.OperatorNotice, error) {
	if config.Dir == "" {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reminders, err := l.load(instanceDir(config.Dir, config.Instance))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var notices []connector.OperatorNotice
	for _, item := range reminders {
		if item.Fired || item.At.After(now) {
			continue
		}
		notices = append(notices, connector.OperatorNotice{
			ID:     item.ID,
			Key:    keyReminderDue,
			Params: map[string]any{placeholderTitle: item.Title, placeholderAt: item.At.Format(time.RFC3339)},
		})
	}
	return notices, nil
}

func (l *reminderLedger) guardForget(forget func(context.Context, connector.Config) error) func(context.Context, connector.Config) error {
	return func(ctx context.Context, config connector.Config) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		return forget(ctx, config)
	}
}

func (l *reminderLedger) acknowledge(_ context.Context, config connector.Config, _ connector.Secrets, ids []string) error {
	if config.Dir == "" || len(ids) == 0 {
		return nil
	}
	state := instanceDir(config.Dir, config.Instance)
	l.mu.Lock()
	defer l.mu.Unlock()
	reminders, err := l.load(state)
	if err != nil {
		return err
	}
	acknowledged := make(map[string]bool, len(ids))
	for _, id := range ids {
		acknowledged[id] = true
	}
	changed := false
	for index := range reminders {
		if acknowledged[reminders[index].ID] && !reminders[index].Fired {
			reminders[index].Fired = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return l.save(state, reminders)
}

func (l *reminderLedger) remember(_ context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	title, _ := call.Value(paramTitle)
	raw, _ := call.Value(paramAt)
	moment, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return connector.OperationOutput{}, ErrRemindAt
	}
	added, err := l.add(account, call.Path(paramCalendar).String(), title, moment)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: added}, nil
}

func (l *reminderLedger) listed(_ context.Context, account *service, _ connector.OperationCall) (connector.OperationOutput, error) {
	reminders, err := l.list(account)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	if reminders == nil {
		reminders = []reminder{}
	}
	return connector.OperationOutput{Data: reminders}, nil
}

func (l *reminderLedger) forget(_ context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	identifier, _ := call.Value(paramReminder)
	removed, err := l.remove(account, identifier)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: removed}, nil
}

func newReminderID() (string, error) {
	raw := make([]byte, reminderIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func reminderParam() connector.OperationParam {
	return connector.OperationParam{Name: paramReminder, Help: "calendar.param.reminder", Role: connector.ParamValue, Required: true}
}

func atParam() connector.OperationParam {
	return connector.OperationParam{Name: paramAt, Help: "calendar.param.at", Role: connector.ParamValue, Required: true}
}

func reminderOperations(reminders *reminderLedger) []connector.Operation[*service] {
	return []connector.Operation[*service]{
		connector.NewOperation(connector.OperationSpec{
			Name: operationRemind, Help: "calendar.op.remind", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: []connector.OperationParam{accountParam(), calendarParam(), titleParam(), atParam()},
		}, messaged(reminders.remember)).WithText(remindText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationReminders, Help: "calendar.op.reminders", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{accountParam()},
		}, messaged(reminders.listed)).WithText(remindersText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationUnremind, Help: "calendar.op.unremind", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []connector.OperationParam{accountParam(), reminderParam()},
		}, messaged(reminders.forget)).WithText(unremindText),
	}
}
