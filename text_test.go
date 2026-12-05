package calendar

import (
	"encoding/json"
	"fmt"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func noticeView(data, meta string) contracts.TextView {
	return contracts.TextView{
		Data: json.RawMessage(data),
		Meta: json.RawMessage(meta),
		Text: func(key string, params map[string]any) string {
			if at, ok := params["SyncedAt"]; ok {
				return key + " " + fmt.Sprint(at)
			}
			return key
		},
	}
}

func TestASnapshotAnswerLeadsWithItsAge(t *testing.T) {
	view := noticeView(`[]`, `{"source":"snapshot","synced_at":"2026-12-05T10:00:00Z"}`)
	text, err := eventsText(view)
	if err != nil {
		t.Fatalf("eventsText = %v", err)
	}
	want := "calendar.data.snapshot 2026-12-05T10:00:00Z\ncalendar.events.empty"
	if text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
	text, err = freeText(noticeView(`[]`, `{"source":"snapshot","synced_at":"2026-12-05T10:00:00Z"}`))
	if err != nil {
		t.Fatalf("freeText = %v", err)
	}
	if text != "calendar.data.snapshot 2026-12-05T10:00:00Z\ncalendar.free.empty" {
		t.Fatalf("free text = %q, want the notice before the empty answer", text)
	}
}

func TestALiveAnswerHasNoNotice(t *testing.T) {
	text, err := eventsText(noticeView(`[]`, ``))
	if err != nil {
		t.Fatalf("eventsText = %v", err)
	}
	if text != "calendar.events.empty" {
		t.Fatalf("text = %q, want the empty answer alone", text)
	}
}
