package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

func spelledText(key string, params map[string]any) string {
	parts := []string{key}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		parts = append(parts, fmt.Sprintf("%s=%v", name, params[name]))
	}
	return strings.Join(parts, " ")
}

func TestEveryOperationWithATextRendersItsOwnAnswer(t *testing.T) {
	const meeting = `{"calendar":"primary","title":"Point","start":"2026-12-10T09:00:00Z","end":"2026-12-10T10:00:00Z"}`
	cases := []struct {
		name      string
		operation string
		data      string
		want      string
	}{
		{"calendars", operationCalendars, `[{"id":"primary","name":"Perso","exposed":true},{"id":"team","name":"Equipe"}]`, "Perso  primary  calendar.calendars.exposed\nEquipe  team  calendar.calendars.hidden"},
		{"events", operationEvents, `[` + meeting + `]`, "2026-12-10T09:00:00Z  2026-12-10T10:00:00Z  Point  primary"},
		{"free", operationFree, `[{"start":"2026-12-10T09:00:00Z","end":"2026-12-10T10:00:00Z","minutes":60}]`, "2026-12-10T09:00:00Z  2026-12-10T10:00:00Z  calendar.free.minutes Minutes=60"},
		{"create a new event", operationCreate, `{"event":` + meeting + `}`, "calendar.create.created Start=2026-12-10T09:00:00Z Title=Point"},
		{"create an event already there", operationCreate, `{"event":` + meeting + `,"kept":true}`, "calendar.create.kept Start=2026-12-10T09:00:00Z Title=Point"},
		{"remind", operationRemind, `{"title":"Point","at":"2026-12-10T09:00:00Z"}`, "calendar.remind.created At=2026-12-10T09:00:00Z Title=Point"},
		{"reminders", operationReminders, `[{"title":"Point","at":"2026-12-10T09:00:00Z","fired":true}]`, "calendar.reminders.line At=2026-12-10T09:00:00Z State=calendar.reminders.fired Title=Point"},
		{"unremind", operationUnremind, `{"title":"Point"}`, "calendar.unremind.removed Title=Point"},
		{"invitation", operationInvitation, `{"title":"Point","status":"cancelled"}`, "calendar.invitation.title Title=Point\ncalendar.invitation.cancelled"},
		{"respond", operationRespond, `{"response":"accepted","changed":true}`, "calendar.respond.written Response=calendar.response.accepted"},
	}
	conn := connectorWith(googleBase)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := conn.Text(tc.operation, connector.TextView{Data: json.RawMessage(tc.data), Text: spelledText})
			if err != nil {
				t.Fatalf("Text(%s): %v", tc.operation, err)
			}
			if got != tc.want {
				t.Fatalf("Text(%s) = %q, want %q", tc.operation, got, tc.want)
			}
		})
	}
}

func TestAnOperationWithoutATextLeavesItsDataToTheHost(t *testing.T) {
	for _, operation := range []string{operationLink, operationUnlink, operationInvite, operationBook} {
		if _, err := connectorWith(googleBase).Text(operation, connector.TextView{Text: spelledText}); !errors.Is(err, connector.ErrNoText) {
			t.Errorf("Text(%s) = %v, want ErrNoText", operation, err)
		}
	}
}

func TestEveryDeclaredOperationThatFailsNamesItsMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	conn := connectorWith(server.URL)
	name := mustName(t, "perso")
	instance, err := conn.Build(t.Context(), connector.Config{
		Instance: name,
		Kind:     conn.Kinds()[0].Name,
		Settings: contracts.PluginConfig{Settings: map[string]string{settingClientID: "client", settingCalendars: primaryCalendar}},
	}, tokenSecrets(t))
	if err != nil {
		t.Fatal(err)
	}
	call := bookCallFor(t, primaryCalendar)
	call.Target = name
	maps.Copy(call.Values, map[string]string{
		paramMinutes: "30", paramAt: "2026-12-10T09:00:00Z", paramReminder: "r1", paramMeeting: "m1", paramSession: "revue",
		paramEvent: "ev1", paramUID: "uid1@example.com", paramAnswer: answerYes,
	})
	want := map[string]string{
		operationCalendars: keyService, operationEvents: keyService, operationFree: keyService, operationCreate: keyService,
		operationInvite: keyService, operationBook: keyService, operationInvitation: keyService, operationRespond: keyService,
		operationRemind: keyStateDirMissing, operationReminders: keyStateDirMissing, operationUnremind: keyStateDirMissing,
		operationLink: keyStateDirMissing, operationUnlink: keyStateDirMissing,
	}
	for _, spec := range conn.Operations() {
		t.Run(spec.Name, func(t *testing.T) {
			_, err := instance.Run(t.Context(), spec.Name, call)
			var keyed keyedError
			if !errors.As(err, &keyed) || keyed.MessageKey() != want[spec.Name] {
				t.Fatalf("err = %v, want the message %s", err, want[spec.Name])
			}
		})
	}
}
