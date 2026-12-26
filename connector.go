// Package calendar is the Google Calendar connector of herrscher.
package calendar

import (
	"context"
	"errors"
	"slices"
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
	unread   []error
}

func (reading eventsReading) missing() error {
	if len(reading.unread) == 0 {
		return nil
	}
	return reading.unread[0]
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
		slices.Concat(
			agendaOperations(reminders),
			reminderOperations(reminders),
			linkOperations(prep),
			invitationOperations(),
		)...,
	).WithHooks(contracts.ConnectorHooks{
		Peer:         slotSearch{base: base, reminders: reminders}.peer,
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
		due, remindersErr := reminders.due(ctx, config, secrets)
		prepared, prepErr := prep.due(ctx, config, secrets)
		return append(due, prepared...), errors.Join(remindersErr, prepErr)
	}
}

func acknowledgeBoth(reminders *reminderLedger, prep *prepper) func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets, []string) error {
	return func(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets, ids []string) error {
		reminded := slices.DeleteFunc(slices.Clone(ids), isPrepNotice)
		if err := reminders.acknowledge(ctx, config, secrets, reminded); err != nil {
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
