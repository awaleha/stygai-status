package snapshot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/backup"
	"github.com/awaleha/stygai-status/internal/care"
	"github.com/awaleha/stygai-status/internal/docker"
	"github.com/awaleha/stygai-status/internal/healthchecks"
	"github.com/awaleha/stygai-status/internal/host"
	"github.com/awaleha/stygai-status/internal/immich"
	"github.com/awaleha/stygai-status/internal/pages"
	"github.com/awaleha/stygai-status/internal/system"
	"github.com/awaleha/stygai-status/internal/zfs"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestBuildOnePass(t *testing.T) {
	last := time.Date(2026, 12, 8, 16, 19, 56, 0, time.UTC)
	checks := []healthchecks.Check{{Name: "backup", UUID: "u1", Tags: "backup", Status: "up"}}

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

	var gotBackups, gotHistory, gotCare []healthchecks.Check

	b := NewBuilder("test", Deps{
		Checks: func(context.Context) ([]healthchecks.Check, error) {
			track("checks")
			return checks, nil
		},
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
		Backups: func(_ context.Context, list []healthchecks.Check) (backup.Stats, error) {
			track("backups")
			gotBackups = list
			return backup.Stats{LastSuccess: &last}, nil
		},
		History: func(_ context.Context, list []healthchecks.Check) (backup.History, error) {
			track("history")
			gotHistory = list
			return backup.History{Runs: 64, Streak: 3}, nil
		},
		Docker: func(context.Context) ([]docker.Container, error) {
			track("docker")
			return nil, nil
		},
		Care: func(_ context.Context, list []healthchecks.Check) (care.Stats, error) {
			track("care")
			gotCare = list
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
	}, testLogger())

	var gotRaw Raw
	b.Ticker = func(raw Raw) []TickerStory {
		gotRaw = raw
		return []TickerStory{{Key: "machine", Label: "machine", Items: []TickerItem{{Key: "cpu", Label: "cpu", Value: "4", Unit: "%"}}}}
	}

	snap := b.Build(context.Background())

	for _, name := range []string{"checks", "host", "system", "zfs", "backups", "history", "docker", "care", "library", "site"} {
		if count(name) != 1 {
			t.Errorf("%s called %d times, want 1", name, count(name))
		}
	}

	for name, got := range map[string][]healthchecks.Check{
		"backups": gotBackups,
		"history": gotHistory,
		"care":    gotCare,
	} {
		if len(got) != len(checks) {
			t.Errorf("%s got %d checks, want %d", name, len(got), len(checks))
			continue
		}
		if len(got) > 0 && &got[0] != &checks[0] {
			t.Errorf("%s got a different list than Checks returned", name)
		}
	}

	if gotRaw.Backups == nil || gotRaw.Backups.LastSuccess == nil {
		t.Fatalf("ticker raw backup_last_success missing: %+v", gotRaw.Backups)
	}
	if !gotRaw.Backups.LastSuccess.Equal(last) {
		t.Errorf("backup_last_success = %v, want %v", gotRaw.Backups.LastSuccess, last)
	}
	if snap.Empty() || len(snap.Ticker) != 1 {
		t.Fatalf("snapshot Empty=%v ticker=%d, want one story", snap.Empty(), len(snap.Ticker))
	}
}

func TestBuildChecksFailure(t *testing.T) {
	boom := errors.New("checks down")
	var careList []healthchecks.Check
	careCalls := 0
	backupsCalls := 0
	historyCalls := 0

	b := NewBuilder("test", Deps{
		Checks: func(context.Context) ([]healthchecks.Check, error) { return nil, boom },
		Host: func(context.Context) (host.Stats, error) {
			return host.Stats{}, nil
		},
		System: func() (system.Stats, error) {
			return system.Stats{}, nil
		},
		ZFS: func(context.Context) (zfs.Pool, error) {
			return zfs.Pool{}, nil
		},
		Backups: func(context.Context, []healthchecks.Check) (backup.Stats, error) {
			backupsCalls++
			return backup.Stats{}, backup.ErrNoChecks
		},
		History: func(context.Context, []healthchecks.Check) (backup.History, error) {
			historyCalls++
			return backup.History{}, backup.ErrNoChecks
		},
		Docker: func(context.Context) ([]docker.Container, error) {
			return nil, nil
		},
		Care: func(_ context.Context, list []healthchecks.Check) (care.Stats, error) {
			careList = list
			careCalls++
			g, o := 30, 20
			return care.Stats{GCertDays: &g, OCertDays: &o}, nil
		},
		Library: func(context.Context) (immich.Stats, error) {
			return immich.Stats{}, nil
		},
		Site: func(context.Context) (pages.Stats, error) {
			return pages.Stats{}, nil
		},
	}, testLogger())

	var hookRaw Raw
	b.Ticker = func(r Raw) []TickerStory {
		hookRaw = r
		return []TickerStory{{Key: "machine", Label: "machine"}}
	}
	snap := b.Build(context.Background())
	raw := hookRaw

	if snap.Empty() || len(snap.Ticker) != 1 {
		t.Errorf("snapshot Empty=%v ticker=%d, want one story", snap.Empty(), len(snap.Ticker))
	}
	if raw.Backups != nil || raw.History != nil {
		t.Errorf("checks failed but backups=%v history=%v, want both nil", raw.Backups, raw.History)
	}
	if raw.Care == nil {
		t.Fatal("care omitted, want cert facts to survive")
	}
	if raw.Care.GCertDays == nil || *raw.Care.GCertDays != 30 {
		t.Errorf("GCertDays = %v, want 30", raw.Care.GCertDays)
	}
	if raw.Care.OCertDays == nil || *raw.Care.OCertDays != 20 {
		t.Errorf("OCertDays = %v, want 20", raw.Care.OCertDays)
	}
	if raw.Care.ChecksUp != nil || raw.Care.ChecksTotal != nil {
		t.Errorf("ChecksUp/Total = %v/%v, want nil/nil", raw.Care.ChecksUp, raw.Care.ChecksTotal)
	}
	if careList != nil {
		t.Errorf("care received %d checks, want nil", len(careList))
	}
	if careCalls != 1 {
		t.Errorf("care called %d times, want 1", careCalls)
	}
	if backupsCalls != 0 || historyCalls != 0 {
		t.Errorf("checks failed but backups calls=%d history calls=%d, want 0", backupsCalls, historyCalls)
	}
}

func TestBuildChecksEmpty(t *testing.T) {
	checksCalls := 0
	var backupsNil, historyNil, careNil bool

	b := NewBuilder("test", Deps{
		Checks: func(context.Context) ([]healthchecks.Check, error) {
			checksCalls++
			return nil, nil
		},
		Host: func(context.Context) (host.Stats, error) {
			return host.Stats{}, nil
		},
		System: func() (system.Stats, error) {
			return system.Stats{}, nil
		},
		ZFS: func(context.Context) (zfs.Pool, error) {
			return zfs.Pool{}, nil
		},
		Backups: func(_ context.Context, list []healthchecks.Check) (backup.Stats, error) {
			backupsNil = list == nil
			return backup.Stats{}, backup.ErrNoChecks
		},
		History: func(_ context.Context, list []healthchecks.Check) (backup.History, error) {
			historyNil = list == nil
			return backup.History{}, backup.ErrNoChecks
		},
		Docker: func(context.Context) ([]docker.Container, error) {
			return nil, nil
		},
		Care: func(_ context.Context, list []healthchecks.Check) (care.Stats, error) {
			careNil = list == nil
			zero := 0
			return care.Stats{ChecksUp: &zero, ChecksTotal: &zero}, nil
		},
		Library: func(context.Context) (immich.Stats, error) {
			return immich.Stats{}, nil
		},
		Site: func(context.Context) (pages.Stats, error) {
			return pages.Stats{}, nil
		},
	}, testLogger())

	var hookRaw Raw
	b.Ticker = func(r Raw) []TickerStory {
		hookRaw = r
		return []TickerStory{{Key: "machine", Label: "machine"}}
	}
	snap := b.Build(context.Background())
	raw := hookRaw

	if snap.Empty() || len(snap.Ticker) != 1 {
		t.Errorf("snapshot Empty=%v ticker=%d, want one story", snap.Empty(), len(snap.Ticker))
	}
	if checksCalls != 1 {
		t.Errorf("Checks called %d times, want 1", checksCalls)
	}
	if backupsNil || historyNil || careNil {
		t.Errorf("nil list leaked into a collector: backups=%v history=%v care=%v",
			backupsNil, historyNil, careNil)
	}
	if raw.Care == nil {
		t.Fatal("care omitted")
	}
	if raw.Care.ChecksUp == nil || *raw.Care.ChecksUp != 0 {
		t.Errorf("ChecksUp = %v, want 0", raw.Care.ChecksUp)
	}
	if raw.Care.ChecksTotal == nil || *raw.Care.ChecksTotal != 0 {
		t.Errorf("ChecksTotal = %v, want 0", raw.Care.ChecksTotal)
	}
}

func TestSnapshotEmpty(t *testing.T) {
	cases := []struct {
		name string
		snap Snapshot
		want bool
	}{
		{"zero value", Snapshot{}, true},
		{"nil ticker", Snapshot{Schema: 2, Seq: 1}, true},
		{"empty ticker slice", Snapshot{Ticker: []TickerStory{}}, true},
		{"one story", Snapshot{Ticker: []TickerStory{{Key: "machine"}}}, false},
		{"story with no items", Snapshot{Ticker: []TickerStory{{Key: "machine", Items: nil}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snap.Empty(); got != tc.want {
				t.Errorf("Empty() = %v, want %v", got, tc.want)
			}
		})
	}
}

func okDeps(checks []healthchecks.Check) Deps {
	return Deps{
		Checks: func(context.Context) ([]healthchecks.Check, error) { return checks, nil },
		Host:   func(context.Context) (host.Stats, error) { return host.Stats{}, nil },
		System: func() (system.Stats, error) { return system.Stats{}, nil },
		ZFS:    func(context.Context) (zfs.Pool, error) { return zfs.Pool{}, nil },
		Backups: func(context.Context, []healthchecks.Check) (backup.Stats, error) {
			return backup.Stats{}, nil
		},
		History: func(context.Context, []healthchecks.Check) (backup.History, error) {
			return backup.History{}, nil
		},
		Docker:  func(context.Context) ([]docker.Container, error) { return nil, nil },
		Care:    func(context.Context, []healthchecks.Check) (care.Stats, error) { return care.Stats{}, nil },
		Library: func(context.Context) (immich.Stats, error) { return immich.Stats{}, nil },
		Site:    func(context.Context) (pages.Stats, error) { return pages.Stats{}, nil },
	}
}

func TestBuildNilTickerIsEmpty(t *testing.T) {
	b := NewBuilder("test", okDeps([]healthchecks.Check{}), testLogger())

	snap := b.Build(context.Background())

	if !snap.Empty() {
		t.Errorf("Empty() = false with nil Ticker hook, ticker=%+v", snap.Ticker)
	}
	if len(snap.Ticker) != 0 {
		t.Errorf("ticker = %+v, want empty", snap.Ticker)
	}
	if snap.Schema != 2 || snap.Seq != 1 || snap.Version != "test" {
		t.Errorf("envelope = schema %d seq %d version %q, want 2/1/test", snap.Schema, snap.Seq, snap.Version)
	}
	if snap.GeneratedAt.IsZero() {
		t.Error("GeneratedAt = zero, want set")
	}
}

func TestBuildTickerHookGetsRaw(t *testing.T) {
	checks := []healthchecks.Check{{Name: "backup", UUID: "u1", Tags: "backup", Status: "up"}}
	b := NewBuilder("test", okDeps(checks), testLogger())

	var got Raw
	b.Ticker = func(raw Raw) []TickerStory {
		got = raw
		return []TickerStory{{
			Key:   "machine",
			Label: "machine",
			Items: []TickerItem{{Key: "cpu", Label: "cpu", Value: "4", Unit: "%"}},
		}}
	}

	snap := b.Build(context.Background())

	if snap.Empty() || len(snap.Ticker) != 1 || snap.Ticker[0].Key != "machine" {
		t.Fatalf("ticker = %+v, want one machine story", snap.Ticker)
	}
	if snap.Ticker[0].Items[0].Key != "cpu" || snap.Ticker[0].Items[0].Value != "4" {
		t.Errorf("ticker item = %+v, want cpu=4", snap.Ticker[0].Items[0])
	}
	if got.Host == nil || got.System == nil || got.ZFS == nil {
		t.Errorf("raw host/system/zfs missing: %+v", got)
	}
	if !got.DockerOK {
		t.Error("raw DockerOK = false, want true")
	}
	if got.Backups == nil || got.History == nil {
		t.Errorf("raw backups=%v history=%v, want both set when checks exist", got.Backups, got.History)
	}
	if got.Care == nil || got.Library == nil || got.Site == nil {
		t.Errorf("raw care=%v library=%v site=%v, want all set", got.Care, got.Library, got.Site)
	}

	next := b.Build(context.Background())
	if next.Seq != 2 {
		t.Errorf("second Build Seq = %d, want 2", next.Seq)
	}
}
