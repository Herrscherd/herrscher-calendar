package calendar

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const invitationJSON = `{"id":"ev1","iCalUID":"uid1@example.com","etag":"\"v1\"","status":"confirmed","summary":"Revue","location":"Salle 3","organizer":{"email":"boss@example.com"},"start":{"dateTime":"2099-03-28T10:00:00+01:00"},"end":{"dateTime":"2099-03-28T11:00:00+01:00"},"attendees":[{"email":"ana@example.com","responseStatus":"accepted"},{"email":"me@example.com","responseStatus":"needsAction","self":true}]}`

func parisZone(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

func busyDuringInvitation(t *testing.T) string {
	t.Helper()
	zone := parisZone(t)
	return eventJSON("busy1", time.Date(2099, 3, 28, 10, 30, 0, 0, zone), time.Date(2099, 3, 28, 11, 30, 0, 0, zone))
}

func noWrite(t *testing.T) func(http.ResponseWriter, *http.Request) {
	t.Helper()
	return func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("%s reached the service, want no write", request.Method)
		writer.WriteHeader(http.StatusInternalServerError)
	}
}

func itemsWithUID(t *testing.T, listing string, query url.Values) string {
	t.Helper()
	if !query.Has("iCalUID") {
		return listing
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte("["+listing+"]"), &items); err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, item := range items {
		var identity struct {
			ICalUID string `json:"iCalUID"`
		}
		if err := json.Unmarshal(item, &identity); err != nil {
			t.Fatal(err)
		}
		if identity.ICalUID == query.Get("iCalUID") {
			kept = append(kept, string(item))
		}
	}
	return strings.Join(kept, ",")
}

func invitationCalendar(t *testing.T, listing string, onWrite func(http.ResponseWriter, *http.Request)) (*service, *[]recordedCall) {
	t.Helper()
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			reply(t, writer, `{"items":[`+itemsWithUID(t, listing, request.URL.Query())+`]}`)
			return
		}
		onWrite(writer, request)
	})
	return service, &calls
}

func patchesOf(calls []recordedCall) []recordedCall {
	var patches []recordedCall
	for _, call := range calls {
		if call.method == http.MethodPatch {
			patches = append(patches, call)
		}
	}
	return patches
}

func TestInvitationGivesTheEventItsAnswerAndTheBusyEventsThatOverlapIt(t *testing.T) {
	service, _ := invitationCalendar(t, invitationJSON+","+busyDuringInvitation(t), noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if view.Event != "ev1" || view.Organizer != "boss@example.com" || view.Response != "needsAction" || view.Location != "Salle 3" || view.Recurring {
		t.Fatalf("view = %+v, want the invitation with its organizer, location and answer", view)
	}
	if len(view.Conflicts) != 1 || view.Conflicts[0].ID != "busy1" {
		t.Fatalf("conflicts = %+v, want only busy1: the invitation itself is not a conflict", view.Conflicts)
	}
}

func TestInvitationWithoutAnOverlapHasNoConflict(t *testing.T) {
	service, _ := invitationCalendar(t, invitationJSON, noWrite(t))
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want none", view.Conflicts)
	}
}

func TestAnUnreadableAttendeeDoesNotPreventAnswering(t *testing.T) {
	listing := strings.Replace(invitationJSON, `"attendees":[`, `"attendees":[{"email":["unreadable"]},`, 1)
	service, calls := invitationCalendar(t, listing, func(writer http.ResponseWriter, _ *http.Request) { reply(t, writer, `{}`) })
	view, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now())
	if err != nil || view.Response != "needsAction" {
		t.Fatalf("view = %+v, %v, want the answer of the account", view, err)
	}
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if err != nil || !result.Changed || len(patchesOf(*calls)) != 1 {
		t.Fatalf("result = %+v, %v with %d patches, want the answer written", result, err, len(patchesOf(*calls)))
	}
}

func TestAnsweringWithoutAReadableEntryOfTheAccountIsRefusedAsUnreadable(t *testing.T) {
	unreadable := strings.Replace(invitationJSON, `"email":"me@example.com"`, `"email":["me@example.com"]`, 1)
	for name, listing := range map[string]string{
		"own entry unreadable": unreadable,
		"another entry unreadable": strings.NewReplacer(
			`"email":"ana@example.com"`, `"email":["ana@example.com"]`,
			`,{"email":"me@example.com","responseStatus":"needsAction","self":true}`, "",
		).Replace(invitationJSON),
		"truncated list": strings.Replace(unreadable, `"status":"confirmed",`, `"status":"confirmed","attendeesOmitted":true,`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			service, calls := invitationCalendar(t, listing, noWrite(t))
			_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
			if !errors.Is(err, ErrResponseInvalid) || len(patchesOf(*calls)) != 0 {
				t.Fatalf("err = %v with %d patches, want ErrResponseInvalid and no write", err, len(patchesOf(*calls)))
			}
		})
	}
}

