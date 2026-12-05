package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const testInstance = "agenda"

func syncConfig(t *testing.T, dir string) contracts.ConnectorConfig {
	t.Helper()
	name, err := contracts.ParseConnectorName(testInstance)
	if err != nil {
		t.Fatal(err)
	}
	return contracts.ConnectorConfig{
		Instance: name,
		Kind:     kindGoogle,
		Settings: contracts.PluginConfig{Settings: map[string]string{settingClientID: "client.apps.example"}},
		Dir:      dir,
	}
}

func eventsServer(t *testing.T, count int, requests *int) *syncer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		*requests++
		start := time.Now().Add(time.Hour)
		items := make([]map[string]any, 0, count)
		for index := range count {
			items = append(items, map[string]any{
				"id":      fmt.Sprintf("event-%d", index),
				"summary": "meeting",
				"start":   map[string]string{"dateTime": start.Add(time.Duration(index) * time.Minute).Format(time.RFC3339)},
				"end":     map[string]string{"dateTime": start.Add(time.Duration(index)*time.Minute + time.Minute).Format(time.RFC3339)},
			})
		}
		if err := json.NewEncoder(writer).Encode(map[string]any{"items": items}); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return &syncer{base: server.URL}
}

func readSnapshot(t *testing.T, root string) snapshot {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, snapshotName))
	if err != nil {
		t.Fatal(err)
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestTheSyncKeepsAtMostMaxSyncedEvents(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, maxSyncedEvents+100, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	if err := calendarSync.sync(t.Context(), config, tokenSecrets(t)); err != nil {
		t.Fatalf("sync = %v", err)
	}
	snap := readSnapshot(t, filepath.Join(dir, testInstance))
	if len(snap.Events) != maxSyncedEvents {
		t.Fatalf("kept %d events, want %d: the quota counts only what is kept", len(snap.Events), maxSyncedEvents)
	}
}

func TestForgetErasesTheInstanceAndNoSyncFollows(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, 3, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	if err := calendarSync.sync(t.Context(), config, tokenSecrets(t)); err != nil {
		t.Fatalf("sync = %v", err)
	}
	if err := calendarSync.forget(t.Context(), config); err != nil {
		t.Fatalf("forget = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, testInstance)); !os.IsNotExist(err) {
		t.Fatalf("instance directory after forget: %v", err)
	}
	before := requests
	if err := calendarSync.sync(t.Context(), config, tokenSecrets(t)); err != nil {
		t.Fatalf("sync after forget = %v", err)
	}
	if requests != before {
		t.Fatalf("sync after forget called the service %d times", requests-before)
	}
	if _, err := os.Stat(filepath.Join(dir, testInstance)); !os.IsNotExist(err) {
		t.Fatalf("sync after forget recreated the instance directory: %v", err)
	}
}

func TestAnInstanceAddedAgainSyncsAgainAfterForget(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, 2, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	if err := calendarSync.forget(t.Context(), config); err != nil {
		t.Fatalf("forget = %v", err)
	}
	held, err := calendarSync.holds(t.Context(), dir, config.Instance)
	if err != nil || held {
		t.Fatalf("holds after forget = %v, %v; want false", held, err)
	}
	if err := calendarSync.sync(t.Context(), config, tokenSecrets(t)); err != nil {
		t.Fatalf("sync = %v", err)
	}
	if got := len(readSnapshot(t, filepath.Join(dir, testInstance)).Events); got != 2 {
		t.Fatalf("kept %d events after adding again, want 2", got)
	}
}

func TestTheSyncWithoutStateDirRefuses(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, 1, &requests)
	if err := calendarSync.sync(t.Context(), syncConfig(t, ""), tokenSecrets(t)); !errors.Is(err, ErrNoStateDir) {
		t.Fatalf("sync without dir = %v, want ErrNoStateDir", err)
	}
	if requests != 0 {
		t.Fatalf("sync without dir called the service %d times", requests)
	}
}
