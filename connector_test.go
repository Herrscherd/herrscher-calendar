package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
)

func TestTheConnectorPassesItsDeclarationCheck(t *testing.T) {
	connector := connectorWith(googleBase)
	connectortest.CheckConnectorDeclarations(t, connector)
	if err := contracts.ValidateFamily(connector.Family(), []string{"session", "agent"}, nil); err != nil {
		t.Fatalf("ValidateFamily = %v", err)
	}
}

func TestTheConnectorGivesOccupationsToItsReadsAndProposesCreate(t *testing.T) {
	specs := make(map[string]contracts.OperationSpec)
	for _, spec := range connectorWith(googleBase).Operations() {
		specs[spec.Name] = spec
	}
	for _, name := range []string{operationEvents, operationFree} {
		window := specs[name].Occupations
		if window == nil || window.From != paramFrom || window.To != paramTo {
			t.Errorf("operation %s occupations = %+v, want the window from and to", name, window)
		}
	}
	if !specs[operationCreate].Proposable {
		t.Error("operation create is not proposable")
	}
	if !specs[operationRemind].Proposable {
		t.Error("operation remind is not proposable")
	}
	if specs[operationUnremind].Proposable {
		t.Error("operation unremind is proposable")
	}
	if specs[operationInvite].Proposable {
		t.Error("operation invite is proposable")
	}
	if specs[operationBook].Proposable {
		t.Error("operation book is proposable")
	}
}

func TestTheConnectorReadsFreelyAndWritesOnlyWhatTheOperatorAllows(t *testing.T) {
	effects := make(map[string]contracts.Effect)
	for _, spec := range connectorWith(googleBase).Operations() {
		effects[spec.Name] = spec.Effect
	}
	want := map[string]contracts.Effect{
		operationCalendars:  contracts.EffectRead,
		operationEvents:     contracts.EffectRead,
		operationFree:       contracts.EffectRead,
		operationCreate:     contracts.EffectWrite,
		operationInvite:     contracts.EffectAdmin,
		operationBook:       contracts.EffectAdmin,
		operationLink:       contracts.EffectAdmin,
		operationRemind:     contracts.EffectWrite,
		operationReminders:  contracts.EffectRead,
		operationUnremind:   contracts.EffectAdmin,
		operationUnlink:     contracts.EffectAdmin,
		operationInvitation: contracts.EffectRead,
		operationRespond:    contracts.EffectAdmin,
	}
	if len(effects) != len(want) {
		t.Fatalf("operations = %v, want %v", effects, want)
	}
	for name, effect := range want {
		if effects[name] != effect {
			t.Errorf("operation %s has effect %v, want %v", name, effects[name], effect)
		}
	}
}

func TestTheGoogleKindSignsInWithOAuthOnTheCalendarScopes(t *testing.T) {
	kinds := connectorWith(googleBase).Kinds()
	if len(kinds) != 1 || kinds[0].Name != kindGoogle {
		t.Fatalf("kinds = %+v, want the single kind google", kinds)
	}
	kind := kinds[0]
	if kind.SignIn != contracts.SignInOAuth {
		t.Fatalf("sign in = %v, want oauth", kind.SignIn)
	}
	if kind.OAuth.ClientID != "" || kind.OAuth.ClientIDSetting != settingClientID || kind.OAuth.AuthURL != googleAuthURL || kind.OAuth.TokenURL != googleExchangeURL {
		t.Fatalf("oauth endpoint = %+v", kind.OAuth)
	}
	want := []string{"https://www.googleapis.com/auth/calendar.calendarlist.readonly", "https://www.googleapis.com/auth/calendar.events"}
	if !slices.Equal(kind.OAuth.Scopes, want) {
		t.Fatalf("scopes = %q, want %q", kind.OAuth.Scopes, want)
	}
	for _, setting := range kind.Settings {
		if setting.Secret {
			t.Errorf("setting %s is secret: the OAuth token is the only secret of the kind", setting.Key)
		}
	}
}

func TestTheClientIDIsARequiredSettingTheOperatorFills(t *testing.T) {
	settings := connectorWith(googleBase).Kinds()[0].Settings
	client := findSetting(t, settings, settingClientID)
	if !client.Required {
		t.Errorf("setting %s is not required: adding an instance without a client ID must be refused", settingClientID)
	}
	if client.Secret {
		t.Errorf("setting %s is secret: a client ID is public", settingClientID)
	}
	if calendars := findSetting(t, settings, settingCalendars); calendars.Required {
		t.Errorf("setting %s is required: primary is the default", settingCalendars)
	}
}

