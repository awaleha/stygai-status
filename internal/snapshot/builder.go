package snapshot

import (
	"context"
	"errors"
	"log/slog"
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
	Host    func(context.Context) (host.Stats, error)
	System  func() (system.Stats, error)
	ZFS     func(context.Context) (zfs.Pool, error)
	Backups func(context.Context) (backup.Stats, error)
	History func(context.Context) (backup.History, error)
	Docker  func(context.Context) ([]docker.Container, error)
	Care    func(context.Context) (care.Stats, error)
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
	// call each dep exactly once; on error log and leave the raw field empty

	r := Raw{}
	h, err := b.deps.Host(ctx)
	if err != nil {
		b.log.Error("host collect failed", "err", err)
	} else {
		r.Host = &h
	}

	s, err := b.deps.System()
	if err != nil {
		b.log.Error("system collect failed", "err", err)
	} else {
		r.System = &s
	}

	z, err := b.deps.ZFS(ctx)
	if err != nil {
		b.log.Error("zfs collect failed", "err", err)
	} else {
		r.ZFS = &z
	}

	bp, err := b.deps.Backups(ctx)
	if errors.Is(err, healthchecks.ErrNotConfigured) {
	} else if err != nil {
		b.log.Error("backups collect failed", "err", err)
	} else {
		r.Backups = &bp
	}

	hs, err := b.deps.History(ctx)
	if errors.Is(err, healthchecks.ErrNotConfigured) {
	} else if err != nil {
		b.log.Error("history collect failed", "err", err)
	} else {
		r.History = &hs
	}

	d, err := b.deps.Docker(ctx)
	if err != nil {
		b.log.Error("docker collect failed", "err", err)
	} else {
		r.Docker = d
		r.DockerOK = true
	}

	c, err := b.deps.Care(ctx)
	if err != nil {
		b.log.Error("care collect failed", "err", err)
	} else {
		r.Care = &c
	}

	i, err := b.deps.Library(ctx)
	if err != nil {
		b.log.Error("immich library collect failed", "err", err)
	} else {
		r.Library = &i
	}

	p, err := b.deps.Site(ctx)
	if err != nil {
		b.log.Error("pages collect failed", "err", err)
	} else {
		r.Site = &p
	}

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
