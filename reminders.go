package calendar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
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
	raw, err := readInRoot(state, remindersName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var reminders []reminder
	if err := json.Unmarshal(raw, &reminders); err != nil {
		return nil, err
	}
	return reminders, nil
}

func (l *reminderLedger) save(state string, reminders []reminder) error {
	raw, err := json.Marshal(reminders)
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
	return errors.Join(writeInRoot(directory, remindersName, raw), directory.Close())
}

func writeInRoot(directory *os.Root, name string, raw []byte) error {
	suffix, err := newReminderID()
	if err != nil {
		return err
	}
	temp := name + "." + suffix + ".tmp"
	file, err := directory.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, stateFileMode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, directory.Remove(temp))
	}
	if err := directory.Rename(temp, name); err != nil {
		return errors.Join(err, directory.Remove(temp))
	}
	return nil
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

func (l *reminderLedger) due(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets) ([]contracts.OperatorNotice, error) {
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
	var notices []contracts.OperatorNotice
	for _, item := range reminders {
		if item.Fired || item.At.After(now) {
			continue
		}
		notices = append(notices, contracts.OperatorNotice{
			ID:     item.ID,
			Key:    keyReminderDue,
			Params: map[string]any{placeholderTitle: item.Title, placeholderAt: item.At.Format(time.RFC3339)},
		})
	}
	return notices, nil
}

func (l *reminderLedger) guardForget(forget func(context.Context, contracts.ConnectorConfig) error) func(context.Context, contracts.ConnectorConfig) error {
	return func(ctx context.Context, config contracts.ConnectorConfig) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		return forget(ctx, config)
	}
}

func (l *reminderLedger) acknowledge(_ context.Context, config contracts.ConnectorConfig, _ contracts.ConnectorSecrets, ids []string) error {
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

func (l *reminderLedger) remember(_ context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	title, _ := call.Value(paramTitle)
	raw, _ := call.Value(paramAt)
	moment, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return contracts.OperationOutput{}, ErrRemindAt
	}
	added, err := l.add(account, call.Path(paramCalendar).String(), title, moment)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: added}, nil
}

func (l *reminderLedger) listed(_ context.Context, account *service, _ contracts.OperationCall) (contracts.OperationOutput, error) {
	reminders, err := l.list(account)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if reminders == nil {
		reminders = []reminder{}
	}
	return contracts.OperationOutput{Data: reminders}, nil
}

func (l *reminderLedger) forget(_ context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	identifier, _ := call.Value(paramReminder)
	removed, err := l.remove(account, identifier)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: removed}, nil
}

func newReminderID() (string, error) {
	raw := make([]byte, reminderIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func reminderParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramReminder, Help: "calendar.param.reminder", Role: contracts.ParamValue, Required: true}
}

func atParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramAt, Help: "calendar.param.at", Role: contracts.ParamValue, Required: true}
}

func reminderOperations(reminders *reminderLedger) []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationRemind, Help: "calendar.op.remind", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: []contracts.OperationParam{accountParam(), calendarParam(), titleParam(), atParam()},
		}, messaged(reminders.remember)).WithText(remindText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationReminders, Help: "calendar.op.reminders", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{accountParam()},
		}, messaged(reminders.listed)).WithText(remindersText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationUnremind, Help: "calendar.op.unremind", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), reminderParam()},
		}, messaged(reminders.forget)).WithText(unremindText),
	}
}