func findSetting(t *testing.T, settings []contracts.ConnectorSetting, key string) contracts.ConnectorSetting {
	t.Helper()
	for _, setting := range settings {
		if setting.Key == key {
			return setting
		}
	}
	t.Fatalf("no setting %s", key)
	return contracts.ConnectorSetting{}
}

func TestTheCatalogHasEveryKeyInBothLanguages(t *testing.T) {
	keys := catalogKeys(t, "en.json")
	for _, key := range catalogKeys(t, "fr.json") {
		if !slices.Contains(keys, key) {
			t.Errorf("fr has %s, en does not", key)
		}
	}
	for _, key := range keys {
		if !slices.Contains(catalogKeys(t, "fr.json"), key) {
			t.Errorf("en has %s, fr does not", key)
		}
	}
	for _, key := range referencedKeys() {
		if !slices.Contains(keys, key) {
			t.Errorf("the connector uses %s, the catalog lacks it", key)
		}
	}
}

func catalogKeys(t *testing.T, file string) []string {
	t.Helper()
	raw, err := localeFS.ReadFile("locales/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.ID)
	}
	return keys
}

func referencedKeys() []string {
	connector := connectorWith(googleBase)
	keys := []string{connector.Kinds()[0].Help}
	for _, setting := range connector.Kinds()[0].Settings {
		keys = append(keys, setting.Help)
	}
	for _, spec := range connector.Operations() {
		keys = append(keys, spec.Help)
		for _, param := range spec.Params {
			keys = append(keys, param.Help)
		}
	}
	return append(keys, textKeys()...)
}

func textKeys() []string {
	return append([]string{
		"calendar.calendars.empty", "calendar.calendars.exposed", "calendar.calendars.hidden",
		"calendar.events.empty", "calendar.events.all_day", "calendar.events.untitled",
		"calendar.free.empty", "calendar.free.minutes", "calendar.data.snapshot",
		keyReminderDue, keyMeetingPrep, keyMeetingPrepLinked, keyPartialPrep, keyPartialPrepLinked, keyMailAbsent,
	}, errorKeys()...)
}

type keptSecrets map[string]string

func (k keptSecrets) Secret(_ context.Context, key string) (contracts.ConnectorSecret, error) {
	value, held := k[key]
	if !held {
		return contracts.ConnectorSecret{}, contracts.ErrConnectorSecretMissing
	}
	return contracts.NewConnectorSecret(value)
}

func (k keptSecrets) Replace(_ context.Context, key string, secret contracts.ConnectorSecret) error {
	k[key] = secret.Reveal()
	return nil
}

func TestTheCalendarOfCreateAndInviteIsAScopedPath(t *testing.T) {
	for _, spec := range connectorWith(googleBase).Operations() {
		if spec.Name != operationCreate && spec.Name != operationInvite && spec.Name != operationBook {
			continue
		}
		param, found := paramNamed(spec.Params, paramCalendar)
		if !found || param.Role != contracts.ParamScopedPath {
			t.Errorf("operation %s: calendar param %+v, want a scoped path so the host refuses hidden calendars", spec.Name, param)
		}
	}
}

func paramNamed(params []contracts.OperationParam, name string) (contracts.OperationParam, bool) {
	for _, param := range params {
		if param.Name == name {
			return param, true
		}
	}
	return contracts.OperationParam{}, false
}

func TestBookIsReservedToTheOperatorAndPassesTheContractValidation(t *testing.T) {
	connector := connectorWith(googleBase)
	if err := connector.Validate(); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	for _, spec := range connector.Operations() {
		if spec.Name != operationBook {
			continue
		}
		if spec.Effect != contracts.EffectAdmin || spec.Access().Level != contracts.LevelAdmin {
			t.Fatalf("book declares effect %v and access %+v, want admin only", spec.Effect, spec.Access())
		}
		if spec.Proposable {
			t.Fatal("book is proposable: an agent could propose the invitations")
		}
		return
	}
	t.Fatal("the connector declares no book operation")
}

type declaredOperation struct {
	name         string
	help         string
	resource     contracts.Resource
	effect       contracts.Effect
	proposable   bool
	maxDataBytes int64
	window       contracts.OccupationWindow
	params       []contracts.OperationParam
}

func describeOperation(spec contracts.OperationSpec) declaredOperation {
	described := declaredOperation{
		name:         spec.Name,
		help:         spec.Help,
		resource:     spec.Resource,
		effect:       spec.Effect,
		proposable:   spec.Proposable,
		maxDataBytes: spec.MaxDataBytes,
		params:       spec.Params,
	}
	if spec.Occupations != nil {
		described.window = *spec.Occupations
	}
	return described
}

