package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/awaleha/stygai-status/internal/healthchecks"
)

const Tag = "backup"

var ErrNoChecks = errors.New("no checks tagged backup")

type Stats struct {
	Checks      []healthchecks.Check
	LastSuccess *time.Time
}

type Deps struct {
	List func(context.Context) ([]healthchecks.Check, error)
}

func (d Deps) Collect(ctx context.Context) (Stats, error) {
	list, err := d.List(ctx)
	if err != nil {
		return Stats{}, fmt.Errorf("backups: getting healthchecks list: %w", err)
	}
	backups := Select(list, Tag)
	if len(backups) == 0 {
		return Stats{}, ErrNoChecks
	}
	return Stats{Checks: backups, LastSuccess: latestSuccess(backups)}, nil
}

type History struct {
	Runs   int
	Streak int
}

type HistoryDeps struct {
	List  func(context.Context) ([]healthchecks.Check, error)
	Pings func(context.Context, string) ([]healthchecks.Ping, error)
	Now   func() time.Time
}

func (d HistoryDeps) Collect(ctx context.Context) (History, error) {
	list, err := d.List(ctx)
	if err != nil {
		return History{}, fmt.Errorf("history: getting healthchecks list: %w", err)
	}
	set := Select(list, Tag)
	if len(set) == 0 {
		return History{}, ErrNoChecks
	}
	now := d.Now()
	minDays := -1
	runs := 0
	for _, c := range set {
		if c.UUID == "" {
			return History{}, fmt.Errorf("check %q has no uuid; read-write key required", c.Name)
		}
		pings, err := d.Pings(ctx, c.UUID)
		if err != nil {
			return History{}, fmt.Errorf("fetching pings for %q: %w", c.Name, err)
		}
		for _, p := range pings {
			if p.Type == "success" {
				runs++
			}
		}
		s := StreakDays(pings, now)
		if minDays < 0 || s < minDays {
			minDays = s
		}
	}
	return History{Runs: runs, Streak: minDays}, nil
}

func Select(checks []healthchecks.Check, tag string) []healthchecks.Check {
	var keep []healthchecks.Check
	for _, c := range checks {
		if c.Status == "paused" {
			continue
		}
		tags := strings.Fields(c.Tags)
		for _, t := range tags {
			if t == tag {
				keep = append(keep, c)
				break
			}
		}
	}
	return keep
}

func latestSuccess(checks []healthchecks.Check) *time.Time {
	var last time.Time
	for _, c := range checks {
		if c.LastPing == nil {
			continue
		}
		if c.LastPing.After(last) {
			last = *c.LastPing
		}
	}
	if last.IsZero() {
		return nil
	}
	return &last
}

func StreakDays(pings []healthchecks.Ping, now time.Time) int {
	var streakEnd time.Time
	for _, p := range pings {
		if p.Type == "failure" {
			break
		}
		if p.Type == "success" {
			streakEnd = *p.Date
		}
	}
	if streakEnd.IsZero() {
		return 0
	}
	return int(now.Sub(streakEnd) / (24 * time.Hour))
}
