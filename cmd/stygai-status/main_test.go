package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/publisher"
	"github.com/awaleha/stygai-status/internal/snapshot"
)

// fakeBuilder stands in for *snapshot.Builder; the handler only needs Build.
type fakeBuilder struct {
	snap  snapshot.Snapshot
	calls *atomic.Int32
}

func (f fakeBuilder) Build(context.Context) snapshot.Snapshot {
	if f.calls != nil {
		f.calls.Add(1)
	}
	return f.snap
}

type fakePublisher struct {
	st publisher.Status
}

func (f fakePublisher) Status() publisher.Status { return f.st }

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
	latest := &publisher.Latest{}
	latest.Set(want)

	other := testSnapshot()
	other.Seq = 999
	var calls atomic.Int32
	handler := newMux(fakeBuilder{snap: other, calls: &calls}, latest, publisher.Disabled{}, false)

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
	if got := calls.Load(); got != 0 {
		t.Errorf("builder called %d times, want 0 (served from the latest cache)", got)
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

func TestStatusHandlerColdCache503(t *testing.T) {
	var calls atomic.Int32
	handler := newMux(fakeBuilder{snap: testSnapshot(), calls: &calls}, &publisher.Latest{}, publisher.Disabled{}, false)

	for _, path := range []string{"/api/status", "/api/homepage"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
			}
			if body := rec.Body.String(); !strings.Contains(body, "no published snapshot") {
				t.Errorf("body = %q, want published-snapshot error", body)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", cc)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
		})
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("builder called %d times, want 0 (no fallback while publishing is on)", got)
	}
}

func TestStatusHandlerFallbackWhenPublishingOff(t *testing.T) {
	var calls atomic.Int32
	handler := newMux(fakeBuilder{snap: testSnapshot(), calls: &calls}, &publisher.Latest{}, publisher.Disabled{}, true)

	for range 2 {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		var got snapshot.Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if got.Seq != 7 {
			t.Errorf("seq = %d, want 7", got.Seq)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("builder called %d times, want 2 (fallback is not cached)", got)
	}
}

func TestHomepageHandlerCached(t *testing.T) {
	snap := testSnapshot()
	snap.GeneratedAt = time.Now().UTC().Add(-2*time.Minute - 30*time.Second)
	latest := &publisher.Latest{}
	latest.Set(snap)

	var calls atomic.Int32
	handler := newMux(fakeBuilder{snap: testSnapshot(), calls: &calls}, latest, publisher.Disabled{}, false)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/homepage", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("builder called %d times, want 0 (served from the latest cache)", got)
	}

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(got) != 22 {
		t.Errorf("len(view) = %d, want 22", len(got))
	}
	if got["machine_temp"] != "41 °C" {
		t.Errorf("machine_temp = %q, want %q", got["machine_temp"], "41 °C")
	}
	if got["machine_cpu"] != "4 %" {
		t.Errorf("machine_cpu = %q, want %q", got["machine_cpu"], "4 %")
	}
	if got["hoard_pool"] != "—" {
		t.Errorf("hoard_pool = %q, want %q", got["hoard_pool"], "—")
	}
	if got["generated_at"] != snap.GeneratedAt.UTC().Format(time.RFC3339) {
		t.Errorf("generated_at = %q, want %q", got["generated_at"], snap.GeneratedAt.UTC().Format(time.RFC3339))
	}
	if got["age"] != "2m" {
		t.Errorf("age = %q, want %q", got["age"], "2m")
	}
}

func TestHomepageHandlerFallback(t *testing.T) {
	var calls atomic.Int32
	handler := newMux(fakeBuilder{snap: testSnapshot(), calls: &calls}, &publisher.Latest{}, publisher.Disabled{}, true)

	for range 2 {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/homepage", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		var got map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if got["machine_temp"] != "41 °C" {
			t.Errorf("machine_temp = %q, want %q", got["machine_temp"], "41 °C")
		}
		if got["lore_builds"] != "—" {
			t.Errorf("lore_builds = %q, want %q", got["lore_builds"], "—")
		}
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("builder called %d times, want 2 (fallback is not cached)", got)
	}
}

