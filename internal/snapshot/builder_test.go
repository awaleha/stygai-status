package snapshot

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/backup"
	"github.com/awaleha/stygai-status/internal/care"
	"github.com/awaleha/stygai-status/internal/docker"
	"github.com/awaleha/stygai-status/internal/host"
	"github.com/awaleha/stygai-status/internal/immich"
	"github.com/awaleha/stygai-status/internal/pages"
	"github.com/awaleha/stygai-status/internal/system"
	"github.com/awaleha/stygai-status/internal/zfs"
)

func TestBuildOnePass(t *testing.T) {
	last := time.Date(2026, 12, 8, 16, 19, 56, 0, time.UTC)
	calls := map[string]int{}
	var mu sync.Mutex
	track := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		calls[name]++
	}
	count := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return calls[name]
	}

	b := NewBuilder("test", Deps{
		Host: func(context.Context) (host.Stats, error) {
			track("host")
			return host.Stats{}, nil
		},
		System: func() (system.Stats, error) {
			track("system")
			return system.Stats{}, nil
		},
		ZFS: func(context.Context) (zfs.Pool, error) {
			track("zfs")
			return zfs.Pool{}, nil
		},
		Backups: func(context.Context) (backup.Stats, error) {
			track("backups")
			return backup.Stats{LastSuccess: &last}, nil
		},
		History: func(context.Context) (backup.History, error) {
			track("history")
			return backup.History{Runs: 64, Streak: 3}, nil
		},
		Docker: func(context.Context) ([]docker.Container, error) {
			track("docker")
			return nil, nil
		},
		Care: func(context.Context) (care.Stats, error) {
			track("care")
			return care.Stats{}, nil
		},
		Library: func(context.Context) (immich.Stats, error) {
			track("library")
			return immich.Stats{}, nil
		},
		Site: func(context.Context) (pages.Stats, error) {
			track("site")
			return pages.Stats{}, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	snap := b.Build(context.Background())

	for _, name := range []string{"host", "system", "zfs", "backups", "history", "docker", "care", "library", "site"} {
		if count(name) != 1 {
			t.Errorf("%s called %d times, want 1", name, count(name))
		}
	}
	if snap.Footer == nil || snap.Footer.BackupLastSuccess == nil {
		t.Fatalf("footer backup_last_success missing: %+v", snap.Footer)
	}
	if !snap.Footer.BackupLastSuccess.Equal(last) {
		t.Errorf("backup_last_success = %v, want %v", snap.Footer.BackupLastSuccess, last)
	}
}
