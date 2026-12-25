package calendar

import (
	"context"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func invitationOperations() []contracts.Operation[*service] {
	return []contracts.Operation[*service]{
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationInvite, Help: "calendar.op.invite", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(),
				calendarParam(),
				{Name: paramEvent, Help: "calendar.param.event", Role: contracts.ParamValue, Required: true},
				emailsParam(),
			},
		}, messaged(writing(inviteCall))),
		contracts.NewOperation(contracts.OperationSpec{
			Name: operationBook, Help: "calendar.op.book", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []contracts.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
				emailsParam(),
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
	}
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

func invitationCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	zone, err := readZone(call)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.invitation(ctx, uid, zone, time.Now())
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func respondCall(ctx context.Context, account *service, call contracts.OperationCall) (contracts.OperationOutput, error) {
	raw, _ := call.Value(paramAnswer)
	answer, err := parseRSVP(raw)
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.respond(ctx, call.Path(paramCalendar).String(), uid, answer, time.Now())
	if err != nil {
		return contracts.OperationOutput{}, err
	}
	return contracts.OperationOutput{Data: result}, nil
}

func uidParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramUID, Help: "calendar.param.uid", Role: contracts.ParamValue, Required: true}
}

func answerParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramAnswer, Help: "calendar.param.answer", Role: contracts.ParamValue, Required: true}
}

func emailsParam() contracts.OperationParam {
	return contracts.OperationParam{Name: paramEmails, Help: "calendar.param.emails", Role: contracts.ParamValue, Required: true}
}
