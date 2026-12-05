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
	if err := os.WriteFile(tombstonePath(config.Dir, config.Instance), nil, 0o600); err != nil {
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
	return writeSnapshot(instanceDir(config.Dir, config.Instance), snapshot{SyncedAt: now, From: win.from, To: win.to, Events: kept})
}

func writeSnapshot(root string, snap snapshot) (err error) {
	if err := os.MkdirAll(root, stateDirMode); err != nil {
		return err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(root, "snapshot-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temp.Name()))
		}
	}()
	if _, err := temp.Write(raw); err != nil {
		return errors.Join(err, temp.Close())
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(root, snapshotName))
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
