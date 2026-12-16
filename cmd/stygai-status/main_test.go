package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

// fakeBuilder stands in for *snapshot.Builder; the handler only needs Build.
type fakeBuilder struct {
	snap snapshot.Snapshot
}

func (f fakeBuilder) Build(context.Context) snapshot.Snapshot { return f.snap }

func testSnapshot() snapshot.Snapshot {
	uptime := uint64(1828085)
	health := "ONLINE"
	last := time.Date(2026, 12, 1, 6, 2, 11, 0, time.UTC)
	return snapshot.Snapshot{
		Schema:      2,
		Seq:         7,
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Version:     "test",
		Footer: &snapshot.Footer{
			Uptime:            &uptime,
			PoolHealth:        &health,
			BackupLastSuccess: &last,
		},
	}
}

func TestStatusHandler(t *testing.T) {
	want := testSnapshot()
	handler := newMux(fakeBuilder{snap: want})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	body := rec.Body.String()
	var got snapshot.Snapshot
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}

	if got.Schema != want.Schema || got.Seq != want.Seq || got.Version != want.Version {
		t.Errorf("envelope = schema %d, seq %d, version %q; want %d, %d, %q",
			got.Schema, got.Seq, got.Version, want.Schema, want.Seq, want.Version)
	}
	if !got.GeneratedAt.Equal(want.GeneratedAt) {
		t.Errorf("generated_at = %v, want %v", got.GeneratedAt, want.GeneratedAt)
	}
	if got.Footer == nil {
		t.Fatal("footer = nil, want the three values")
	}
	if got.Footer.Uptime == nil || *got.Footer.Uptime != *want.Footer.Uptime {
		t.Errorf("uptime = %v, want %d", got.Footer.Uptime, *want.Footer.Uptime)
	}
	if got.Footer.PoolHealth == nil || *got.Footer.PoolHealth != *want.Footer.PoolHealth {
		t.Errorf("pool_health = %v, want %q", got.Footer.PoolHealth, *want.Footer.PoolHealth)
	}
	if got.Footer.BackupLastSuccess == nil || !got.Footer.BackupLastSuccess.Equal(*want.Footer.BackupLastSuccess) {
		t.Errorf("backup_last_success = %v, want %v", got.Footer.BackupLastSuccess, *want.Footer.BackupLastSuccess)
	}
	if strings.Contains(body, `"ticker"`) {
		t.Errorf("body has a ticker key with a nil hook: %s", body)
	}
}

// newTestMux returns the production route table with a fake builder; no
// handler in these tests reaches a collector.
func newTestMux() *http.ServeMux {
	return newMux(fakeBuilder{snap: testSnapshot()})
}

func TestRoutes(t *testing.T) {
	t.Run("GET /healthz", func(t *testing.T) {
		rec := httptest.NewRecorder()
		newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		if body := rec.Body.String(); body != "ok" {
			t.Errorf("body = %q, want %q", body, "ok")
		}
	})

	t.Run("GET /api/status", func(t *testing.T) {
		rec := httptest.NewRecorder()
		newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
	})

	t.Run("POST /api/status is 405", func(t *testing.T) {
		rec := httptest.NewRecorder()
		newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/status", nil))

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
		if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
			t.Errorf("Allow = %q, want it to include %q", allow, http.MethodGet)
		}
	})

	t.Run("per-source route is gone", func(t *testing.T) {
		rec := httptest.NewRecorder()
		newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/zfs", nil))

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}