func TestPublisherStatusHandler(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	ok := time.Date(2026, 12, 19, 9, 58, 0, 0, time.UTC)
	st := publisher.Status{
		Enabled:     true,
		LastAttempt: &at,
		LastSuccess: &ok,
		LastError:   "boom",
		Seq:         9,
	}
	handler := publisherStatusHandler(fakePublisher{st: st})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/publisher", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	var got publisher.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if !got.Enabled || got.Seq != st.Seq || got.LastError != st.LastError {
		t.Errorf("status = %+v, want %+v", got, st)
	}
	if got.LastAttempt == nil || !got.LastAttempt.Equal(at) {
		t.Errorf("LastAttempt = %v, want %v", got.LastAttempt, at)
	}
	if got.LastSuccess == nil || !got.LastSuccess.Equal(ok) {
		t.Errorf("LastSuccess = %v, want %v", got.LastSuccess, ok)
	}
}

func TestPublisherStatusHandlerDisabled(t *testing.T) {
	handler := publisherStatusHandler(publisher.Disabled{})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/publisher", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"enabled":false,"seq":0}` {
		t.Errorf("body = %q, want %q", body, `{"enabled":false,"seq":0}`)
	}
}

// newTestMux returns the production route table with a fake builder, a warm
// cache, and the disabled publisher; no handler in these tests reaches a
// collector.
func newTestMux() *http.ServeMux {
	latest := &publisher.Latest{}
	latest.Set(testSnapshot())
	return newMux(fakeBuilder{snap: testSnapshot()}, latest, publisher.Disabled{}, false)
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

	for _, path := range []string{"/api/status", "/api/homepage", "/api/v2/publisher"} {
		t.Run("GET "+path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
		})

		t.Run("POST "+path+" is 405", func(t *testing.T) {
			rec := httptest.NewRecorder()
			newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
			}
			if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
				t.Errorf("Allow = %q, want it to include %q", allow, http.MethodGet)
			}
		})
	}

	for _, path := range []string{"/api/v1/zfs", "/api/v1/system", "/api/v1/backups", "/api/other"} {
		t.Run("GET "+path+" is 404", func(t *testing.T) {
			rec := httptest.NewRecorder()
			newTestMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
			}
		})
	}
}

func TestParseArgsDefaults(t *testing.T) {
	t.Setenv("STYGAI_STATUS_PORT", "")

	o, err := parseArgs(nil)
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if o.port != 9798 {
		t.Errorf("port = %d, want 9798", o.port)
	}
	if o.publishEvery != 120*time.Second {
		t.Errorf("publishEvery = %v, want 120s", o.publishEvery)
	}
	if o.publish || o.publishOnce || o.version || o.healthcheck {
		t.Errorf("boolean flags = %+v, want all false", o)
	}
}

