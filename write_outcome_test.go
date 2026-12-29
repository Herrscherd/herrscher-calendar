package calendar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

type writeOperation struct {
	name string
	verb string
	run  func(context.Context, *service, connector.OperationCall) (connector.OperationOutput, error)
}

func writeOperations() []writeOperation {
	return []writeOperation{
		{name: operationCreate, verb: http.MethodPost, run: createEventCall},
		{name: operationInvite, verb: http.MethodPatch, run: inviteCall},
		{name: operationBook, verb: http.MethodPost, run: bookCall},
		{name: operationRespond, verb: http.MethodPatch, run: respondCall},
	}
}

func writeCallFor(t *testing.T, operation string) connector.OperationCall {
	t.Helper()
	call := bookCallFor(t, primaryCalendar)
	switch operation {
	case operationCreate:
		delete(call.Values, paramEmails)
	case operationInvite:
		call.Values = map[string]string{paramEvent: "ev1", paramEmails: "ana@example.com"}
	case operationRespond:
		call.Values = map[string]string{paramUID: "uid1@example.com", paramAnswer: answerYes}
	}
	return call
}

func answerReads(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	if strings.HasSuffix(request.URL.Path, "/events") {
		if request.URL.Query().Has("iCalUID") {
			reply(t, writer, `{"items":[`+invitationJSON+`]}`)
			return
		}
		reply(t, writer, `{"items":[]}`)
		return
	}
	reply(t, writer, `{"etag":"\"v1\"","id":"ev1","attendees":[]}`)
}

func runWrite(t *testing.T, operation writeOperation, write http.HandlerFunc) error {
	t.Helper()
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			answerReads(t, writer, request)
			return
		}
		if request.Method != operation.verb {
			t.Errorf("%s wrote with %s, want %s", operation.name, request.Method, operation.verb)
		}
		write(writer, request)
	})
	_, err := writing(operation.run)(t.Context(), service, writeCallFor(t, operation.name))
	return err
}

func wantUnsent(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, connector.ErrUnsent) || errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want connector.ErrUnsent and not ErrOutcomeUnknown", err)
	}
}

func wantUnknown(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrOutcomeUnknown) || errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("err = %v, want ErrOutcomeUnknown and not connector.ErrUnsent", err)
	}
}

func TestEveryWriteLostAfterSendingIsUnknown(t *testing.T) {
	losses := map[string]func(*testing.T, http.ResponseWriter){
		"5xx": func(_ *testing.T, writer http.ResponseWriter) {
			writer.WriteHeader(http.StatusServiceUnavailable)
		},
		"unreadable answer": func(t *testing.T, writer http.ResponseWriter) {
			t.Helper()
			reply(t, writer, `{"id":`)
		},
		"connection cut": cutConnection,
	}
	for _, operation := range writeOperations() {
		for name, lose := range losses {
			t.Run(operation.name+" "+name, func(t *testing.T) {
				wantUnknown(t, runWrite(t, operation, func(writer http.ResponseWriter, _ *http.Request) {
					lose(t, writer)
				}))
			})
		}
	}
}

type refusedStatus struct {
	status int
	want   error
}

func wantRefusedByTheService(t *testing.T, err error, refused refusedStatus) {
	t.Helper()
	if errors.Is(err, ErrOutcomeUnknown) || errors.Is(err, connector.ErrUnsent) {
		t.Fatalf("err = %v, a refused write is neither unknown nor unsent", err)
	}
	if refused.want != nil {
		if !errors.Is(err, refused.want) {
			t.Fatalf("err = %v, want %v", err, refused.want)
		}
		return
	}
	var serviceErr *ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.Status != refused.status {
		t.Fatalf("err = %v, want the service error with status %d", err, refused.status)
	}
}

