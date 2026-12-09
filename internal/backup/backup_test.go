package backup

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/healthchecks"
)

func ptrTime(t time.Time) *time.Time { return &t }

func checkNames(checks []healthchecks.Check) []string {
	names := make([]string, len(checks))
	for i, c := range checks {
		names[i] = c.Name
	}
	return names
}

func TestSelect(t *testing.T) {
	checks := []healthchecks.Check{
		{Name: "a", Tags: "backup restic", Status: "up"},
		{Name: "b", Tags: "zfs backup", Status: "up"},
		{Name: "c", Tags: "restic", Status: "up"},
		{Name: "d", Tags: "backup-style", Status: "up"},
		{Name: "e", Tags: "backup backup", Status: "up"},
		{Name: "f", Tags: "BAKUP backup", Status: "up"},
		{Name: "g", Tags: "  backup \t restic ", Status: "up"},
		{Name: "p", Tags: "backup", Status: "paused"},
	}

	got := Select(checks, Tag)
	want := []string{"a", "b", "e", "f", "g"}
	if !slices.Equal(checkNames(got), want) {
		t.Errorf("Select = %v, want %v", checkNames(got), want)
	}
}

func TestLatestSuccess(t *testing.T) {
	older := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 12, 8, 16, 19, 56, 0, time.UTC)

	t.Run("newest non-nil wins regardless of order", func(t *testing.T) {
		checks := []healthchecks.Check{
			{Name: "older", LastPing: &older},
			{Name: "never", LastPing: nil},
			{Name: "newest", LastPing: &newest},
		}
		got := latestSuccess(checks)
		if got == nil || !got.Equal(newest) {
			t.Errorf("latestSuccess = %v, want %v", got, newest)
		}
	})

	t.Run("nil members are skipped", func(t *testing.T) {
		checks := []healthchecks.Check{
			{Name: "never", LastPing: nil},
			{Name: "older", LastPing: &older},
			{Name: "never2", LastPing: nil},
		}
		got := latestSuccess(checks)
		if got == nil || !got.Equal(older) {
			t.Errorf("latestSuccess = %v, want %v", got, older)
		}
	})

	t.Run("all nil", func(t *testing.T) {
		if got := latestSuccess([]healthchecks.Check{{}, {LastPing: nil}}); got != nil {
			t.Errorf("latestSuccess = %v, want nil", got)
		}
	})

	t.Run("empty set", func(t *testing.T) {
		if got := latestSuccess(nil); got != nil {
			t.Errorf("latestSuccess = %v, want nil", got)
		}
	})
}