func TestParseArgsPortPrecedence(t *testing.T) {
	t.Setenv("STYGAI_STATUS_PORT", "9800")

	o, err := parseArgs(nil)
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if o.port != 9800 {
		t.Errorf("port from env = %d, want 9800", o.port)
	}

	o, err = parseArgs([]string{"-port", "9900"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if o.port != 9900 {
		t.Errorf("port from flag = %d, want 9900", o.port)
	}

	t.Setenv("STYGAI_STATUS_PORT", "")
	o, err = parseArgs(nil)
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if o.port != 9798 {
		t.Errorf("default port = %d, want 9798", o.port)
	}
}

func TestParseArgsFlags(t *testing.T) {
	t.Setenv("STYGAI_STATUS_PORT", "")

	o, err := parseArgs([]string{"-publish", "-publish-every", "45s", "-publish-once"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if !o.publish || !o.publishOnce {
		t.Errorf("publish=%v publishOnce=%v, want both true", o.publish, o.publishOnce)
	}
	if o.publishEvery != 45*time.Second {
		t.Errorf("publishEvery = %v, want 45s", o.publishEvery)
	}

	o, err = parseArgs([]string{"healthcheck"})
	if err != nil {
		t.Fatalf("parseArgs healthcheck: %v", err)
	}
	if !o.healthcheck {
		t.Error("healthcheck = false, want true")
	}

	for _, bad := range [][]string{{"-port", "0"}, {"-port", "70000"}, {"-port", "abc"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("parseArgs(%v) = nil error, want invalid port error", bad)
		}
	}
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"HC_URL", "HC_RW_KEY", "IMMICH_URL", "IMMICH_KEY",
		"CERT_G_ADDR", "CERT_G_NAME", "CERT_O_ADDR", "CERT_O_NAME",
		"CF_ACCOUNT_ID", "CF_KV_NAMESPACE_ID", "CF_KV_API_TOKEN",
		"CF_API_TOKEN", "CF_PAGES_PROJECT",
	} {
		t.Setenv(k, "")
	}
}

func silenceLogs(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func TestLoadConfigWithoutPublishNeedsNoKV(t *testing.T) {
	clearConfigEnv(t)
	silenceLogs(t)

	cfg, err := loadConfig(false)
	if err != nil {
		t.Fatalf("loadConfig(false) = %v, want nil", err)
	}
	if cfg.kvToken != "" || cfg.namespaceID != "" || cfg.accountID != "" {
		t.Errorf("cfg = %+v, want zero KV fields", cfg)
	}
}

func TestLoadConfigPublishNamesMissingVars(t *testing.T) {
	clearConfigEnv(t)
	silenceLogs(t)

	_, err := loadConfig(true)
	if err == nil {
		t.Fatal("loadConfig(true) = nil error, want missing KV env error")
	}
	msg := err.Error()
	for _, name := range []string{"CF_ACCOUNT_ID", "CF_KV_NAMESPACE_ID", "CF_KV_API_TOKEN"} {
		if !strings.Contains(msg, name) {
			t.Errorf("error %q does not name %s", msg, name)
		}
	}
	if !strings.Contains(msg, "cannot publish") {
		t.Errorf("error %q lacks %q prefix", msg, "cannot publish")
	}
}

func TestLoadConfigPublishNamesOnlyMissingVar(t *testing.T) {
	clearConfigEnv(t)
	silenceLogs(t)
	t.Setenv("CF_ACCOUNT_ID", "acct")
	t.Setenv("CF_KV_NAMESPACE_ID", "ns")

	_, err := loadConfig(true)
	if err == nil {
		t.Fatal("loadConfig(true) = nil error, want missing token error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "CF_KV_API_TOKEN") {
		t.Errorf("error %q does not name CF_KV_API_TOKEN", msg)
	}
	if strings.Contains(msg, "CF_ACCOUNT_ID") || strings.Contains(msg, "CF_KV_NAMESPACE_ID") {
		t.Errorf("error %q names variables that are set", msg)
	}
}

func TestLoadConfigNeverPrintsToken(t *testing.T) {
	clearConfigEnv(t)
	silenceLogs(t)
	t.Setenv("CF_ACCOUNT_ID", "acct")
	t.Setenv("CF_KV_API_TOKEN", "s3cr3t-token-value")

	_, err := loadConfig(true)
	if err == nil {
		t.Fatal("loadConfig(true) = nil error, want missing namespace error")
	}
	if strings.Contains(err.Error(), "s3cr3t-token-value") {
		t.Errorf("error leaks the token value: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "CF_KV_NAMESPACE_ID") {
		t.Errorf("error %q does not name CF_KV_NAMESPACE_ID", err.Error())
	}
}

func TestLoadConfigPublishKeepsTokensSeparate(t *testing.T) {
	clearConfigEnv(t)
	silenceLogs(t)
	t.Setenv("CF_ACCOUNT_ID", "acct")
	t.Setenv("CF_KV_NAMESPACE_ID", "ns")
	t.Setenv("CF_KV_API_TOKEN", "kv-tok")
	t.Setenv("CF_API_TOKEN", "pages-tok")
	t.Setenv("CF_PAGES_PROJECT", "personal-website")
	t.Setenv("CERT_G_ADDR", "g.example.com:443")
	t.Setenv("CERT_G_NAME", "grey.example.com")
	t.Setenv("CERT_O_ADDR", "o.example.com:443")
	t.Setenv("CERT_O_NAME", "example.com")

	cfg, err := loadConfig(true)
	if err != nil {
		t.Fatalf("loadConfig(true) = %v, want nil", err)
	}
	if cfg.kvToken != "kv-tok" {
		t.Errorf("kvToken = %q, want %q", cfg.kvToken, "kv-tok")
	}
	if cfg.pagesToken != "pages-tok" {
		t.Errorf("pagesToken = %q, want %q", cfg.pagesToken, "pages-tok")
	}
	if cfg.accountID != "acct" || cfg.namespaceID != "ns" || cfg.project != "personal-website" {
		t.Errorf("ids/project = %+v, want acct/ns/personal-website", cfg)
	}
	if cfg.gCertAddr != "g.example.com:443" || cfg.gCertName != "grey.example.com" {
		t.Errorf("gCert = %q/%q", cfg.gCertAddr, cfg.gCertName)
	}
	if cfg.oCertAddr != "o.example.com:443" || cfg.oCertName != "example.com" {
		t.Errorf("oCert = %q/%q", cfg.oCertAddr, cfg.oCertName)
	}
}