func TestEveryWriteRefusedByTheServiceIsNeitherUnknownNorUnsent(t *testing.T) {
	refusals := []refusedStatus{
		{status: http.StatusBadRequest},
		{status: http.StatusPreconditionFailed, want: ErrEventChanged},
		{status: http.StatusTooManyRequests},
	}
	for _, operation := range writeOperations() {
		for _, refused := range refusals {
			t.Run(operation.name+" "+strconv.Itoa(refused.status), func(t *testing.T) {
				err := runWrite(t, operation, func(writer http.ResponseWriter, _ *http.Request) {
					writer.WriteHeader(refused.status)
				})
				wantRefusedByTheService(t, err, refused)
			})
		}
	}
}

func TestAWriteWhoseBodyCannotBeClosedAfterSendingIsUnknown(t *testing.T) {
	service := serve(t, func(writer http.ResponseWriter, _ *http.Request) {
		reply(t, writer, `{"id":"ev1"}`)
	})
	service.client = &http.Client{Transport: closeFailing{next: http.DefaultTransport}}
	var created googleEvent
	err := service.call(t.Context(), http.MethodPost, "/calendars/primary/events", nil, "", newEvent{Summary: bookTitle}, &created)
	wantUnknown(t, writeFailure(err))
}

type closeFailing struct {
	next http.RoundTripper
}

func (transport closeFailing) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	response.Body = unclosable{ReadCloser: response.Body}
	return response, nil
}

type unclosable struct {
	io.ReadCloser
}

func (body unclosable) Close() error {
	if err := body.ReadCloser.Close(); err != nil {
		return err
	}
	return errors.New("the connection could not be released")
}

func TestEveryWriteLostAfterSendingThroughTheDeclaredConnectorIsUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			answerReads(t, writer, request)
			return
		}
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	name := mustName(t, "perso")
	instance, err := connectorWith(server.URL).Build(t.Context(), connector.Config{
		Instance: name,
		Kind:     connectorWith(server.URL).Kinds()[0].Name,
		Settings: contracts.PluginConfig{Settings: map[string]string{settingClientID: "client", settingCalendars: primaryCalendar}},
		Dir:      t.TempDir(),
	}, tokenSecrets(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range writeOperations() {
		t.Run(operation.name, func(t *testing.T) {
			call := writeCallFor(t, operation.name)
			call.Target = name
			_, err := instance.Run(t.Context(), operation.name, call)
			wantUnknown(t, err)
		})
	}
}

func TestEveryWriteWhoseReadFailsIsUnsent(t *testing.T) {
	for _, operation := range writeOperations() {
		t.Run(operation.name, func(t *testing.T) {
			service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodGet {
					t.Errorf("%s reached the service after a failed read", request.Method)
				}
				writer.WriteHeader(http.StatusServiceUnavailable)
			})
			_, err := writing(operation.run)(t.Context(), service, writeCallFor(t, operation.name))
			wantUnsent(t, err)
		})
	}
}

func TestAWriteWhoseConnectionIsRefusedIsUnsent(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	service := newService(server.URL, tokenSecrets(t), []string{primaryCalendar})
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			err := writeFailure(service.call(t.Context(), method, "/calendars/primary/events", nil, "", nil, nil))
			wantUnsent(t, err)
			if !errors.Is(err, ErrServiceUnreachable) {
				t.Fatalf("err = %v, want ErrServiceUnreachable", err)
			}
		})
	}
}

func TestEveryDeclaredWriteWithoutATokenTellsTheHostNothingLeft(t *testing.T) {
	name := mustName(t, "perso")
	instance, err := connectorWith(googleBase).Build(t.Context(), connector.Config{
		Instance: name,
		Kind:     connectorWith(googleBase).Kinds()[0].Name,
		Settings: contracts.PluginConfig{Settings: map[string]string{settingClientID: "client", settingCalendars: primaryCalendar}},
		Dir:      t.TempDir(),
	}, keptSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range writeOperations() {
		t.Run(operation.name, func(t *testing.T) {
			call := writeCallFor(t, operation.name)
			call.Target = name
			_, err := instance.Run(t.Context(), operation.name, call)
			wantUnsent(t, err)
			if !errors.Is(err, connector.ErrSecretMissing) {
				t.Fatalf("err = %v, want connector.ErrSecretMissing", err)
			}
		})
	}
}
