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
	Checks func(ctx context.Context) (up, total int, err error)
}

func Collect(ctx context.Context, deps Deps) (Stats, error) {
	g, gErr := deps.GCert(ctx)
	o, oErr := deps.OCert(ctx)
	cu, ct, cErr := deps.Checks(ctx)
	var upPtr, totalPtr *int
	if cErr == nil {
		upPtr, totalPtr = &cu, &ct
	}

	if g == nil && o == nil && cErr != nil {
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
