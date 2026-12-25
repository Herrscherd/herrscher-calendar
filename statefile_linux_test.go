package calendar

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const largestFile = 1 << 20

func limitFileSize(tb testing.TB, size uint64) {
	tb.Helper()
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		tb.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: size, Max: before.Max}); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
			tb.Error(err)
		}
	})
}

func TestAWriteCutShortKeepsThePreviousStateAndNoTemporaryFile(t *testing.T) {
	state := t.TempDir()
	if err := writeStateFile(state, snapshotName, []byte("previous")); err != nil {
		t.Fatalf("first write = %v", err)
	}
	limitFileSize(t, largestFile)
	if err := writeStateFile(state, snapshotName, make([]byte, 2*largestFile)); !errors.Is(err, syscall.EFBIG) {
		t.Fatalf("write past the limit = %v, want %v", err, syscall.EFBIG)
	}
	kept, err := os.ReadFile(filepath.Join(state, snapshotName))
	if err != nil || string(kept) != "previous" {
		t.Fatalf("state after a write cut short = %d bytes, %v, want the previous one", len(kept), err)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 1 {
		t.Fatalf("state directory = %v, %v, want the state file alone", entries, err)
	}
}
