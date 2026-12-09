package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/awaleha/stygai-status/internal/backup"
	"github.com/awaleha/stygai-status/internal/care"
	"github.com/awaleha/stygai-status/internal/cert"
	"github.com/awaleha/stygai-status/internal/docker"
	"github.com/awaleha/stygai-status/internal/healthchecks"
	"github.com/awaleha/stygai-status/internal/host"
	"github.com/awaleha/stygai-status/internal/immich"
	"github.com/awaleha/stygai-status/internal/pages"
	"github.com/awaleha/stygai-status/internal/snapshot"
	"github.com/awaleha/stygai-status/internal/system"
	"github.com/awaleha/stygai-status/internal/ticker"
	"github.com/awaleha/stygai-status/internal/zfs"
	"github.com/joho/godotenv"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"dur", time.Since(start))
	})
}

func healthzHandler(w http.ResponseWriter, _ *http.Request) {
	w.Write([]byte("ok"))
}

type snapshotBuilder interface {
	Build(ctx context.Context) snapshot.Snapshot
}

func statusHandler(b snapshotBuilder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		s := b.Build(ctx)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, s)
	}
}

func newMux(snap snapshotBuilder) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthzHandler)
	mux.HandleFunc("GET /api/status", statusHandler(snap))
	return mux
}

var version = "dev"
var commit = "unknown"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	hasV := flag.Bool("version", false, "version of this tool")
	flag.Parse()
	if *hasV {
		fmt.Printf("stygai-status %s (commit %s)\n", version, commit)
		os.Exit(0)
	}

	if flag.Arg(0) == "healthcheck" {
		client := &http.Client{
			Timeout: 2 * time.Second,
		}
		req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:8082/healthz", nil)
		if err != nil {
			slog.Error("creating healthcheck request")
			os.Exit(1)
		}
		resp, err := client.Do(req)
		if err != nil {
			slog.Error("executing healthcheck request")
			os.Exit(1)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			slog.Error("reading healthcheck response body")
			os.Exit(1)
		}
		if resp.StatusCode == 200 && string(body) == "ok" {
			os.Exit(0)
		} else {
			slog.Error("healthcheck response:", "status", resp.Status, "body", string(body))
			os.Exit(1)
		}

	}

	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		slog.Error("error loading .env file", "err", err)
		os.Exit(1)
	}

	hcURL, hcKey := os.Getenv("HC_URL"), os.Getenv("HC_KEY")
	if hcURL == "" || hcKey == "" {
		slog.Warn("healthchecks not configured; backup and checks omitted")
	}
	hc := healthchecks.New(hcURL, hcKey)

	hcRWKey := os.Getenv("HC_RW_KEY")
	var history func(context.Context) (backup.History, error)
	if hcRWKey != "" {
		hcRW := healthchecks.New(hcURL, hcRWKey)
		hd := backup.HistoryDeps{
			List:  hcRW.List,
			Pings: hcRW.Pings,
			Now:   time.Now,
		}
		history = hd.Collect
	} else {
		slog.Warn("healthchecks read-write key not configured; backups and streak omitted")
		history = func(context.Context) (backup.History, error) {
			return backup.History{}, healthchecks.ErrNotConfigured
		}
	}

	backups := backup.Deps{List: hc.List}

	immichURL, immichKey := os.Getenv("IMMICH_URL"), os.Getenv("IMMICH_KEY")
	if immichURL == "" || immichKey == "" {
		slog.Warn("immich not configured; photos omitted")
	}
	ic := immich.New(immichURL, immichKey)

	careDeps := care.Deps{
		GCert:  cert.DaysFor("traefik:443", "home.awalehassan.com"),
		OCert:  cert.DaysFor("awalehassan.com:443", "awalehassan.com"),
		Checks: hc.List,
	}

	cfToken, cfAccount, cfProject := os.Getenv("CF_API_TOKEN"), os.Getenv("CF_ACCOUNT_ID"), os.Getenv("CF_PAGES_PROJECT")
	if cfToken == "" || cfAccount == "" || cfProject == "" {
		slog.Warn("cloudflare pages not configured; builds omitted")
	}
	pc := pages.New("https://api.cloudflare.com/client/v4", cfAccount, cfProject, cfToken)

	builder := snapshot.NewBuilder(version, snapshot.Deps{
		Host:    host.Collect,
		System:  system.Collect,
		ZFS:     zfs.Status,
		Backups: backups.Collect,
		History: history,
		Docker:  docker.List,
		Care:    careDeps.Collect,
		Library: ic.Collect,
		Site:    pc.Collect,
	}, slog.Default())
	builder.Ticker = ticker.Build
	mux := newMux(builder)

	srv := &http.Server{
		Addr:              ":8082",
		Handler:           withRequestLog(mux),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		slog.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("shutdown", "err", err)
		}
	}()

	slog.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
	<-done
}
