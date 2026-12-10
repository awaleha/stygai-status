package snapshot

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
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

type Deps struct {
	Checks  func(context.Context) ([]healthchecks.Check, error)
	Backups func(context.Context, []healthchecks.Check) (backup.Stats, error)
	History func(context.Context, []healthchecks.Check) (backup.History, error)
	Care    func(context.Context, []healthchecks.Check) (care.Stats, error)
	Host    func(context.Context) (host.Stats, error)
	System  func() (system.Stats, error)
	ZFS     func(context.Context) (zfs.Pool, error)
	Docker  func(context.Context) ([]docker.Container, error)
	Library func(context.Context) (immich.Stats, error)
	Site    func(context.Context) (pages.Stats, error)
}

type Raw struct {
	Host     *host.Stats
	System   *system.Stats
	ZFS      *zfs.Pool
	Backups  *backup.Stats
	History  *backup.History
	Docker   []docker.Container
	DockerOK bool
	Care     *care.Stats
	Library  *immich.Stats
	Site     *pages.Stats
}

type TickerFunc func(Raw) []TickerStory

type Builder struct {
	version string
	seq     atomic.Uint64
	deps    Deps
	log     *slog.Logger
	Ticker  TickerFunc
}

func NewBuilder(version string, deps Deps, log *slog.Logger) *Builder {
	return &Builder{version: version, deps: deps, log: log}
}

func (b *Builder) collect(ctx context.Context) Raw {

	r := Raw{}
	var wg sync.WaitGroup
	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		h, err := b.deps.Host(c)
		if err != nil {
			b.log.Error("host collect failed", "err", err)
			return
		}
		r.Host = &h
		return
	})

	wg.Go(func() {
		s, err := b.deps.System()
		if err != nil {
			b.log.Error("system collect failed", "err", err)
			return
		}
		r.System = &s
	})

	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		z, err := b.deps.ZFS(c)
		if err != nil {
			b.log.Error("zfs collect failed", "err", err)
			return
		}
		r.ZFS = &z
	})

	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		d, err := b.deps.Docker(c)
		if err != nil {
			b.log.Error("docker collect failed", "err", err)
			return
		}
		r.Docker = d
		r.DockerOK = true
	})

	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		i, err := b.deps.Library(c)
		if err != nil {
			b.log.Error("immich library collect failed", "err", err)
			return
		}
		r.Library = &i
	})

	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		p, err := b.deps.Site(c)
		if err != nil {
			b.log.Error("pages collect failed", "err", err)
			return
		}
		r.Site = &p
	})

	checksCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	checks, err := b.deps.Checks(checksCtx)
	cancel()
	switch {
	case err != nil:
		checks = nil
		if !errors.Is(err, healthchecks.ErrNotConfigured) {
			b.log.Error("checks collect failed", "err", err)
		}
	case checks == nil:
		checks = []healthchecks.Check{}
	}

	if checks != nil {
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			bp, err := b.deps.Backups(c, checks)
			if err != nil {
				b.log.Error("backups collect failed", "err", err)
				return
			}
			r.Backups = &bp
		})
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			hs, err := b.deps.History(c, checks)
			if err != nil {
				b.log.Error("history collect failed", "err", err)
				return
			}
			r.History = &hs
		})
	}
	wg.Go(func() {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		care, err := b.deps.Care(c, checks)
		if err != nil {
			b.log.Error("care collect failed", "err", err)
			return
		}
		r.Care = &care
	})

	wg.Wait()
	return r
}

func projectFooter(raw Raw) *Footer {
	// system -> uptime; zfs -> pool_health; backup -> backup_last_success
	// any survived -> &Footer{}; none -> nil
	f := &Footer{}
	if raw.System != nil {
		u := raw.System.Uptime
		f.Uptime = &u
	}
	if raw.ZFS != nil {
		z := raw.ZFS.Health
		f.PoolHealth = &z
	}
	if raw.Backups != nil && raw.Backups.LastSuccess != nil {
		t := raw.Backups.LastSuccess.UTC()
		f.BackupLastSuccess = &t
	}
	if f.Empty() {
		f = nil
	}
	return f
}

func (b *Builder) Build(ctx context.Context) Snapshot {
	raw := b.collect(ctx)
	s := Snapshot{Schema: 2, Seq: b.seq.Add(1), GeneratedAt: time.Now().UTC(), Version: b.version}
	s.Footer = projectFooter(raw)
	if b.Ticker != nil {
		s.Ticker = b.Ticker(raw)
	}
	return s
}