func TestInvitationRefusesAnUnknownOrMalformedUID(t *testing.T) {
	service, _ := invitationCalendar(t, "", noWrite(t))
	if _, err := service.invitation(t.Context(), "uid1@example.com", parisZone(t), time.Now()); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("err = %v, want ErrInvitationNotFound", err)
	}
	if _, err := service.invitation(t.Context(), "uid 1", parisZone(t), time.Now()); !errors.Is(err, ErrUIDInvalid) {
		t.Fatalf("err = %v, want ErrUIDInvalid", err)
	}
}

func TestInvitationAndAnswerTextsSayWhatHappened(t *testing.T) {
	view := connector.TextView{Text: func(key string, _ map[string]any) string { return key }}
	view.Data = json.RawMessage(`{"Title":"Revue","Response":"needsAction","Recurring":true,"Conflicts":[]}`)
	text, err := invitationText(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"calendar.invitation.no_conflict", "calendar.invitation.series", "calendar.invitation.response"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text = %q, want it to say %q", text, want)
		}
	}
	view.Data = json.RawMessage(`{"Response":"accepted","Changed":false}`)
	text, err = respondText(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "calendar.respond.unchanged") {
		t.Fatalf("text = %q, want the unchanged answer", text)
	}
}

func TestRespondChangesOnlyTheAccountsOwnAnswerWithItsEtag(t *testing.T) {
	service, calls := invitationCalendar(t, invitationJSON, func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("If-Match"); got != `"v1"` {
			t.Errorf("If-Match = %q, want the etag read", got)
		}
		reply(t, writer, `{}`)
	})
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.Response != "accepted" || result.Event != "ev1" {
		t.Fatalf("result = %+v, want the answer written", result)
	}
	patches := patchesOf(*calls)
	if len(patches) != 1 {
		t.Fatalf("patches = %d, want one", len(patches))
	}
	patch := patches[0]
	if !strings.HasSuffix(patch.path, "/events/ev1") || !strings.Contains(patch.query, "sendUpdates=all") {
		t.Fatalf("patch = %+v, want the event with sendUpdates=all", patch)
	}
	if want := `{"attendeesOmitted":true,"attendees":[{"email":"me@example.com","responseStatus":"accepted","self":true}]}`; patch.body != want {
		t.Fatalf("body = %s, want only the account's own entry: %s", patch.body, want)
	}
}

