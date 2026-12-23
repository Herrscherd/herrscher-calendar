// Package calendar is the Google Calendar connector of herrscher.
package calendar

import (
	"context"
	"slices"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	operationCalendars  = "calendars"
	operationEvents     = "events"
	operationFree       = "free"
	operationCreate     = "create"
	operationInvite     = "invite"
	operationBook       = "book"
	operationLink       = "link"
	operationUnlink     = "unlink"
	operationInvitation = "invitation"
	operationRespond    = "respond"
	originCalendar      = "calendar"
	paramAccount        = "account"
	paramCalendar       = "calendar"
	paramEvent          = "event"
	paramMeeting        = "meeting"
	paramSession        = "session"
	paramEmails         = "emails"
	paramTitle          = "title"
	maxEventsBytes      = 4 << 20
)

type calendarListing struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Exposed bool   `json:"exposed"`
}

type freeSlot struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Minutes int       `json:"minutes"`
}

type eventsReading struct {
	events   []calendarEvent
	syncedAt time.Time
	cached   bool
}

type readMeta struct {
	Source            string    `json:"source,omitempty"`
	SyncedAt          time.Time `json:"synced_at,omitzero"`
	OccupationsCapped bool      `json:"occupations_capped,omitempty"`
}

const sourceSnapshot = "snapshot"

func (reading eventsReading) meta(call contracts.OperationCall) any {
	if !reading.cached && !call.OccupationsCapped {
		return nil
	}
	meta := readMeta{OccupationsCapped: call.OccupationsCapped}
	if reading.cached {
		meta.Source = sourceSnapshot
		meta.SyncedAt = reading.syncedAt
	}
	return meta
}

// Connector declares the calendar connector.
func Connector() *contracts.Connector {
	return connectorWith(googleBase)
}

func connectorWith(base string) *contracts.Connector {
	calendarSync := &syncer{base: base}
	reminders := &reminderLedger{}
	prep := &prepper{}
	return contracts.NewConnector(Family, kinds(), buildFactory(base),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationCalendars, Help: "calendar.op.calendars", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{accountParam()},
		}, messaged(listCalendars)).WithText(calendarsText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationEvents, Help: "calendar.op.events", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
			},
			MaxDataBytes: maxEventsBytes,
			Occupations:  &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(listEvents(reminders))).WithText(eventsText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationFree, Help: "calendar.op.free", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{
				accountParam(), fromParam(), toParam(), zoneParam(),
				{Name: paramMinutes, Help: "calendar.param.minutes", Role: contracts.ParamValue, Required: true},
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(freeSlots(reminders))).WithText(freeText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationCreate, Help: "calendar.op.create", Resource: contracts.ResourceConnection, Effect: contracts.EffectWrite, Proposable: true,
			Params: []contracts.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(writing(createEventCall))).WithText(createText),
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
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationLink, Help: "calendar.op.link", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(),
				{Name: paramMeeting, Help: "calendar.param.meeting", Role: contracts.ParamValue, Required: true},
				{Name: paramSession, Help: "calendar.param.session", Role: contracts.ParamValue, Required: true},
			},
		}, messaged(prep.link)),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationUnlink, Help: "calendar.op.unlink", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(),
				{Name: paramMeeting, Help: "calendar.param.meeting", Role: contracts.ParamValue, Required: true},
				{Name: paramSession, Help: "calendar.param.session", Role: contracts.ParamValue, Required: true},
			},
		}, messaged(prep.unlink)),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationInvite, Help: "calendar.op.invite", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(),
				calendarParam(),
				{Name: paramEvent, Help: "calendar.param.event", Role: contracts.ParamValue, Required: true},
				{Name: paramEmails, Help: "calendar.param.emails", Role: contracts.ParamValue, Required: true},
			},
		}, messaged(writing(inviteCall))),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationBook, Help: "calendar.op.book", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
				{Name: paramEmails, Help: "calendar.param.emails", Role: contracts.ParamValue, Required: true},
			},
			Occupations: &contracts.OccupationWindow{From: paramFrom, To: paramTo},
		}, messaged(writing(bookCall))),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationInvitation, Help: "calendar.op.invitation", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []contracts.OperationParam{accountParam(), uidParam(), zoneParam()},
		}, messaged(invitationCall)).WithText(invitationText),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationRespond, Help: "calendar.op.respond", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{accountParam(), calendarParam(), uidParam(), answerParam()},
		}, messaged(writing(respondCall))).WithText(respondText),
	).WithHooks(contracts.ConnectorHooks{
		DeclarePeers: declaredMailInstances,
		Holds:        holds,
		Forget:       reminders.guardForget(calendarSync.forget),
		Sync:         synced(calendarSync.sync),
		SyncEvery:    syncEvery,
		Notify:       notifyBoth(reminders, prep),
		NotifyEvery:  remindEvery,
		Acknowledge:  acknowledgeBoth(reminders, prep),
	})
}

func notifyBoth(reminders *reminderLedger, prep *prepper) func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets) ([]contracts.OperatorNotice, error) {
	return func(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) ([]contracts.OperatorNotice, error) {
		due, err := reminders.due(ctx, config, secrets)
		if err != nil {
			return nil, err
		}
		prepared, err := prep.due(ctx, config, secrets)
		if err != nil {
			return nil, err
		}
		return append(due, prepared...), nil
	}
}

