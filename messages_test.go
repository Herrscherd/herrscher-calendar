package calendar

import (
	"context"
	"errors"
	"slices"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

type keyedError interface {
	MessageKey() string
	MessageParams() map[string]any
}

func TestEveryTypedErrorKeepsItsCauseAndNamesACatalogKey(t *testing.T) {
	causes := []error{
		ErrAccessRefused, ErrServiceUnreachable, ErrResponseTooLarge, ErrResponseInvalid,
		ErrTooManyPages, ErrCalendarHidden, ErrWindowInvalid, ErrWindowTooLong,
		ErrZoneUnknown, ErrMinutesInvalid, ErrCalendarSetting,
		ErrNotFound, ErrEventConflict, ErrTitleInvalid, ErrInviteeInvalid, ErrAccessDenied, ErrEventChanged, ErrQuotaExceeded, ErrEventUnversioned,
		ErrOccupationsCapped, ErrRemindAt, ErrRemindersFull,
		ErrInvitationNotFound, ErrUIDInvalid, ErrAnswerInvalid, ErrNotParticipant, ErrEventCancelled, ErrEventPast, ErrOrganizerSelf,
		ErrAttendeesIncomplete, ErrUIDAmbiguous,
	}
	catalog := catalogKeys(t, "en.json")
	for _, cause := range causes {
		wrapped := withMessage(cause)
		if !errors.Is(wrapped, cause) {
			t.Errorf("wrapped %v loses its cause", cause)
		}
		if wrapped.Error() != cause.Error() {
			t.Errorf("wrapped text %q differs from %q", wrapped.Error(), cause.Error())
		}
		keyed, ok := wrapped.(keyedError)
		if !ok {
			t.Fatalf("wrapped %v carries no message key", cause)
		}
		if !slices.Contains(catalog, keyed.MessageKey()) {
			t.Errorf("key %s of %v is not in the catalog", keyed.MessageKey(), cause)
		}
	}
}

func TestTheServiceErrorCarriesItsStatusAsParameter(t *testing.T) {
	cause := &ServiceError{Status: 503}
	wrapped := withMessage(cause)
	var serviceErr *ServiceError
	if !errors.As(wrapped, &serviceErr) || serviceErr.Status != 503 {
		t.Fatalf("wrapped = %v, want the ServiceError with status 503", wrapped)
	}
	keyed, ok := wrapped.(keyedError)
	if !ok {
		t.Fatal("the service error carries no message key")
	}
	if keyed.MessageKey() != keyService || keyed.MessageParams()["Status"] != 503 {
		t.Fatalf("key %s params %v, want %s with Status 503", keyed.MessageKey(), keyed.MessageParams(), keyService)
	}
}

func TestAnErrorWithoutAKeyIsReturnedUnchanged(t *testing.T) {
	plain := errors.New("unrelated")
	if _, keyed := withMessage(plain).(keyedError); keyed {
		t.Fatal("an error without a message key was wrapped")
	}
	if withMessage(nil) != nil {
		t.Fatal("nil was wrapped")
	}
}

func TestAnOperationReturnsItsErrorWithTheMessageKey(t *testing.T) {
	failing := func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error) {
		return contracts.OperationOutput{}, ErrTooManyPages
	}
	_, err := messaged(failing)(t.Context(), nil, contracts.OperationCall{})
	if !errors.Is(err, ErrTooManyPages) {
		t.Fatalf("err = %v, want ErrTooManyPages", err)
	}
	keyed, ok := err.(keyedError)
	if !ok || keyed.MessageKey() != keyTooManyPages {
		t.Fatalf("err = %v, want the key %s", err, keyTooManyPages)
	}
}

func TestAMissingStateDirNamesItsCatalogKey(t *testing.T) {
	var keyed *messageError
	if !errors.As(synced(func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets) error {
		return ErrNoStateDir
	})(t.Context(), contracts.ConnectorConfig{}, nil), &keyed) {
		t.Fatal("a sync without state directory carries no message key")
	}
	if keyed.MessageKey() != keyStateDirMissing {
		t.Fatalf("key = %q, want %q", keyed.MessageKey(), keyStateDirMissing)
	}
	if !errors.Is(keyed, ErrNoStateDir) {
		t.Fatal("the message error no longer wraps ErrNoStateDir")
	}
}
