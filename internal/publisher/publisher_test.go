package publisher

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testSnapshot(seq uint64) snapshot.Snapshot {
	return snapshot.Snapshot{
		Schema:      2,
		Seq:         seq,
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Version:     "test",
		Ticker: []snapshot.TickerStory{{
			Key:   "machine",
			Label: "machine",
			Items: []snapshot.TickerItem{
				{Key: "cpu", Label: "cpu", Value: "4", Unit: "%"},
			},
		}},
	}
}

type fakeSource struct {
	calls atomic.Int32
	build func() snapshot.Snapshot
}

func (f *fakeSource) Build(context.Context) snapshot.Snapshot {
	f.calls.Add(1)
	if f.build != nil {
		return f.build()
	}
	return testSnapshot(1)
}

type fakeSink struct {
	mu        sync.Mutex
	calls     int
	snaps     []snapshot.Snapshot
	errs      []error
	onPublish func(n int, s snapshot.Snapshot)
}

func (f *fakeSink) Publish(_ context.Context, s snapshot.Snapshot) error {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.snaps = append(f.snaps, s)
	var err error
	if n-1 < len(f.errs) {
		err = f.errs[n-1]
	}
	hook := f.onPublish
	f.mu.Unlock()
	if hook != nil {
		hook(n, s)
	}
	return err
}

func (f *fakeSink) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type permanentError struct{ msg string }

func (e *permanentError) Error() string   { return e.msg }
func (e *permanentError) Permanent() bool { return true }

func TestPublishRetriesTransientThenSucceeds(t *testing.T) {
	src := &fakeSource{}
	sink := &fakeSink{errs: []error{errors.New("timeout 1"), errors.New("timeout 2")}}
	latest := &Latest{}
	p := New(time.Hour, src, sink, latest, testLogger())

	p.publishOnce(context.Background())

	if got := sink.callCount(); got != 3 {
		t.Fatalf("sink calls = %d, want 3", got)
	}
	if got := src.calls.Load(); got != 1 {
		t.Errorf("source Build calls = %d, want 1 (retries reuse the snapshot)", got)
	}
	got, ok := latest.Get()
	if !ok || got.Seq != 1 {
		t.Errorf("latest = %+v ok=%v, want seq 1", got, ok)
	}
	st := p.Status()
	if !st.Enabled {
		t.Error("Enabled = false, want true")
	}
	if st.LastAttempt == nil || st.LastSuccess == nil {
		t.Errorf("LastAttempt=%v LastSuccess=%v, want both set", st.LastAttempt, st.LastSuccess)
	}
	if st.LastError != "" {
		t.Errorf("LastError = %q, want cleared on success", st.LastError)
	}
	if st.Seq != 1 {
		t.Errorf("Seq = %d, want 1", st.Seq)
	}
}

func TestPublishPermanentErrorStopsRetries(t *testing.T) {
	src := &fakeSource{}
	sink := &fakeSink{errs: []error{&permanentError{"bad token"}}}
	latest := &Latest{}
	p := New(time.Hour, src, sink, latest, testLogger())

	p.publishOnce(context.Background())

	if got := sink.callCount(); got != 1 {
		t.Fatalf("sink calls = %d, want 1 (permanent error skips retries)", got)
	}
	if _, ok := latest.Get(); ok {
		t.Error("latest cache updated on a failed publish")
	}
	st := p.Status()
	if st.LastError != "bad token" {
		t.Errorf("LastError = %q, want %q", st.LastError, "bad token")
	}
	if st.LastAttempt == nil {
		t.Error("LastAttempt = nil, want set")
	}
	if st.LastSuccess != nil {
		t.Errorf("LastSuccess = %v, want nil", st.LastSuccess)
	}
	if st.Seq != 0 {
		t.Errorf("Seq = %d, want 0", st.Seq)
	}
}

func TestPublishGivesUpAfterThreeAttempts(t *testing.T) {
	src := &fakeSource{}
	sink := &fakeSink{errs: []error{errors.New("e1"), errors.New("e2"), errors.New("e3")}}
	latest := &Latest{}
	p := New(time.Hour, src, sink, latest, testLogger())

	p.publishOnce(context.Background())

	if got := sink.callCount(); got != 3 {
		t.Fatalf("sink calls = %d, want 3", got)
	}
	if _, ok := latest.Get(); ok {
		t.Error("latest cache updated on a failed publish")
	}
	st := p.Status()
	if st.LastError != "e3" {
		t.Errorf("LastError = %q, want last error %q", st.LastError, "e3")
	}
	if st.LastSuccess != nil {
		t.Errorf("LastSuccess = %v, want nil", st.LastSuccess)
	}
}

func TestPublishEmptySnapshotSkipsSink(t *testing.T) {
	src := &fakeSource{build: func() snapshot.Snapshot { return snapshot.Snapshot{} }}
	sink := &fakeSink{}
	latest := &Latest{}
	p := New(time.Hour, src, sink, latest, testLogger())

	p.publishOnce(context.Background())

	if got := src.calls.Load(); got != 1 {
		t.Errorf("source Build calls = %d, want 1", got)
	}
	if got := sink.callCount(); got != 0 {
		t.Errorf("sink calls = %d, want 0 for an empty snapshot", got)
	}
	if _, ok := latest.Get(); ok {
		t.Error("latest cache updated for an empty snapshot")
	}
	st := p.Status()
	if st.LastAttempt != nil || st.LastError != "" {
		t.Errorf("status changed for an empty snapshot: %+v", st)
	}
}

func TestPublishCancellationDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	src := &fakeSource{}
	sink := &fakeSink{
		errs: []error{errors.New("transient")},
		onPublish: func(int, snapshot.Snapshot) {
			cancel()
		},
	}
	p := New(time.Hour, src, sink, &Latest{}, testLogger())

	start := time.Now()
	p.publishOnce(ctx)
	elapsed := time.Since(start)

	if got := sink.callCount(); got != 1 {
		t.Errorf("sink calls = %d, want 1", got)
	}
	if elapsed >= time.Second {
		t.Errorf("publishOnce took %v after cancel, want cancellation to interrupt the backoff", elapsed)
	}
}

func TestLatestUnchangedOnFailedPublish(t *testing.T) {
	latest := &Latest{}
	latest.Set(testSnapshot(10))

	p := New(time.Hour, &fakeSource{}, &fakeSink{errs: []error{&permanentError{"nope"}}}, latest, testLogger())
	p.publishOnce(context.Background())

	got, ok := latest.Get()
	if !ok || got.Seq != 10 {
		t.Fatalf("latest after failure = seq %d ok=%v, want old seq 10", got.Seq, ok)
	}

	p.sink = &fakeSink{}
	p.publishOnce(context.Background())

	got, ok = latest.Get()
	if !ok || got.Seq != 1 {
		t.Errorf("latest after success = seq %d ok=%v, want seq 1", got.Seq, ok)
	}
}

func TestStatusReturnsCopy(t *testing.T) {
	src := &fakeSource{}
	latest := &Latest{}
	p := New(time.Hour, src, &fakeSink{}, latest, testLogger())

	st := p.Status()
	if !st.Enabled {
		t.Error("Enabled = false, want true")
	}
	if st.LastAttempt != nil || st.LastSuccess != nil || st.LastError != "" || st.Seq != 0 {
		t.Errorf("fresh status = %+v, want zero fields and Enabled true", st)
	}

	st.Enabled = false
	st.Seq = 42
	st.LastError = "mutated"
	if again := p.Status(); !again.Enabled || again.Seq != 0 || again.LastError != "" {
		t.Errorf("mutating the returned copy changed internal status: %+v", again)
	}

	p.publishOnce(context.Background())
	st = p.Status()
	if st.LastSuccess == nil || st.Seq != 1 {
		t.Fatalf("status after publish = %+v, want LastSuccess and Seq 1", st)
	}
	st.LastSuccess = nil
	st.Seq = 99
	if again := p.Status(); again.LastSuccess == nil || again.Seq != 1 {
		t.Errorf("mutating the returned copy changed internal status: %+v", again)
	}
}

func TestDisabledStatus(t *testing.T) {
	st := (Disabled{}).Status()
	if st.Enabled {
		t.Error("Disabled.Enabled = true, want false")
	}
	if st.LastAttempt != nil || st.LastSuccess != nil || st.LastError != "" || st.Seq != 0 {
		t.Errorf("Disabled status = %+v, want zero fields", st)
	}
}

func TestJitterStaysInRange(t *testing.T) {
	if got := jitter(0); got != 10*time.Millisecond {
		t.Errorf("jitter(0) = %v, want 10ms floor", got)
	}
	if got := jitter(5 * time.Millisecond); got != 10*time.Millisecond {
		t.Errorf("jitter(5ms) = %v, want 10ms floor", got)
	}
	const d = time.Minute
	for range 1000 {
		got := jitter(d)
		if got < 54*time.Second || got > 66*time.Second {
			t.Fatalf("jitter(%v) = %v, want within ±10%%", d, got)
		}
	}
}

func TestRunFirstPublishIsImmediateAndCancelReturns(t *testing.T) {
	published := make(chan struct{}, 1)
	sink := &fakeSink{onPublish: func(int, snapshot.Snapshot) {
		select {
		case published <- struct{}{}:
		default:
		}
	}}
	p := New(time.Hour, &fakeSource{}, sink, &Latest{}, testLogger())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()

	select {
	case <-published:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("first publish did not happen immediately")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

func TestRunCadencePublishesOnInterval(t *testing.T) {
	const every = 20 * time.Millisecond
	published := make(chan snapshot.Snapshot, 16)
	sink := &fakeSink{onPublish: func(_ int, s snapshot.Snapshot) { published <- s }}
	latest := &Latest{}
	p := New(every, &fakeSource{}, sink, latest, testLogger())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()

	for i := range 2 {
		select {
		case <-published:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("publish %d did not arrive", i+1)
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancellation")
	}

	if got := sink.callCount(); got < 2 {
		t.Errorf("sink calls = %d, want at least 2", got)
	}
	if got, ok := latest.Get(); !ok || got.Seq != 1 {
		t.Errorf("latest = seq %d ok=%v, want seq 1", got.Seq, ok)
	}
}
