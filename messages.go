package calendar

import (
	"context"
	"errors"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	keyAccessRefused       = "calendar.error.access_refused"
	keyUnreachable         = "calendar.error.unreachable"
	keyService             = "calendar.error.service"
	keyResponseTooLarge    = "calendar.error.response_too_large"
	keyResponseInvalid     = "calendar.error.response_invalid"
	keyTooManyPages        = "calendar.error.too_many_pages"
	keyCalendarHidden      = "calendar.error.calendar_hidden"
	keyWindowInvalid       = "calendar.error.window_invalid"
	keyLinkSession         = "calendar.error.link_session"
	keyWindowTooLong       = "calendar.error.window_too_long"
	keyZoneUnknown         = "calendar.error.zone_unknown"
	keyMinutesInvalid      = "calendar.error.minutes_invalid"
	keySettingInvalid      = "calendar.error.setting_invalid"
	keyStateDirMissing     = "calendar.error.state_dir_missing"
	keyNotFound            = "calendar.error.not_found"
	keyEventConflict       = "calendar.error.event_conflict"
	keyTitleInvalid        = "calendar.error.title_invalid"
	keyInviteeInvalid      = "calendar.error.invitee_invalid"
	keyAccessDenied        = "calendar.error.access_denied"
	keyEventChanged        = "calendar.error.event_changed"
	keyQuotaExceeded       = "calendar.error.quota_exceeded"
	keyEventUnversioned    = "calendar.error.event_unversioned"
	keyOccupationsCapped   = "calendar.error.occupations_capped"
	keyRemindAt            = "calendar.error.remind_at"
	keyRemindersFull       = "calendar.error.reminders_full"
	keyReminderDue         = "calendar.notice.reminder_due"
	keyOutcomeUnknown      = "calendar.error.outcome_unknown"
	keyInvitationNotFound  = "calendar.error.invitation_not_found"
	keyUIDInvalid          = "calendar.error.uid_invalid"
	keyAnswerInvalid       = "calendar.error.answer_invalid"
	keyNotParticipant      = "calendar.error.not_participant"
	keyEventCancelled      = "calendar.error.event_cancelled"
	keyEventPast           = "calendar.error.event_past"
	keyOrganizerSelf       = "calendar.error.organizer_self"
	keyAttendeesIncomplete = "calendar.error.attendees_incomplete"
	keyUIDAmbiguous        = "calendar.error.uid_ambiguous"
)

type messageError struct {
	cause  error
	key    string
	params map[string]any
}

func (e *messageError) Error() string {
	return e.cause.Error()
}

func (e *messageError) Unwrap() error {
	return e.cause
}

func (e *messageError) MessageKey() string {
	return e.key
}

func (e *messageError) MessageParams() map[string]any {
	return e.params
}

type messageMapping struct {
	cause error
	key   string
}

func messageMappings() []messageMapping {
	return []messageMapping{
		{ErrAccessRefused, keyAccessRefused},
		{ErrServiceUnreachable, keyUnreachable},
		{ErrResponseTooLarge, keyResponseTooLarge},
		{ErrResponseInvalid, keyResponseInvalid},
		{ErrTooManyPages, keyTooManyPages},
		{ErrCalendarHidden, keyCalendarHidden},
		{ErrWindowInvalid, keyWindowInvalid},
		{ErrWindowTooLong, keyWindowTooLong},
		{ErrZoneUnknown, keyZoneUnknown},
		{ErrMinutesInvalid, keyMinutesInvalid},
		{ErrCalendarSetting, keySettingInvalid},
		{ErrNoStateDir, keyStateDirMissing},
		{ErrNotFound, keyNotFound},
		{ErrEventConflict, keyEventConflict},
		{ErrTitleInvalid, keyTitleInvalid},
		{ErrInviteeInvalid, keyInviteeInvalid},
		{ErrAccessDenied, keyAccessDenied},
		{ErrEventChanged, keyEventChanged},
		{ErrQuotaExceeded, keyQuotaExceeded},
		{ErrEventUnversioned, keyEventUnversioned},
		{ErrOccupationsCapped, keyOccupationsCapped},
		{ErrRemindAt, keyRemindAt},
		{ErrRemindersFull, keyRemindersFull},
		{ErrPrepMinutes, keySettingInvalid},
		{ErrLinkSession, keyLinkSession},
		{ErrInvitationNotFound, keyInvitationNotFound},
		{ErrUIDInvalid, keyUIDInvalid},
		{ErrAnswerInvalid, keyAnswerInvalid},
		{ErrNotParticipant, keyNotParticipant},
		{ErrEventCancelled, keyEventCancelled},
		{ErrEventPast, keyEventPast},
		{ErrOrganizerSelf, keyOrganizerSelf},
		{ErrAttendeesIncomplete, keyAttendeesIncomplete},
		{ErrUIDAmbiguous, keyUIDAmbiguous},
	}
}

func withMessage(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrOutcomeUnknown) {
		return &messageError{cause: err, key: keyOutcomeUnknown}
	}
	var serviceErr *ServiceError
	if errors.As(err, &serviceErr) {
		return &messageError{cause: err, key: keyService, params: map[string]any{"Status": serviceErr.Status}}
	}
	for _, mapping := range messageMappings() {
		if errors.Is(err, mapping.cause) {
			return &messageError{cause: err, key: mapping.key}
		}
	}
	return err
}

func messaged(handler func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error)) func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		output, err := handler(ctx, account, call)
		return output, withMessage(err)
	}
}

func writing(handler func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error)) func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error) {
	return func(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
		output, err := handler(ctx, account, call)
		return output, writeFailure(err)
	}
}

func synced(handler func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets) error) func(context.Context, contracts.ConnectorConfig, contracts.ConnectorSecrets) error {
	return func(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) error {
		return withMessage(handler(ctx, config, secrets))
	}
}

func errorKeys() []string {
	keys := []string{keyService}
	for _, mapping := range messageMappings() {
		keys = append(keys, mapping.key)
	}
	return keys
}