func TestDepsCollect(t *testing.T) {
	older := time.Date(2026, 12, 8, 7, 30, 0, 0, time.UTC)
	newest := time.Date(2026, 12, 8, 16, 19, 56, 0, time.UTC)

	t.Run("selects the set, latest success, one list call", func(t *testing.T) {
		calls := 0
		d := Deps{List: func(context.Context) ([]healthchecks.Check, error) {
			calls++
			return []healthchecks.Check{
				{Name: "a", Tags: "backup", Status: "up", LastPing: &older},
				{Name: "b", Tags: "zfs backup", Status: "up", LastPing: &newest},
				{Name: "c", Tags: "restic", Status: "up", LastPing: &newest},
				{Name: "p", Tags: "backup", Status: "paused", LastPing: &newest},
				{Name: "n", Tags: "backup", Status: "up"},
			}, nil
		}}

		st, err := d.Collect(context.Background())
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if calls != 1 {
			t.Errorf("List calls = %d, want 1", calls)
		}
		if want := []string{"a", "b", "n"}; !slices.Equal(checkNames(st.Checks), want) {
			t.Errorf("Checks = %v, want %v", checkNames(st.Checks), want)
		}
		if st.LastSuccess == nil || !st.LastSuccess.Equal(newest) {
			t.Errorf("LastSuccess = %v, want %v", st.LastSuccess, newest)
		}
	})

	t.Run("list error is wrapped", func(t *testing.T) {
		d := Deps{List: func(context.Context) ([]healthchecks.Check, error) {
			return nil, healthchecks.ErrNotConfigured
		}}
		if _, err := d.Collect(context.Background()); !errors.Is(err, healthchecks.ErrNotConfigured) {
			t.Errorf("err = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("empty set", func(t *testing.T) {
		d := Deps{List: func(context.Context) ([]healthchecks.Check, error) {
			return []healthchecks.Check{{Name: "c", Tags: "restic", Status: "up"}}, nil
		}}
		if _, err := d.Collect(context.Background()); !errors.Is(err, ErrNoChecks) {
			t.Errorf("err = %v, want ErrNoChecks", err)
		}
	})
}

func TestHistoryCollect(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	t.Run("counts successes and takes the minimum streak", func(t *testing.T) {
		listCalls := 0
		nowCalls := 0
		pingsCalls := map[string]int{}
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				listCalls++
				return []healthchecks.Check{
					{Name: "a", UUID: "u1", Tags: "backup", Status: "up"},
					{Name: "b", UUID: "u2", Tags: "backup", Status: "up"},
					{Name: "skip", UUID: "u3", Tags: "restic", Status: "up"},
					{Name: "paused", UUID: "u4", Tags: "backup", Status: "paused"},
				}, nil
			},
			Pings: func(_ context.Context, uuid string) ([]healthchecks.Ping, error) {
				pingsCalls[uuid]++
				switch uuid {
				case "u1":
					return []healthchecks.Ping{
						{Type: "success", Date: ptrTime(now.Add(-2 * day))},
						{Type: "start", Date: ptrTime(now.Add(-2*day - 15*time.Minute))},
						{Type: "success", Date: ptrTime(now.Add(-3 * day))},
					}, nil
				case "u2":
					return []healthchecks.Ping{
						{Type: "success", Date: ptrTime(now.Add(-5 * day))},
					}, nil
				default:
					return nil, errors.New("unexpected uuid " + uuid)
				}
			},
			Now: func() time.Time { nowCalls++; return now },
		}

		h, err := d.Collect(context.Background())
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if h.Runs != 3 || h.Streak != 3 {
			t.Errorf("History = %+v, want Runs 3, Streak 3", h)
		}
		if listCalls != 1 {
			t.Errorf("List calls = %d, want 1", listCalls)
		}
		if nowCalls != 1 {
			t.Errorf("Now calls = %d, want 1", nowCalls)
		}
		if pingsCalls["u1"] != 1 || pingsCalls["u2"] != 1 {
			t.Errorf("Pings calls = %v, want one each for u1 and u2", pingsCalls)
		}
		if pingsCalls["u3"] != 0 || pingsCalls["u4"] != 0 {
			t.Errorf("Pings called for excluded checks: %v", pingsCalls)
		}
	})

	t.Run("failure breaks the run and is not a run", func(t *testing.T) {
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				return []healthchecks.Check{
					{Name: "a", UUID: "u1", Tags: "backup", Status: "up"},
					{Name: "b", UUID: "u2", Tags: "backup", Status: "up"},
				}, nil
			},
			Pings: func(_ context.Context, uuid string) ([]healthchecks.Ping, error) {
				if uuid == "u1" {
					return []healthchecks.Ping{
						{Type: "success", Date: ptrTime(now.Add(-1 * day))},
						{Type: "failure", Date: ptrTime(now.Add(-2 * day))},
						{Type: "success", Date: ptrTime(now.Add(-9 * day))},
					}, nil
				}
				return []healthchecks.Ping{
					{Type: "success", Date: ptrTime(now.Add(-5 * day))},
				}, nil
			},
			Now: func() time.Time { return now },
		}

		h, err := d.Collect(context.Background())
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if h.Runs != 3 || h.Streak != 1 {
			t.Errorf("History = %+v, want Runs 3, Streak 1", h)
		}
	})

	t.Run("list error", func(t *testing.T) {
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				return nil, healthchecks.ErrNotConfigured
			},
			Now: func() time.Time { return now },
		}
		if _, err := d.Collect(context.Background()); !errors.Is(err, healthchecks.ErrNotConfigured) {
			t.Errorf("err = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("empty set", func(t *testing.T) {
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				return []healthchecks.Check{{Name: "c", Tags: "restic", Status: "up"}}, nil
			},
			Now: func() time.Time { return now },
		}
		if _, err := d.Collect(context.Background()); !errors.Is(err, ErrNoChecks) {
			t.Errorf("err = %v, want ErrNoChecks", err)
		}
	})

	t.Run("empty uuid", func(t *testing.T) {
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				return []healthchecks.Check{{Name: "a", Tags: "backup", Status: "up"}}, nil
			},
			Pings: func(context.Context, string) ([]healthchecks.Ping, error) {
				t.Error("Pings called for a check without uuid")
				return nil, nil
			},
			Now: func() time.Time { return now },
		}
		if _, err := d.Collect(context.Background()); err == nil {
			t.Error("err = nil, want a uuid error")
		}
	})

	t.Run("pings error", func(t *testing.T) {
		boom := errors.New("pings down")
		d := HistoryDeps{
			List: func(context.Context) ([]healthchecks.Check, error) {
				return []healthchecks.Check{{Name: "a", UUID: "u1", Tags: "backup", Status: "up"}}, nil
			},
			Pings: func(context.Context, string) ([]healthchecks.Ping, error) {
				return nil, boom
			},
			Now: func() time.Time { return now },
		}
		h, err := d.Collect(context.Background())
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want %v", err, boom)
		}
		if h != (History{}) {
			t.Errorf("History = %+v, want zero", h)
		}
	})
}

func TestStreakDays(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	ping := func(typ string, ago time.Duration) healthchecks.Ping {
		return healthchecks.Ping{Type: typ, Date: ptrTime(now.Add(-ago))}
	}

	tests := []struct {
		name  string
		pings []healthchecks.Ping
		want  int
	}{
		{"empty", nil, 0},
		{"start only", []healthchecks.Ping{ping("start", time.Hour)}, 0},
		{"newest failure", []healthchecks.Ping{ping("failure", time.Hour), ping("success", 2*day)}, 0},
		{"single success today", []healthchecks.Ping{ping("success", 2*time.Hour)}, 0},
		{"success three days ago", []healthchecks.Ping{ping("success", 3*day)}, 3},
		{"exactly one day", []healthchecks.Ping{ping("success", day)}, 1},
		{"run of successes", []healthchecks.Ping{ping("success", day), ping("success", 3*day), ping("success", 5*day)}, 5},
		{"start ignored inside the run", []healthchecks.Ping{ping("success", day), ping("start", 2*day), ping("success", 3*day)}, 3},
		{"failure breaks the run", []healthchecks.Ping{ping("success", day), ping("failure", 2*day), ping("success", 9*day)}, 1},
		{"failure then older successes", []healthchecks.Ping{ping("failure", day), ping("success", 9*day)}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StreakDays(tt.pings, now); got != tt.want {
				t.Errorf("StreakDays = %d, want %d", got, tt.want)
			}
		})
	}
}
