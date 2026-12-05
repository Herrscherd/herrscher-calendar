package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	syncEvery        = 15 * time.Minute
	maxSyncedEvents  = 500
	stateDirMode     = 0o700
	snapshotName     = "snapshot.json"
	generationSuffix = ".generation"
	stateFileMode    = 0o600
	syncTimeout      = 30 * time.Second
	staleAfter       = 2 * syncEvery
)

// ErrNoStateDir reports a connector given no directory to keep its state in.
var ErrNoStateDir = errors.New("the calendar connector was given no state directory")

type syncer struct {
	base string
	mu   sync.Mutex
}

type snapshot struct {
	SyncedAt time.Time  `json:"synced_at"`
	From     time.Time  `json:"from"`
	To       time.Time  `json:"to"`
	Complete bool       `json:"complete"`
	Events   []rawEvent `json:"events"`
}

func holds(_ context.Context, dir string, instance contracts.ConnectorName) (bool, error) {
	return exists(instanceDir(dir, instance))
}

func (s *syncer) forget(_ context.Context, config contracts.ConnectorConfig) error {
	if config.Dir == "" {
		return ErrNoStateDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	generation, err := readGeneration(config.Dir, config.Instance)
	if err != nil {
		return err
	}
	err = writeFileAtomically(config.Dir, generationName(config.Instance), []byte(strconv.FormatUint(generation+1, 10)))
	if err != nil {
		return err
	}
	return os.RemoveAll(instanceDir(config.Dir, config.Instance))
}

func (s *syncer) sync(ctx context.Context, config contracts.ConnectorConfig, secrets contracts.ConnectorSecrets) error {
	if config.Dir == "" {
		return ErrNoStateDir
	}
	started, err := s.currentGeneration(config)
	if err != nil {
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
	raws, fetchErr := account.rawEventsOfExposed(ctx, win)
	if fetchErr != nil && !errors.Is(fetchErr, ErrTooManyPages) {
		return fetchErr
	}
	snap := snapshot{SyncedAt: now, From: win.from, To: win.to}
	if fetchErr == nil {
		if _, validErr := convertRaws(raws, time.UTC); validErr != nil {
			return validErr
		}
		snap.Complete = len(raws) <= maxSyncedEvents
		snap.Events = raws[:min(len(raws), maxSyncedEvents)]
	}
	return s.writeIfUnforgotten(config, started, snap, fetchErr)
}

func (s *syncer) currentGeneration(config contracts.ConnectorConfig) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readGeneration(config.Dir, config.Instance)
}

func (s *syncer) writeIfUnforgotten(config contracts.ConnectorConfig, started uint64, snap snapshot, fetchErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := readGeneration(config.Dir, config.Instance)
	if err != nil {
		return err
	}
	if current != started {
		return nil
	}
	if err := writeSnapshot(instanceDir(config.Dir, config.Instance), snap); err != nil {
		return err
	}
	return fetchErr
}

func (s *service) eventsWithin(ctx context.Context, win window) (eventsReading, error) {
	events, err := s.eventsOfExposed(ctx, win)
	if err == nil {
		return eventsReading{events: events}, nil
	}
	if !errors.Is(err, ErrServiceUnreachable) {
		return eventsReading{}, err
	}
	snap, ok := s.coveringSnapshot(win, time.Now())
	if !ok {
		return eventsReading{}, err
	}
	events, err = snap.within(win)
	if err != nil {
		return eventsReading{}, err
	}
	return eventsReading{events: events, syncedAt: snap.SyncedAt, cached: true}, nil
}

func (s *service) coveringSnapshot(win window, now time.Time) (snapshot, bool) {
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

func (snap snapshot) within(win window) ([]calendarEvent, error) {
	converted, err := convertRaws(snap.Events, win.zone)
	if err != nil {
		return nil, err
	}
	events := []calendarEvent{}
	for index := range converted {
		if converted[index].End.After(win.from) && converted[index].Start.Before(win.to) {
			events = append(events, converted[index])
		}
	}
	return events, nil
}

func readSnapshotFile(root string) (snapshot, error) {
	raw, err := readInRoot(root, snapshotName)
	if err != nil {
		return snapshot{}, err
	}
	var snap snapshot
	err = json.Unmarshal(raw, &snap)
	return snap, err
}

func readGeneration(dir string, instance contracts.ConnectorName) (uint64, error) {
	raw, err := readInRoot(dir, generationName(instance))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(string(raw), 10, 64)
}

func readInRoot(root, name string) ([]byte, error) {
	directory, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	raw, readErr := directory.ReadFile(name)
	return raw, errors.Join(readErr, directory.Close())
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
	temp, createErr := os.CreateTemp(root, "state-*.tmp")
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

func generationName(instance contracts.ConnectorName) string {
	return instance.String() + generationSuffix
}
