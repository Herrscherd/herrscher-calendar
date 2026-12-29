package calendar

import (
	"context"
	"strings"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

func invitationOperations() []connector.Operation[*service] {
	return []connector.Operation[*service]{
		connector.NewOperation(connector.OperationSpec{
			Name: operationInvite, Help: "calendar.op.invite", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []connector.OperationParam{
				accountParam(),
				calendarParam(),
				{Name: paramEvent, Help: "calendar.param.event", Role: connector.ParamValue, Required: true},
				emailsParam(),
			},
		}, messaged(writing(inviteCall))),
		connector.NewOperation(connector.OperationSpec{
			Name: operationBook, Help: "calendar.op.book", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []connector.OperationParam{
				accountParam(), calendarParam(), titleParam(), fromParam(), toParam(), zoneParam(),
				emailsParam(),
			},
			Occupations: occupationsFromTo(),
		}, messaged(writing(bookCall))),
		connector.NewOperation(connector.OperationSpec{
			Name: operationInvitation, Help: "calendar.op.invitation", Resource: contracts.ResourceConnection, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{accountParam(), uidParam(), zoneParam()},
		}, messaged(invitationCall)).WithText(invitationText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationRespond, Help: "calendar.op.respond", Resource: contracts.ResourceConnection, Effect: contracts.EffectAdmin,
			Params: []connector.OperationParam{accountParam(), calendarParam(), uidParam(), answerParam()},
		}, messaged(writing(respondCall))).WithText(respondText),
	}
}

func inviteCall(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	calendar := call.Path(paramCalendar).String()
	event, _ := call.Value(paramEvent)
	raw, _ := call.Value(paramEmails)
	result, err := account.inviteAttendees(ctx, calendar, event, strings.Split(raw, ","))
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: result}, nil
}

func bookCall(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	win, err := readWindow(call)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	if call.OccupationsCapped {
		return connector.OperationOutput{}, ErrOccupationsCapped
	}
	title, _ := call.Value(paramTitle)
	raw, _ := call.Value(paramEmails)
	result, err := account.bookEvent(ctx, call.Path(paramCalendar).String(), title, win, call.Occupations, strings.Split(raw, ","))
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: result}, nil
}

func invitationCall(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	zone, err := readZone(call)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.invitation(ctx, uid, zone, time.Now())
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: result}, nil
}

func respondCall(ctx context.Context, account *service, call connector.OperationCall) (connector.OperationOutput, error) {
	raw, _ := call.Value(paramAnswer)
	answer, err := parseRSVP(raw)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	uid, _ := call.Value(paramUID)
	result, err := account.respond(ctx, call.Path(paramCalendar).String(), uid, answer, time.Now())
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Data: result}, nil
}

func uidParam() connector.OperationParam {
	return connector.OperationParam{Name: paramUID, Help: "calendar.param.uid", Role: connector.ParamValue, Required: true}
}

func answerParam() connector.OperationParam {
	return connector.OperationParam{Name: paramAnswer, Help: "calendar.param.answer", Role: connector.ParamValue, Required: true}
}

func emailsParam() connector.OperationParam {
	return connector.OperationParam{Name: paramEmails, Help: "calendar.param.emails", Role: connector.ParamValue, Required: true}
}
