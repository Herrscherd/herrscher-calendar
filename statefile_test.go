package calendar

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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