func acknowledgeBoth(reminders *reminderLedger, prep *prepper) func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets, []string) error {
	return func(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets, ids []string) error {
		if err := reminders.acknowledge(ctx, config, secrets, ids); err != nil {
			return err
		}
		return prep.acknowledge(ctx, config, secrets, ids)
	}
}

func accountParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramAccount, Help: "calendar.param.account", Role: contracts.ParamTarget, Required: true}
}

func fromParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramFrom, Help: "calendar.param.from", Role: contracts.ParamValue, Required: true}
}

func toParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramTo, Help: "calendar.param.to", Role: contracts.ParamValue, Required: true}
}

func zoneParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramZone, Help: "calendar.param.zone", Role: contracts.ParamValue}
}

func calendarParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramCalendar, Help: "calendar.param.calendar", Role: contracts.ParamScopedPath, Required: true}
}

func titleParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramTitle, Help: "calendar.param.title", Role: contracts.ParamValue, Required: true}
}

func kinds() []contracts.ConnectorKind {
	return []contracts.ConnectorKind{
		{
			Name: kindGoogle, Help: "calendar.kind.google", SignIn: contracts.SignInOAuth,
			Settings: []contracts.ConnectorSetting{
				{Key: settingClientID, Help: "calendar.setting.client_id", Required: true},
				{Key: settingCalendars, Help: "calendar.setting.calendars"},
				{Key: settingMailInstances, Help: "calendar.setting.mail_instances"},
				{Key: settingPrepMinutes, Help: "calendar.setting.prep_minutes"},
			},
			OAuth: contracts.OAuthEndpoint{
				AuthURL:         googleAuthURL,
				TokenURL:        googleExchangeURL,
				ClientIDSetting: settingClientID,
				Scopes:          []string{calendarListScope, eventsScope},
			},
		},
	}
}

func buildFactory(base string) func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets) (*service, error) {
	return func(_ context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) (*service, error) {
		account, err := newAccountService(base, config, secrets)
		return account, withMessage(err)
	}
}

func newAccountService(base string, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) (*service, error) {
	exposed, err := parseCalendars(config.Settings.Get(settingCalendars))
	if err != nil {
		return nil, err
	}
	account := newService(base, secrets, exposed)
	if config.Dir != "" {
		account.state = instanceDir(config.Dir, config.Instance)
	}
	return account, nil
}

func listCalendars(ctx context.Context, account *service, _ contracts.OperationCall) (contracts.OperationOutput, error) {
	entries, err := account.calendarList(ctx)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	listings := make([]calendarListing, 0, len(entries))
	for _, entry := range entries {
		listings = append(listings, calendarListing{ID: entry.ID, Name: cleanTitle(entry.Summary), Exposed: account.sees(entry)})
	}
	return contracts.OperationOutput{Data: listings}, nil
}

func listEvents(reminders *reminderLedger) func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		remembered, err := reminders.eventsWithin(account.state, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		events := slices.Concat(reading.events, occupationEvents(call.Occupations), remembered)
		sortEvents(events)
		return contracts.OperationOutput{Data: publicEvents(events), Meta: reading.meta(call)}, nil
	}
}

func occupationEvents(occupations []contracts.Occupation) []calendarEvent {
	events := make([]calendarEvent, 0, len(occupations))
	for _, occupation := range occupations {
		events = append(events, calendarEvent{Title: occupation.Title, Start: occupation.Start, Origin: occupation.Origin})
	}
	return events
}

func freeSlots(reminders *reminderLedger) func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		win, err := readWindow(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		minimum, err := readMinutes(call)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		if call.OccupationsCapped {
			return contracts.OperationOutput{}, ErrOccupationsCapped
		}
		reading, err := account.eventsWithin(ctx, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		remembered, err := reminders.eventsWithin(account.state, win)
		if err != nil {
			return contracts.OperationOutput{}, err
		}
		busy := slices.Concat(busyIntervals(reading.events), busyIntervals(remembered), occupationIntervals(call.Occupations))
		windows := freeWindows(busy, win, minimum)
		slots := make([]freeSlot, 0, len(windows))
		for _, window := range windows {
			slots = append(slots, freeSlot{
				Start:   window.start.In(win.zone),
				End:     window.end.In(win.zone),
				Minutes: int(window.duration() / time.Minute),
			})
		}
		return contracts.OperationOutput{Data: slots, Meta: reading.meta(call)}, nil
	}
}

func createEventCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return contracts.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	result, err := account.createEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func inviteCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	calendar := call.Path(paramCalendar).String()
	event, _ := call.Value(paramEvent)
	raw, _ := call.Value(paramEmails)
	result, err := account.inviteAttendees(ctx, calendar, event, strings.Split(raw, ","))
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func bookCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return contracts.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	raw, _ := call.Value(paramEmails)
	result, err := account.bookEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations, strings.Split(raw, ","))
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func sortEvents(events []calendarEvent) {
	slices.SortStableFunc(events, func(left, right calendarEvent) int {
		return left.Start.Compare(right.Start)
	})
}

func publicEvents(events []calendarEvent) []calendarEvent {
	if events == nil {
		return []calendarEvent{}
	}
	return events
}
