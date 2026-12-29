package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const testInstance = "agenda"

func syncConfig(t *testing.T, dir string) connector.Config {
	t.Helper()
	name, err := contracts.ParseConnectorName(testInstance)
	if err != nil {
		t.Fatal(err)
	}
	return connector.Config{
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
	if snap.Complete {
		t.Fatal("a snapshot that dropped events is marked complete")
	}
}

func TestForgetErasesTheInstanceAndAdvancesItsGeneration(t *testing.T) {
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
	if _, err := os.Stat(filepath.Join(dir, testInstance)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("instance directory after forget: %v", err)
	}
	generation, err := readGeneration(dir, config.Instance)
	if err != nil {
		t.Fatalf("readGeneration = %v", err)
	}
	if generation != 1 {
		t.Fatalf("generation after one forget = %d, want 1", generation)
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
	held, err := holds(t.Context(), dir, config.Instance)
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

func TestHoldsNeverChangesTheState(t *testing.T) {
	var requests int
	calendarSync := eventsServer(t, 1, &requests)
	dir := t.TempDir()
	config := syncConfig(t, dir)
	if err := calendarSync.forget(t.Context(), config); err != nil {
		t.Fatalf("forget = %v", err)
	}
	before, err := readGeneration(dir, config.Instance)
	if err != nil {
		t.Fatalf("readGeneration = %v", err)
	}
	for range 2 {
		if _, holdsErr := holds(t.Context(), dir, config.Instance); holdsErr != nil {
			t.Fatalf("holds = %v", holdsErr)
		}
	}
	after, err := readGeneration(dir, config.Instance)
	if err != nil {
		t.Fatalf("readGeneration = %v", err)
	}
	if after != before {
		t.Fatalf("generation moved from %d to %d by holds", before, after)
	}
}

func TestAForgetDuringAnInFlightSyncWritesNothing(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		enterOnce.Do(func() { close(entered) })
		<-release
		reply(t, writer, `{"items":[]}`)
	}))
	t.Cleanup(server.Close)
	calendarSync := &syncer{base: server.URL}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	done := make(chan error, 1)
	go func() {
		done <- calendarSync.sync(t.Context(), config, tokenSecrets(t))
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the sync never reached the service")
	}
	if err := calendarSync.forget(t.Context(), config); err != nil {
		t.Fatalf("forget = %v", err)
	}
	held, err := holds(t.Context(), dir, config.Instance)
	if err != nil || held {
		t.Fatalf("holds after forget = %v, %v; want false", held, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("sync = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, testInstance, snapshotName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("snapshot written after a forget during the sync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, testInstance)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("instance directory recreated after a forget during the sync: %v", err)
	}
}

func TestAnEndlessSyncWritesAnIncompleteSnapshotAndReportsIt(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		reply(t, writer, `{"items":[],"nextPageToken":"more"}`)
	}))
	t.Cleanup(server.Close)
	calendarSync := &syncer{base: server.URL}
	dir := t.TempDir()
	config := syncConfig(t, dir)
	if err := calendarSync.sync(t.Context(), config, tokenSecrets(t)); !errors.Is(err, ErrTooManyPages) {
		t.Fatalf("sync = %v, want ErrTooManyPages", err)
	}
	snap := readSnapshot(t, filepath.Join(dir, testInstance))
	if snap.Complete || len(snap.Events) != 0 {
		t.Fatalf("snapshot of an endless listing = complete %v with %d events, want incomplete and empty", snap.Complete, len(snap.Events))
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
