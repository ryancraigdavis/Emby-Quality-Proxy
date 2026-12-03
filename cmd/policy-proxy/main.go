package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"emby-policy-proxy/internal/admin"
	"emby-policy-proxy/internal/capture"
	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/playback"
	"emby-policy-proxy/internal/policy"
	"emby-policy-proxy/internal/proxy"
	"emby-policy-proxy/internal/substitute"
)

const shutdownGrace = 10 * time.Second

// version is the git commit the image was built from, set at build time.
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("policy-proxy", flag.ContinueOnError)
	configPath := flags.String("config", "/etc/policy/policy.yaml", "path to policy.yaml")
	probeURL := flags.String("healthcheck", "", "GET this URL, exit 0 if it answers 200, then quit")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *probeURL != "" {
		return admin.Probe(*probeURL)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	return serve(cfg)
}

func serve(cfg config.Config) error {
	logger := newLogger(cfg)
	logger.Info("starting", "version", version, "mode", cfg.Mode)
	servers, err := buildServers(cfg, logger)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, len(servers))
	for _, srv := range servers {
		go listen(srv, logger, failed)
	}
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	shutdown(servers)
	return err
}

func newLogger(cfg config.Config) *slog.Logger {
	level, _ := cfg.Logging.SlogLevel()
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

func buildServers(cfg config.Config, logger *slog.Logger) ([]*http.Server, error) {
	upstream, err := cfg.Emby.Upstream()
	if err != nil {
		return nil, err
	}
	behindCaddy := proxy.Resolver{Trusted: cfg.Network.TrustedProxies}
	servers := []*http.Server{
		newServer(cfg.Listen.Proxy, pipeline(cfg, logger, upstream, behindCaddy, "proxy")),
		newServer(cfg.Listen.Admin, admin.Handler()),
	}
	if cfg.Listen.Test != "" {
		servers = append(servers, newServer(cfg.Listen.Test, pipeline(cfg, logger, upstream, proxy.Resolver{}, "test")))
	}
	return servers, nil
}

// pipeline builds one listener's handler. The test listener gets an empty Resolver:
// clients reach it directly, so it must never trust forwarding headers.
func pipeline(cfg config.Config, logger *slog.Logger, upstream *url.URL, resolver proxy.Resolver, listener string) http.Handler {
	forwarder := proxy.NewForwarder(proxy.Options{Upstream: upstream, Resolver: resolver, Logger: logger})
	enforce := cfg.Mode == config.ModeEnforce
	rules := &playback.Handler{Policy: policy.New(cfg), Enforce: enforce, MaxBody: cfg.Capture.MaxBodyBytes, Logger: logger}
	files := &substitute.Handler{Policy: policy.New(cfg), Enforce: enforce, Logger: logger, Now: time.Now}
	handler := rules.Middleware(files.Middleware(forwarder))
	return proxy.Chain(withCapture(cfg, logger, handler), proxy.Recover(logger), proxy.AccessLog(logger, resolver, listener))
}

func withCapture(cfg config.Config, logger *slog.Logger, next http.Handler) http.Handler {
	if !cfg.Capture.Enabled {
		return next
	}
	recorder := &capture.Recorder{Dir: cfg.Capture.Dir, MaxBody: cfg.Capture.MaxBodyBytes, Logger: logger, Now: time.Now}
	return recorder.Middleware(next)
}

// newServer sets no read or write timeout: media responses and websockets run for hours.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}

func listen(srv *http.Server, logger *slog.Logger, failed chan<- error) {
	logger.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		failed <- fmt.Errorf("listen %s: %w", srv.Addr, err)
	}
}

func shutdown(servers []*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	for _, srv := range servers {
		srv.Shutdown(ctx)
	}
}
