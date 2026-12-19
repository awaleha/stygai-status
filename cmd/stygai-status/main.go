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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/awaleha/stygai-status/internal/backup"
	"github.com/awaleha/stygai-status/internal/care"
	"github.com/awaleha/stygai-status/internal/cert"
	"github.com/awaleha/stygai-status/internal/docker"
	"github.com/awaleha/stygai-status/internal/healthchecks"
	"github.com/awaleha/stygai-status/internal/homepage"
	"github.com/awaleha/stygai-status/internal/host"
	"github.com/awaleha/stygai-status/internal/immich"
	"github.com/awaleha/stygai-status/internal/kv"
	"github.com/awaleha/stygai-status/internal/pages"
	"github.com/awaleha/stygai-status/internal/publisher"
	"github.com/awaleha/stygai-status/internal/snapshot"
	"github.com/awaleha/stygai-status/internal/system"
	"github.com/awaleha/stygai-status/internal/ticker"
	"github.com/awaleha/stygai-status/internal/zfs"
	"github.com/joho/godotenv"
)

var version, commit = "dev", "unknown"

const (
	defaultPort = "9798"
	loopback    = "127.0.0.1"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("error loading .env: %w", err)
	}

	opts, err := parseArgs(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if opts.version {
		fmt.Printf("stygai-status %s (commit %s)\n", version, commit)
		return nil
	}

	if opts.healthcheck {
		return healthcheck(ctx, fmt.Sprintf("http://%s:%d/healthz", loopback, opts.port))
	}

	cfg, err := loadConfig(opts.publish || opts.publishOnce)
	if err != nil {
		return err
	}

	builder := newBuilder(cfg, version, slog.Default())
	sink := kv.New("https://api.cloudflare.com/client/v4", cfg.accountID, cfg.namespaceID, "status", cfg.kvToken)

	if opts.publishOnce {
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		snap := builder.Build(tctx)
		cancel()
		if snap.Empty() {
			return fmt.Errorf("empty snapshot")
		}
		if err := sink.Publish(ctx, snap); err != nil {
			return fmt.Errorf("publishing snapshot: %w", err)
		}
		slog.Info("published once")
		return nil
	}

	latest := &publisher.Latest{}
	var pub *publisher.Publisher
	var pubDone chan struct{}
	if opts.publish {
		pub = publisher.New(opts.publishEvery, builder, sink, latest, slog.Default())
		pubDone = make(chan struct{})
		go func() {
			defer close(pubDone)
			pub.Run(ctx)
		}()
	}

	var pubStatus publisherStatus = publisher.Disabled{}
	if pub != nil {
		pubStatus = pub
	}
	allowBuild := !opts.publish

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(opts.port),
		Handler:           withRequestLog(newMux(builder, latest, pubStatus, allowBuild)),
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
		return fmt.Errorf("server: %w", err)
	}

	<-done
	if pubDone != nil {
		<-pubDone
	}
	return nil
}

type latestSnapshot interface {
	Get() (snapshot.Snapshot, bool)
}

func statusHandler(b snapshotBuilder, latest latestSnapshot, allowBuild bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		if s, ok := latest.Get(); ok {
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(s)
		} else if allowBuild {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			s := b.Build(ctx)
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(s)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"no published snapshot"}`))
		}
	}
}

func homepageHandler(b snapshotBuilder, latest latestSnapshot, allowBuild bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		if s, ok := latest.Get(); ok {
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(homepage.View(s, time.Now()))
		} else if allowBuild {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			s := b.Build(ctx)
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(homepage.View(s, time.Now()))
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"no published snapshot"}`))
		}
	}

}

func newMux(snap snapshotBuilder, latest latestSnapshot, pub publisherStatus, allowBuild bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/status", statusHandler(snap, latest, allowBuild))
	mux.HandleFunc("GET /api/homepage", homepageHandler(snap, latest, allowBuild))
	mux.HandleFunc("GET /api/v2/publisher", publisherStatusHandler(pub))
	return mux
}

type publisherStatus interface {
	Status() publisher.Status
}

func publisherStatusHandler(p publisherStatus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(p.Status())
	}
}

type options struct {
	port         int
	version      bool
	publish      bool
	publishEvery time.Duration
	publishOnce  bool
	healthcheck  bool
}

func parseArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("stygai-status", flag.ContinueOnError)
	portDefault := os.Getenv("STYGAI_STATUS_PORT")
	if portDefault == "" {
		portDefault = defaultPort
	}
	port := fs.String("port", portDefault, "listen port")
	fs.BoolVar(&o.version, "version", false, "version of this tool")
	fs.BoolVar(&o.publish, "publish", false, "publish snapshots to Cloudflare KV")
	fs.DurationVar(&o.publishEvery, "publish-every", 120*time.Second, "snapshot publish cadence")
	fs.BoolVar(&o.publishOnce, "publish-once", false, "publish one snapshot and exit")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	p, err := strconv.Atoi(*port)
	if err != nil || p < 1 || p > 65535 {
		return options{}, fmt.Errorf("invalid -port %q", *port)
	}
	o.port = p
	o.healthcheck = fs.Arg(0) == "healthcheck"
	return o, nil
}

func healthcheck(ctx context.Context, url string) error {
	client := &http.Client{
		Timeout: 2 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("creating healthcheck request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("executing healthcheck request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading healthcheck response body: %w", err)
	}
	if resp.StatusCode == http.StatusOK && string(body) == "ok" {
		return nil
	}
	return fmt.Errorf("healthcheck: status=%s body=%q", resp.Status, string(body))
}

type config struct {
	hcURL, hcRWKey       string
	immichURL, immichKey string
	gCertAddr, gCertName string
	oCertAddr, oCertName string
	accountID            string
	namespaceID          string
	project              string
	kvToken              string
	pagesToken           string
}

func loadConfig(needPublish bool) (config, error) {

	c := config{
		hcURL:       os.Getenv("HC_URL"),
		hcRWKey:     os.Getenv("HC_RW_KEY"),
		immichURL:   os.Getenv("IMMICH_URL"),
		immichKey:   os.Getenv("IMMICH_KEY"),
		gCertAddr:   os.Getenv("CERT_G_ADDR"),
		gCertName:   os.Getenv("CERT_G_NAME"),
		oCertAddr:   os.Getenv("CERT_O_ADDR"),
		oCertName:   os.Getenv("CERT_O_NAME"),
		accountID:   os.Getenv("CF_ACCOUNT_ID"),
		namespaceID: os.Getenv("CF_KV_NAMESPACE_ID"),
		project:     os.Getenv("CF_PAGES_PROJECT"),
		kvToken:     os.Getenv("CF_KV_API_TOKEN"),
		pagesToken:  os.Getenv("CF_API_TOKEN"),
	}

	for _, w := range []struct {
		ok  bool
		msg string
	}{
		{c.hcURL != "" && c.hcRWKey != "",
			"healthchecks not configured; backups, history and checks omitted"},
		{c.immichURL != "" && c.immichKey != "",
			"immich not configured; photos omitted"},
		{c.pagesToken != "" && c.accountID != "" && c.project != "",
			"cloudflare pages not configured; builds omitted"},
		{c.gCertAddr != "" && c.gCertName != "",
			"g cert not configured; g cert days omitted"},
		{c.oCertAddr != "" && c.oCertName != "",
			"o cert not configured; o cert days omitted"},
	} {
		if !w.ok {
			slog.Warn(w.msg)
		}
	}

	if needPublish {
		var missing []string
		for _, r := range []struct{ name, val string }{
			{"CF_ACCOUNT_ID", c.accountID},
			{"CF_KV_NAMESPACE_ID", c.namespaceID},
			{"CF_KV_API_TOKEN", c.kvToken},
		} {
			if r.val == "" {
				missing = append(missing, r.name)
			}
		}
		if len(missing) > 0 {
			return config{}, fmt.Errorf("cannot publish: missing Cloudflare env: %s", strings.Join(missing, ", "))
		}
	}
	return c, nil
}

func newBuilder(cfg config, version string, log *slog.Logger) *snapshot.Builder {
	hcRW := healthchecks.New(cfg.hcURL, cfg.hcRWKey)
	hd := backup.HistoryDeps{
		Pings: hcRW.Pings,
		Now:   time.Now,
	}

	ic := immich.New(cfg.immichURL, cfg.immichKey)
	careDeps := care.Deps{
		GCert: cert.DaysFor(cfg.gCertAddr, cfg.gCertName),
		OCert: cert.DaysFor(cfg.oCertAddr, cfg.oCertName),
	}

	pc := pages.New("https://api.cloudflare.com/client/v4", cfg.accountID, cfg.project, cfg.pagesToken)

	b := snapshot.NewBuilder(version, snapshot.Deps{
		Checks:  hcRW.List,
		Host:    host.Collect,
		System:  system.Collect,
		ZFS:     zfs.Status,
		Backups: backup.Collect,
		History: hd.Collect,
		Docker:  docker.List,
		Care:    careDeps.Collect,
		Library: ic.Collect,
		Site:    pc.Collect,
	}, log)

	b.Ticker = ticker.Build
	return b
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

type snapshotBuilder interface {
	Build(ctx context.Context) snapshot.Snapshot
}
