package care

import (
	"context"
	"errors"
	"fmt"

	"github.com/awaleha/stygai-status/internal/healthchecks"
)

type Stats struct {
	GCertDays   *int
	OCertDays   *int
	ChecksUp    *int
	ChecksTotal *int
}

type Deps struct {
	GCert  func(ctx context.Context) (*int, error)
	OCert  func(ctx context.Context) (*int, error)
	Checks func(ctx context.Context) ([]healthchecks.Check, error)
}

func (deps Deps) Collect(ctx context.Context) (Stats, error) {
	g, gErr := deps.GCert(ctx)
	o, oErr := deps.OCert(ctx)
	list, cErr := deps.Checks(ctx)
	var upPtr, totalPtr *int
	if cErr == nil {
		up, total := CountChecks(list)
		upPtr, totalPtr = &up, &total
	}

	if gErr != nil && oErr != nil && cErr != nil {
		return Stats{}, fmt.Errorf("care: all facts failed: %w", errors.Join(gErr, oErr, cErr))
	}
	return Stats{GCertDays: g, OCertDays: o, ChecksUp: upPtr, ChecksTotal: totalPtr}, nil
}

func CountChecks(checks []healthchecks.Check) (up, total int) {
	for _, check := range checks {
		switch check.Status {
		case "up", "grace":
			up++
			total++
		case "new", "started", "down":
			total++
		case "paused":
		default:
			total++
		}
	}
	return up, total
}
