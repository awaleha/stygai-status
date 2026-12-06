package system

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadInstalledAt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machine-id")
	if err := os.WriteFile(path, []byte("marker\n"), 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	want := time.Date(2026, time.February, 18, 19, 28, 49, 0, time.UTC)
	if err := os.Chtimes(path, want, want); err != nil {
		t.Fatalf("set marker times: %v", err)
	}

	t.Run("existing file", func(t *testing.T) {
		got := readInstalledAt(path)
		if got == nil {
			t.Fatal("readInstalledAt = nil, want the marker time")
		}
		if !got.Equal(want) {
			t.Errorf("readInstalledAt = %v, want %v", got, want)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		if got := readInstalledAt(filepath.Join(dir, "missing")); got != nil {
			t.Errorf("readInstalledAt(missing) = %v, want nil", got)
		}
	})
}
