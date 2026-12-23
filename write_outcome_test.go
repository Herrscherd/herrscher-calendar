package calendar

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

type writeOperation struct {
	name string
	verb string
	run  func(context.Context, *service, contracts.OperationCall) (contracts.OperationOutput, error)
}

func writeOperations() []writeOperation {
	return []writeOperation{
		{name: operationCreate, verb: http.MethodPost, run: createEventCall},
		{name: operationInvite, verb: http.MethodPatch, run: inviteCall},
		{name: operationBook, verb: http.MethodPost, run: bookCall},
	}
}

func writeCallFor(t *testing.T, operation string) contracts.OperationCall {
	t.Helper()
	call := bookCallFor(t, primaryCalendar)
	switch operation {
	case operationCreate:
		delete(call.Values, paramEmails)
	case operationInvite:
		call.Values = map[string]string{paramEvent: "ev1", paramEmails: "ana@example.com"}
	}
	return call
}

func answerReads(t *testing.T, writer http.ResponseWriter, request *http.Request) {
	t.Helper()
	if strings.HasSuffix(request.URL.Path, "/events") {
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
	if !errors.Is(err, contracts.ErrConnectorUnsent) || errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrConnectorUnsent and not ErrOutcomeUnknown", err)
	}
}

func wantUnknown(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrOutcomeUnknown) || errors.Is(err, contracts.ErrConnectorUnsent) {
		t.Fatalf("err = %v, want ErrOutcomeUnknown and not ErrConnectorUnsent", err)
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

func TestEveryWriteRefusedByTheServiceIsNeitherUnknownNorUnsent(t *testing.T) {
	for _, operation := range writeOperations() {
		t.Run(operation.name, func(t *testing.T) {
			err := runWrite(t, operation, func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(http.StatusPreconditionFailed)
			})
			if !errors.Is(err, ErrEventChanged) || errors.Is(err, ErrOutcomeUnknown) || errors.Is(err, contracts.ErrConnectorUnsent) {
				t.Fatalf("err = %v, want ErrEventChanged alone", err)
			}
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
	instance, err := connectorWith().Build(t.Context(), contracts.ConnectorConfig{
		Instance: name,
		Kind:     connectorWith().Kinds()[0].Name,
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
			if !errors.Is(err, contracts.ErrConnectorSecretMissing) {
				t.Fatalf("err = %v, want ErrConnectorSecretMissing", err)
			}
		})
	}
}
