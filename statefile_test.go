package calendar

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func permissionsOf(tb testing.TB, path string) fs.FileMode {
	tb.Helper()
	info, err := os.Stat(path)
	if err != nil {
		tb.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestTheStateIsReadableByItsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not keep Unix permissions")
	}
	state := filepath.Join(t.TempDir(), "calendar")
	if err := writeStateFileMakingDir(state, snapshotName, []byte("{}")); err != nil {
		t.Fatalf("write = %v", err)
	}
	if got := permissionsOf(t, state); got != 0o700 {
		t.Fatalf("state directory mode = %o, want 700", got)
	}
	if got := permissionsOf(t, filepath.Join(state, snapshotName)); got != 0o600 {
		t.Fatalf("state file mode = %o, want 600", got)
	}
}

func TestAWriteTightensAStateDirThatAlreadyExists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not keep Unix permissions")
	}
	state := filepath.Join(t.TempDir(), "calendar")
	if err := errors.Join(os.Mkdir(state, 0o755), os.Chmod(state, 0o755)); err != nil {
		t.Fatal(err)
	}
	if got := permissionsOf(t, state); got != 0o755 {
		t.Fatalf("state directory mode before the write = %o, want 755", got)
	}
	if err := writeStateFile(state, snapshotName, []byte("{}")); err != nil {
		t.Fatalf("write = %v", err)
	}
	if got := permissionsOf(t, state); got != 0o700 {
		t.Fatalf("state directory mode = %o, want 700", got)
	}
}

func stateRoot(tb testing.TB) *os.Root {
	tb.Helper()
	directory, err := os.OpenRoot(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		if err := directory.Close(); err != nil {
			tb.Error(err)
		}
	})
	if err := directory.WriteFile(snapshotName, []byte("previous"), stateFileMode); err != nil {
		tb.Fatal(err)
	}
	return directory
}

func stateIn(tb testing.TB, directory *os.Root) string {
	tb.Helper()
	raw, err := directory.ReadFile(snapshotName)
	if err != nil {
		tb.Fatal(err)
	}
	return string(raw)
}

func TestTheFileIsFlushedBeforeItReplacesTheStateAndTheDirectoryAfter(t *testing.T) {
	directory := stateRoot(t)
	var steps []string
	observed := realDisk()
	observed.flushFile = func(file *os.File) error {
		written, err := os.ReadFile(file.Name())
		steps = append(steps, "file "+string(written)+" over "+stateIn(t, directory))
		return err
	}
	observed.flushDirectory = func(*os.Root) error {
		steps = append(steps, "directory holding "+stateIn(t, directory))
		return nil
	}
	if err := observed.replaceInRoot(directory, snapshotName, []byte("next")); err != nil {
		t.Fatalf("write = %v", err)
	}
	if want := []string{"file next over previous", "directory holding next"}; !slices.Equal(steps, want) {
		t.Fatalf("flushes = %q, want %q", steps, want)
	}
}

func TestAFailureBeforeTheReplacementKeepsThePreviousStateAndNoTemporaryFile(t *testing.T) {
	failure := errors.New("disk refused the step")
	for name, refuse := range map[string]func(*stateDisk){
		"restricting the directory": func(disk *stateDisk) {
			disk.restrictDirectory = func(*os.Root) error { return failure }
		},
		"flushing the file": func(disk *stateDisk) {
			disk.flushFile = func(*os.File) error { return failure }
		},
		"closing the file": func(disk *stateDisk) {
			disk.closeFile = func(file *os.File) error { return errors.Join(file.Close(), failure) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory := stateRoot(t)
			refusing := realDisk()
			refuse(&refusing)
			if err := refusing.replaceInRoot(directory, snapshotName, []byte("next")); !errors.Is(err, failure) {
				t.Fatalf("write = %v, want %v", err, failure)
			}
			if got := stateIn(t, directory); got != "previous" {
				t.Fatalf("state after the failure = %q, want the previous one", got)
			}
			entries, err := os.ReadDir(directory.Name())
			if err != nil || len(entries) != 1 {
				t.Fatalf("state directory = %v, %v, want the state file alone", entries, err)
			}
		})
	}
}

func TestAFailedDirectoryFlushIsReportedWithTheNewStateInPlace(t *testing.T) {
	directory := stateRoot(t)
	failure := errors.New("disk refused the flush")
	refusing := realDisk()
	refusing.flushDirectory = func(*os.Root) error { return failure }
	if err := refusing.replaceInRoot(directory, snapshotName, []byte("next")); !errors.Is(err, failure) {
		t.Fatalf("write = %v, want %v", err, failure)
	}
	if got := stateIn(t, directory); got != "next" {
		t.Fatalf("state after a failed directory flush = %q, want the new one", got)
	}
}

func TestForgetKeepsAGenerationEvenBeforeAnyStateDirExists(t *testing.T) {
	config := syncConfig(t, filepath.Join(t.TempDir(), "connectors"))
	if err := (&syncer{}).forget(t.Context(), config); err != nil {
		t.Fatalf("forget = %v", err)
	}
	generation, err := readGeneration(config.Dir, config.Instance)
	if err != nil {
		t.Fatalf("generation: %v", err)
	}
	if generation != 1 {
		t.Fatalf("generation after a first forget = %d, want 1", generation)
	}
}
