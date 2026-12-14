package publisher

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

type Source interface {
	Build(ctx context.Context) snapshot.Snapshot
}

type Sink interface {
	Publish(ctx context.Context, s snapshot.Snapshot) error
}

type Latest struct {
	mu   sync.RWMutex
	snap snapshot.Snapshot
	ok   bool
}

func (l *Latest) Set(s snapshot.Snapshot) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.snap = s
	l.ok = true
}

func (l *Latest) Get() (snapshot.Snapshot, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	s, ok := l.snap, l.ok
	return s, ok
}

type Publisher struct {
	every  time.Duration
	src    Source
	sink   Sink
	latest *Latest
	log    *slog.Logger
}

func New(every time.Duration, src Source, sink Sink, latest *Latest, log *slog.Logger) *Publisher {
	return &Publisher{
		every:  every,
		src:    src,
		sink:   sink,
		latest: latest,
		log:    log,
	}
}

func (p *Publisher) Run(ctx context.Context) {
	p.publishOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(jitter(p.every)):
		}
		p.publishOnce(ctx)
	}
}

func (p *Publisher) publishOnce(ctx context.Context) {

	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	snap := p.src.Build(tctx)
	cancel() // could wait the timeout, better to end definitively

	if ctx.Err() != nil {
		return
	}
	if snap.Empty() {
		p.log.Warn("snapshot empty", "seq", snap.Seq)
		return
	}

	backoff := 1 * time.Second
	for attempt := 1; attempt <= 3; attempt++ {
		err := p.sink.Publish(ctx, snap)
		if err == nil {
			p.latest.Set(snap)
			p.log.Info("published", "seq", snap.Seq, "attempt", attempt)
			return
		}
		p.log.Warn("publish failed", "seq", snap.Seq, "attempt", attempt, "err", err)
		if permanent(err) {
			return
		}
		if attempt == 3 {
			p.log.Error("publish failed, giving up on this snapshot", "seq", snap.Seq, "err", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
	}
}

func jitter(d time.Duration) time.Duration { // keeps loops slightly out of phase
	floor := 10 * time.Millisecond
	if d < floor {
		return floor
	}
	seed := float64(d)
	result := 0.9*seed + rand.Float64()*0.2*seed

	return time.Duration(result)
}

func permanent(err error) bool {
	var p interface { // define static type
		Permanent() bool
	}
	return errors.As(err, &p) && p.Permanent() //match on dynamic type *kvError, which has Permanent() in it's method set 
}
