package calendar

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
)

const (
	stateDirMode  = 0o700
	stateFileMode = 0o600
)

func readStateFile(state, name string) ([]byte, error) {
	directory, err := os.OpenRoot(state)
	if err != nil {
		return nil, err
	}
	raw, readErr := directory.ReadFile(name)
	return raw, errors.Join(readErr, directory.Close())
}

func writeStateFile(state, name string, raw []byte) error {
	directory, err := os.OpenRoot(state)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoStateDir
	}
	if err != nil {
		return err
	}
	return errors.Join(replaceInRoot(directory, name, raw), directory.Close())
}

func writeStateFileMakingDir(state, name string, raw []byte) error {
	if err := os.MkdirAll(state, stateDirMode); err != nil {
		return err
	}
	return writeStateFile(state, name, raw)
}

func replaceInRoot(directory *os.Root, name string, raw []byte) error {
	temp := name + "." + rand.Text() + ".tmp"
	file, err := directory.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, stateFileMode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, directory.Remove(temp))
	}
	if err := directory.Rename(temp, name); err != nil {
		return errors.Join(err, directory.Remove(temp))
	}
	return nil
}

func loadLedger[T any](state, name string) (T, error) {
	var ledger, empty T
	raw, err := readStateFile(state, name)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return empty, err
	}
	return ledger, nil
}

func saveLedger(state, name string, ledger any) error {
	raw, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	return writeStateFile(state, name, raw)
}
