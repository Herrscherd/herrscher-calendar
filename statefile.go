package calendar

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"
)

const (
	stateDirMode  = 0o700
	stateFileMode = 0o600
)

type durability struct {
	flushFile      func(*os.File) error
	flushDirectory func(*os.Root) error
}

func onDisk() durability {
	return durability{flushFile: (*os.File).Sync, flushDirectory: syncDirectory}
}

func syncDirectory(directory *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	handle, err := directory.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(handle.Sync(), handle.Close())
}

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
	if err := directory.Chmod(".", stateDirMode); err != nil {
		return errors.Join(err, directory.Close())
	}
	return errors.Join(onDisk().replaceInRoot(directory, name, raw), directory.Close())
}

func writeStateFileMakingDir(state, name string, raw []byte) error {
	if err := os.MkdirAll(state, stateDirMode); err != nil {
		return err
	}
	return writeStateFile(state, name, raw)
}

func (d durability) replaceInRoot(directory *os.Root, name string, raw []byte) error {
	temp := name + "." + rand.Text() + ".tmp"
	file, err := directory.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, stateFileMode)
	if err != nil {
		return err
	}
	_, failure := file.Write(raw)
	if failure == nil {
		failure = d.flushFile(file)
	}
	failure = errors.Join(failure, file.Close())
	if failure == nil {
		failure = directory.Rename(temp, name)
	}
	if failure != nil {
		return errors.Join(failure, directory.Remove(temp))
	}
	return d.flushDirectory(directory)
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

func saveLedger[T any](state, name string, ledger T) error {
	raw, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	return writeStateFile(state, name, raw)
}
