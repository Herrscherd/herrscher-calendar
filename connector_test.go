package calendar

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
)

const testClientID = "test-client.apps.example"

func TestTheConnectorPassesItsDeclarationCheck(t *testing.T) {
	connector := connectorWith(testClientID)
	connectortest.CheckConnectorDeclarations(t, connector)
	if err := contracts.ValidateFamily(connector.Family(), []string{"session", "agent"}, nil); err != nil {
		t.Fatalf("ValidateFamily = %v", err)
	}
}

func TestTheConnectorOnlyReadsAndNeverWrites(t *testing.T) {
	for _, spec := range connectorWith(testClientID).Operations() {
		if spec.Effect != contracts.EffectRead {
			t.Errorf("operation %s has effect %v, want read: the calendar connector creates nothing", spec.Name, spec.Effect)
		}
	}
	if got := len(connectorWith(testClientID).Operations()); got != 3 {
		t.Errorf("operations = %d, want 3 read operations", got)
	}
}

func TestTheGoogleKindSignsInWithOAuthOnTheReadOnlyScopes(t *testing.T) {
	kinds := connectorWith(testClientID).Kinds()
	if len(kinds) != 1 || kinds[0].Name != kindGoogle {
		t.Fatalf("kinds = %+v, want the single kind google", kinds)
	}
	kind := kinds[0]
	if kind.SignIn != contracts.SignInOAuth {
		t.Fatalf("sign in = %v, want oauth", kind.SignIn)
	}
	if kind.OAuth.ClientID != testClientID || kind.OAuth.AuthURL != googleAuthURL || kind.OAuth.TokenURL != googleExchangeURL {
		t.Fatalf("oauth endpoint = %+v", kind.OAuth)
	}
	want := []string{calendarListScope, eventsScope}
	if !slices.Equal(kind.OAuth.Scopes, want) {
		t.Fatalf("scopes = %q, want %q", kind.OAuth.Scopes, want)
	}
	for _, setting := range kind.Settings {
		if setting.Secret {
			t.Errorf("setting %s is secret: the OAuth token is the only secret of the kind", setting.Key)
		}
	}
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
	connector := connectorWith(testClientID)
	keys := []string{connector.Kinds()[0].Help, connector.Kinds()[0].Settings[0].Help}
	for _, spec := range connector.Operations() {
		keys = append(keys, spec.Help)
		for _, param := range spec.Params {
			keys = append(keys, param.Help)
		}
	}
	return append(keys, textKeys()...)
}

func textKeys() []string {
	return []string{
		"calendar.calendars.empty", "calendar.calendars.exposed", "calendar.calendars.hidden",
		"calendar.events.empty", "calendar.events.all_day", "calendar.events.untitled",
		"calendar.free.empty", "calendar.free.minutes",
	}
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
