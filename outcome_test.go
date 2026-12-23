package calendar

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func bookedAnswer(t *testing.T, writer http.ResponseWriter, kept bool) {
	t.Helper()
	win := testWindow(t)
	if kept {
		reply(t, writer, `{"items":[`+bookedJSON("kept1", win.from, win.to)+`]}`)
		return
	}
	reply(t, writer, `{"items":[]}`)
}

func bookAgainst(t *testing.T, answer func(writer http.ResponseWriter, request *http.Request), kept bool) error {
	t.Helper()
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/events") {
			bookedAnswer(t, writer, kept)
			return
		}
		if request.Method == http.MethodGet {
			reply(t, writer, `{"etag":"\"v1\"","id":"kept1","attendees":[]}`)
			return
		}
		answer(writer, request)
	})
	_, err := writing(bookCall)(t.Context(), service, bookCallFor(t, primaryCalendar))
	return err
}

func cutConnection(t *testing.T, writer http.ResponseWriter) {
	t.Helper()
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		t.Errorf("the test server cannot cut a connection")
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		t.Errorf("hijack: %v", err)
		return
	}
	if err := conn.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

func TestBookPatchRefusedIsNotUnknownAndPatchLostIsUnknown(t *testing.T) {
	refused := bookAgainst(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPatch {
			writer.WriteHeader(http.StatusBadRequest)
		}
	}, true)
	if errors.Is(refused, ErrOutcomeUnknown) || errors.Is(refused, contracts.ErrConnectorUnsent) {
		t.Fatalf("a refused PATCH: err = %v, want its own refusal", refused)
	}
	lost := bookAgainst(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodPatch {
			writer.WriteHeader(http.StatusInternalServerError)
		}
	}, true)
	if !errors.Is(lost, ErrOutcomeUnknown) {
		t.Fatalf("a PATCH lost after sending: err = %v, want ErrOutcomeUnknown", lost)
	}
}

func TestBookReadFailureDuringResumeIsUnsent(t *testing.T) {
	var writes atomic.Int32
	service := serve(t, func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method != http.MethodGet:
			writes.Add(1)
			writer.WriteHeader(http.StatusOK)
		case strings.HasSuffix(request.URL.Path, "/events"):
			bookedAnswer(t, writer, true)
		default:
			writer.WriteHeader(http.StatusInternalServerError)
		}
	})
	_, err := writing(bookCall)(t.Context(), service, bookCallFor(t, primaryCalendar))
	if !errors.Is(err, contracts.ErrConnectorUnsent) || errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrConnectorUnsent and not ErrOutcomeUnknown", err)
	}
	if writes.Load() != 0 {
		t.Fatalf("%d writes reached the service after a failed read", writes.Load())
	}
}