func valueParam(name, help string, required bool) contracts.OperationParam {
	return contracts.OperationParam{Name: name, Help: help, Role: contracts.ParamValue, Required: required}
}

func TestTheConnectorDeclaresItsOperationsInTheirOrder(t *testing.T) {
	window := contracts.OccupationWindow{From: paramFrom, To: paramTo}
	scopedCalendar := contracts.OperationParam{Name: paramCalendar, Help: "calendar.param.calendar", Role: contracts.ParamScopedPath, Required: true}
	account := contracts.OperationParam{Name: paramAccount, Help: "calendar.param.account", Role: contracts.ParamTarget, Required: true}
	title := valueParam(paramTitle, "calendar.param.title", true)
	from := valueParam(paramFrom, "calendar.param.from", true)
	to := valueParam(paramTo, "calendar.param.to", true)
	zone := valueParam(paramZone, "calendar.param.zone", false)
	emails := valueParam(paramEmails, "calendar.param.emails", true)
	meeting := valueParam(paramMeeting, "calendar.param.meeting", true)
	session := valueParam(paramSession, "calendar.param.session", true)
	want := []declaredOperation{
		{
			name: operationCalendars, help: "calendar.op.calendars", resource: contracts.ResourceConnection, effect: contracts.EffectRead,
			params: []contracts.OperationParam{account},
		},
		{
			name: operationEvents, help: "calendar.op.events", resource: contracts.ResourceConnection, effect: contracts.EffectRead,
			maxDataBytes: maxEventsBytes, window: window, params: []contracts.OperationParam{account, from, to, zone},
		},
		{
			name: operationFree, help: "calendar.op.free", resource: contracts.ResourceConnection, effect: contracts.EffectRead,
			window: window, params: []contracts.OperationParam{account, from, to, zone, valueParam(paramMinutes, "calendar.param.minutes", true)},
		},
		{
			name: operationCreate, help: "calendar.op.create", resource: contracts.ResourceConnection, effect: contracts.EffectWrite, proposable: true,
			window: window, params: []contracts.OperationParam{account, scopedCalendar, title, from, to, zone},
		},
		{
			name: operationRemind, help: "calendar.op.remind", resource: contracts.ResourceConnection, effect: contracts.EffectWrite, proposable: true,
			params: []contracts.OperationParam{account, scopedCalendar, title, valueParam(paramAt, "calendar.param.at", true)},
		},
		{
			name: operationReminders, help: "calendar.op.reminders", resource: contracts.ResourceConnection, effect: contracts.EffectRead,
			params: []contracts.OperationParam{account},
		},
		{
			name: operationUnremind, help: "calendar.op.unremind", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			params: []contracts.OperationParam{account, valueParam(paramReminder, "calendar.param.reminder", true)},
		},
		{
			name: operationLink, help: "calendar.op.link", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			params: []contracts.OperationParam{account, meeting, session},
		},
		{
			name: operationUnlink, help: "calendar.op.unlink", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			params: []contracts.OperationParam{account, meeting, session},
		},
		{
			name: operationInvite, help: "calendar.op.invite", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			params: []contracts.OperationParam{account, scopedCalendar, valueParam(paramEvent, "calendar.param.event", true), emails},
		},
		{
			name: operationBook, help: "calendar.op.book", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			window: window, params: []contracts.OperationParam{account, scopedCalendar, title, from, to, zone, emails},
		},
		{
			name: operationInvitation, help: "calendar.op.invitation", resource: contracts.ResourceConnection, effect: contracts.EffectRead,
			params: []contracts.OperationParam{account, valueParam(paramUID, "calendar.param.uid", true), zone},
		},
		{
			name: operationRespond, help: "calendar.op.respond", resource: contracts.ResourceConnection, effect: contracts.EffectAdmin,
			params: []contracts.OperationParam{account, scopedCalendar, valueParam(paramUID, "calendar.param.uid", true), valueParam(paramAnswer, "calendar.param.answer", true)},
		},
	}
	specs := connectorWith(googleBase).Operations()
	if len(specs) != len(want) {
		t.Fatalf("the connector declares %d operations, want %d", len(specs), len(want))
	}
	for index, spec := range specs {
		got := fmt.Sprintf("%+v", describeOperation(spec))
		wanted := fmt.Sprintf("%+v", want[index])
		if got != wanted {
			t.Errorf("operation %d:\n got %s\nwant %s", index, got, wanted)
		}
	}
}