func TestRespondWithATruncatedListSendsOnlyTheAccountsEntry(t *testing.T) {
	listing := strings.Replace(invitationJSON, `"status":"confirmed",`, `"status":"confirmed","attendeesOmitted":true,`, 1)
	listing = strings.Replace(listing, `{"email":"ana@example.com","responseStatus":"accepted"},`, "", 1)
	service, calls := invitationCalendar(t, listing, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{}`)
	})
	if _, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0)); err != nil {
		t.Fatal(err)
	}
	patches := patchesOf(*calls)
	if len(patches) != 1 || patches[0].body != `{"attendeesOmitted":true,"attendees":[{"email":"me@example.com","responseStatus":"accepted","self":true}]}` {
		t.Fatalf("patches = %+v, want one patch holding only the account", patches)
	}
}

func TestRespondRefusesATruncatedListThatDoesNotShowTheAccount(t *testing.T) {
	listing := strings.Replace(invitationJSON, `"status":"confirmed",`, `"status":"confirmed","attendeesOmitted":true,`, 1)
	listing = strings.Replace(listing, `,{"email":"me@example.com","responseStatus":"needsAction","self":true}`, "", 1)
	service, calls := invitationCalendar(t, listing, noWrite(t))
	_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if !errors.Is(err, ErrAttendeesIncomplete) || len(patchesOf(*calls)) != 0 {
		t.Fatalf("err = %v with %d patches, want ErrAttendeesIncomplete and no write", err, len(patchesOf(*calls)))
	}
}

func TestInviteRefusesAListItCannotWriteBackBeforeAnyWrite(t *testing.T) {
	for name, refusal := range map[string]struct {
		event string
		want  error
	}{
		"truncated list":      {strings.Replace(invitationJSON, `"status":"confirmed",`, `"status":"confirmed","attendeesOmitted":true,`, 1), ErrAttendeesIncomplete},
		"unreadable attendee": {strings.Replace(invitationJSON, `"attendees":[`, `"attendees":[{"email":["unreadable"]},`, 1), ErrResponseInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []recordedCall
			service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
				if request.Method == http.MethodGet {
					reply(t, writer, refusal.event)
					return
				}
				t.Errorf("%s reached the service, want no write", request.Method)
			})
			_, err := service.inviteAttendees(t.Context(), primaryCalendar, "ev1", []string{"zoe@example.com"})
			if !errors.Is(err, refusal.want) || len(patchesOf(calls)) != 0 {
				t.Fatalf("err = %v with calls %+v, want %v before any write", err, calls, refusal.want)
			}
		})
	}
}

func TestRespondWithTheAnswerAlreadyGivenWritesNothing(t *testing.T) {
	listing := strings.Replace(invitationJSON, `"responseStatus":"needsAction","self":true`, `"responseStatus":"accepted","self":true`, 1)
	service, calls := invitationCalendar(t, listing, noWrite(t))
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if result.Changed || len(patchesOf(*calls)) != 0 {
		t.Fatalf("result = %+v with calls %+v, want no write", result, *calls)
	}
}

func TestRespondRefusesTheCasesWhereThereIsNothingToAnswer(t *testing.T) {
	before := paris(t, 27, 0, 0)
	after := time.Date(2100, 1, 1, 0, 0, 0, 0, parisZone(t))
	cases := []struct {
		name    string
		listing string
		now     time.Time
		want    error
	}{
		{"cancelled", strings.Replace(invitationJSON, `"status":"confirmed"`, `"status":"cancelled"`, 1), before, ErrEventCancelled},
		{"organized by the account", strings.Replace(invitationJSON, `"organizer":{"email":"boss@example.com"}`, `"organizer":{"email":"me@example.com","self":true}`, 1), before, ErrOrganizerSelf},
		{"not an invitee", strings.Replace(invitationJSON, `,{"email":"me@example.com","responseStatus":"needsAction","self":true}`, "", 1), before, ErrNotParticipant},
		{"already over", invitationJSON, after, ErrEventPast},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, calls := invitationCalendar(t, tc.listing, noWrite(t))
			_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpNo, tc.now)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(patchesOf(*calls)) != 0 {
				t.Fatalf("calls = %+v, want no write", *calls)
			}
		})
	}
}

func TestRespondRefusedByAChangedEtagSendsOnePatchAndOverwritesNothing(t *testing.T) {
	service, calls := invitationCalendar(t, invitationJSON, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusPreconditionFailed)
	})
	_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if !errors.Is(err, ErrEventChanged) || errors.Is(writeFailure(err), ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrEventChanged and a certain refusal", err)
	}
	if n := len(patchesOf(*calls)); n != 1 {
		t.Fatalf("patches = %d, want exactly one", n)
	}
}

func TestRespondRelaunchedAfterAnUnknownOutcomeFindsTheAnswerGivenAndRewritesNothing(t *testing.T) {
	kept := false
	var calls []recordedCall
	service := recordCalls(t, &calls, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			listing := invitationJSON
			if kept {
				listing = strings.Replace(invitationJSON, `"responseStatus":"needsAction","self":true`, `"responseStatus":"accepted","self":true`, 1)
			}
			reply(t, writer, `{"items":[`+listing+`]}`)
			return
		}
		kept = true
		writer.WriteHeader(http.StatusServiceUnavailable)
	})
	_, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	wantUnknown(t, writeFailure(err))
	result, err := service.respond(t.Context(), primaryCalendar, "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if result.Changed || len(patchesOf(calls)) != 1 {
		t.Fatalf("relaunch result = %+v with %d patches, want no second write", result, len(patchesOf(calls)))
	}
}

func TestRespondHidesACalendarTheInstanceDoesNotExpose(t *testing.T) {
	service, calls := invitationCalendar(t, invitationJSON, noWrite(t))
	_, err := service.respond(t.Context(), "other@example.com", "uid1@example.com", rsvpYes, paris(t, 27, 0, 0))
	if !errors.Is(err, ErrCalendarHidden) || len(*calls) != 0 {
		t.Fatalf("err = %v with calls %+v, want ErrCalendarHidden before any call", err, *calls)
	}
}

func TestAnswerAndUIDAreValidatedAtTheBoundary(t *testing.T) {
	if _, err := parseRSVP("maybe"); !errors.Is(err, ErrAnswerInvalid) {
		t.Fatalf("parseRSVP(maybe) = %v, want ErrAnswerInvalid", err)
	}
	if answer, err := parseRSVP(answerNo); err != nil || answer != rsvpNo {
		t.Fatalf("parseRSVP(no) = %v, %v, want rsvpNo", answer, err)
	}
	for _, raw := range []string{"", "a b", "a\tb", strings.Repeat("u", maxUIDBytes+1)} {
		if _, err := parseUID(raw); !errors.Is(err, ErrUIDInvalid) {
			t.Fatalf("parseUID(%q) = %v, want ErrUIDInvalid", raw, err)
		}
	}
	if uid, err := parseUID("uid1@example.com"); err != nil || uid != "uid1@example.com" {
		t.Fatalf("parseUID(valid) = %q, %v", uid, err)
	}
}

func TestRespondIsAnAdminOperationNoAgentCanPropose(t *testing.T) {
	spec, found := Connector().Operation(operationRespond)
	if !found {
		t.Fatal("respond is not declared")
	}
	if spec.Proposable || spec.Effect != contracts.EffectAdmin {
		t.Fatalf("respond is proposable=%v effect=%v, want a non-proposable admin operation", spec.Proposable, spec.Effect)
	}
}
