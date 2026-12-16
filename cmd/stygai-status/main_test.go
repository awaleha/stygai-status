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
	return snapshot.Snapshot{
		Schema:      2,
		Seq:         7,
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Version:     "test",
		Ticker: []snapshot.TickerStory{{
			Key:   "machine",
			Label: "machine",
			Items: []snapshot.TickerItem{
				{Key: "temp", Label: "temp", Value: "41", Unit: "°C"},
				{Key: "cpu", Label: "cpu", Value: "4", Unit: "%"},
			},
		}},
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
	if len(got.Ticker) != 1 || got.Ticker[0].Key != "machine" || len(got.Ticker[0].Items) != 2 {
		t.Fatalf("ticker = %+v, want one machine story with two items", got.Ticker)
	}
	if got.Ticker[0].Items[0] != want.Ticker[0].Items[0] || got.Ticker[0].Items[1] != want.Ticker[0].Items[1] {
		t.Errorf("ticker items = %+v, want %+v", got.Ticker[0].Items, want.Ticker[0].Items)
	}
	if strings.Contains(body, `"footer"`) {
		t.Errorf("body still carries a footer key: %s", body)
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
