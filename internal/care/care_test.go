package care

import (
	"context"
	"errors"
	"testing"

	"github.com/awaleha/stygai-status/internal/healthchecks"
)

func TestCountChecks(t *testing.T) {
	tests := []struct {
		name   string
		checks []healthchecks.Check
		up     int
		total  int
	}{
		{"empty", nil, 0, 0},
		{"up", []healthchecks.Check{{Status: "up"}}, 1, 1},
		{"grace counts as up", []healthchecks.Check{{Status: "grace"}}, 1, 1},
		{"paused is excluded", []healthchecks.Check{{Status: "paused"}, {Status: "up"}}, 1, 1},
		{
			"new started down are not up",
			[]healthchecks.Check{
				{Status: "new"},
				{Status: "started"},
				{Status: "down"},
				{Status: "up"},
			},
			1, 4,
		},
		{"unknown is not up", []healthchecks.Check{{Status: "mystery"}}, 0, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up, total := CountChecks(tt.checks)
			if up != tt.up || total != tt.total {
				t.Errorf("CountChecks() = %d/%d, want %d/%d", up, total, tt.up, tt.total)
			}
		})
	}
}

func collect(deps Deps) (Stats, error) {
	return deps.Collect(context.Background())
}

func TestCollect(t *testing.T) {
	errG := errors.New("g cert failed")
	errO := errors.New("o cert failed")
	errC := errors.New("checks failed")

	t.Run("all facts", func(t *testing.T) {
		got, err := collect(Deps{
			GCert:  certValue(73),
			OCert:  certValue(75),
			Checks: checksValue(9, 9),
		})
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		assertDays(t, "GCertDays", got.GCertDays, 73)
		assertDays(t, "OCertDays", got.OCertDays, 75)
		assertDays(t, "ChecksUp", got.ChecksUp, 9)
		assertDays(t, "ChecksTotal", got.ChecksTotal, 9)
	})

	t.Run("one cert fails", func(t *testing.T) {
		got, err := collect(Deps{
			GCert:  certError(errG),
			OCert:  certValue(75),
			Checks: checksValue(8, 9),
		})
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		assertNil(t, "GCertDays", got.GCertDays)
		assertDays(t, "OCertDays", got.OCertDays, 75)
		assertDays(t, "ChecksUp", got.ChecksUp, 8)
		assertDays(t, "ChecksTotal", got.ChecksTotal, 9)
	})

	t.Run("checks fail", func(t *testing.T) {
		got, err := collect(Deps{
			GCert:  certValue(73),
			OCert:  certValue(75),
			Checks: checksError(errC),
		})
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		assertDays(t, "GCertDays", got.GCertDays, 73)
		assertDays(t, "OCertDays", got.OCertDays, 75)
		assertNil(t, "ChecksUp", got.ChecksUp)
		assertNil(t, "ChecksTotal", got.ChecksTotal)
	})

	t.Run("only checks survives", func(t *testing.T) {
		got, err := collect(Deps{
			GCert:  certError(errG),
			OCert:  certError(errO),
			Checks: checksValue(9, 9),
		})
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		assertNil(t, "GCertDays", got.GCertDays)
		assertNil(t, "OCertDays", got.OCertDays)
		assertDays(t, "ChecksUp", got.ChecksUp, 9)
		assertDays(t, "ChecksTotal", got.ChecksTotal, 9)
	})

	t.Run("all facts fail", func(t *testing.T) {
		got, err := collect(Deps{
			GCert:  certError(errG),
			OCert:  certError(errO),
			Checks: checksError(errC),
		})
		if err == nil {
			t.Fatal("Collect = nil error, want all facts failed")
		}
		if !errors.Is(err, errG) || !errors.Is(err, errO) || !errors.Is(err, errC) {
			t.Errorf("Collect error = %v, want it to join all three causes", err)
		}
		assertNil(t, "GCertDays", got.GCertDays)
		assertNil(t, "OCertDays", got.OCertDays)
		assertNil(t, "ChecksUp", got.ChecksUp)
		assertNil(t, "ChecksTotal", got.ChecksTotal)
	})
}

func certValue(days int) func(context.Context) (*int, error) {
	return func(context.Context) (*int, error) {
		return &days, nil
	}
}

func certError(err error) func(context.Context) (*int, error) {
	return func(context.Context) (*int, error) {
		return nil, err
	}
}

func checksValue(up, total int) func(context.Context) ([]healthchecks.Check, error) {
	return func(context.Context) ([]healthchecks.Check, error) {
		checks := make([]healthchecks.Check, 0, total)
		for i := 0; i < up; i++ {
			checks = append(checks, healthchecks.Check{Status: "up"})
		}
		for i := up; i < total; i++ {
			checks = append(checks, healthchecks.Check{Status: "down"})
		}
		return checks, nil
	}
}

func checksError(err error) func(context.Context) ([]healthchecks.Check, error) {
	return func(context.Context) ([]healthchecks.Check, error) {
		return nil, err
	}
}

func assertDays(t *testing.T, name string, got *int, want int) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %d", name, want)
	}
	if *got != want {
		t.Errorf("%s = %d, want %d", name, *got, want)
	}
}

func assertNil(t *testing.T, name string, got *int) {
	t.Helper()
	if got != nil {
		t.Errorf("%s = %d, want nil", name, *got)
	}
}
