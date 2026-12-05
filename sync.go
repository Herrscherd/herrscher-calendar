package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	syncEvery       = 15 * time.Minute
	maxSyncedEvents = 500
	stateDirMode    = 0o700
	snapshotName    = "snapshot.json"
	forgottenSuffix = ".forgotten"
	stateFileMode   = 0o600
	syncTimeout     = 30 * time.Second
	staleAfter      = 2 * syncEvery
)

// ErrNoStateDir reports a connector given no directory to keep its state in.
var ErrNoStateDir = errors.New("the calendar connector was given no state directory")

type syncer struct {
	base string
	mu   sync.Mutex
}

type snapshot struct {
	SyncedAt time.Time       `json:"synced_at"`
	From     time.Time       `json:"from"`
	To       time.Time       `json:"to"`
	Complete bool            `json:"complete"`
	Events   []calendarEvent `json:"events"`
}

func (s *syncer) holds(_ context.Context, dir string, instance contracts.ConnectorName) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(tombstonePath(dir, instance)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return exists(instanceDir(dir, instance))
}

func (s *syncer) forget(_ context.Context, config contracts.ConnectorConfig) error {
	if config.Dir == "" {
		return ErrNoStateDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.WriteFile(tombstonePath(config.Dir, config.Instance), nil, stateFileMode); err != nil {
		return err
	}
	return os.RemoveAll(instanceDir(config.Dir, config.Instance))
}

func (s *syncer) sync(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) error {
	if config.Dir == "" {
		return ErrNoStateDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	forgotten, err := exists(tombstonePath(config.Dir, config.Instance))
	if err != nil || forgotten {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	account, err := newAccountService(s.base, config, secrets)
	if err != nil {
		return err
	}
	now := time.Now()
	win := window{from: now, to: now.Add(maxWindow), zone: time.UTC}
	events, err := account.eventsOfExposed(ctx, win)
	if err != nil {
		return err
	}
	sortEvents(events)
	kept := events[:min(len(events), maxSyncedEvents)]
	return writeSnapshot(instanceDir(config.Dir, config.Instance), snapshot{
		SyncedAt: now,
		From:     win.from,
		To:       win.to,
		Complete: len(events) <= maxSyncedEvents,
		Events:   kept,
	})
}

func (s *service) eventsWithin(ctx context.Context, win window) ([]calendarEvent, error) {
	if snap, ok := s.freshSnapshot(win, time.Now()); ok {
		return snap.overlapping(win), nil
	}
	return s.eventsOfExposed(ctx, win)
}

func (s *service) freshSnapshot(win window, now time.Time) (snapshot, bool) {
	if s.state == "" {
		return snapshot{}, false
	}
	snap, err := readSnapshotFile(s.state)
	if err != nil || !snap.covers(win, now) {
		return snapshot{}, false
	}
	return snap, true
}

func (snap snapshot) covers(win window, now time.Time) bool {
	age := now.Sub(snap.SyncedAt)
	fresh := age >= 0 && age <= staleAfter
	return snap.Complete && fresh && !win.from.Before(snap.From) && !win.to.After(snap.To)
}

func (snap snapshot) overlapping(win window) []calendarEvent {
	events := []calendarEvent{}
	for index := range snap.Events {
		event := snap.Events[index]
		if event.End.After(win.from) && event.Start.Before(win.to) {
			event.Start = event.Start.In(win.zone)
			event.End = event.End.In(win.zone)
			events = append(events, event)
		}
	}
	return events
}

func readSnapshotFile(root string) (snapshot, error) {
	raw, err := readInRoot(root, snapshotName)
	if err != nil {
		return snapshot{}, err
	}
	return decodeSnapshot(raw)
}

func readInRoot(root, name string) ([]byte, error) {
	directory, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	raw, readErr := directory.ReadFile(name)
	return raw, errors.Join(readErr, directory.Close())
}

func decodeSnapshot(raw []byte) (snapshot, error) {
	var snap snapshot
	err := json.Unmarshal(raw, &snap)
	return snap, err
}

func writeSnapshot(root string, snap snapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return writeFileAtomically(root, snapshotName, raw)
}

func writeFileAtomically(root, name string, raw []byte) error {
	if mkdirErr := os.MkdirAll(root, stateDirMode); mkdirErr != nil {
		return mkdirErr
	}
	temp, createErr := os.CreateTemp(root, "snapshot-*.tmp")
	if createErr != nil {
		return createErr
	}
	_, writeErr := temp.Write(raw)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	if renameErr := os.Rename(temp.Name(), filepath.Join(root, name)); renameErr != nil {
		return errors.Join(renameErr, os.Remove(temp.Name()))
	}
	return nil
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

func instanceDir(dir string, instance contracts.ConnectorName) string {
	return filepath.Join(dir, instance.String())
}

func tombstonePath(dir string, instance contracts.ConnectorName) string {
	return filepath.Join(dir, instance.String()+forgottenSuffix)
}
