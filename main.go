// Command deye-go-exporter publishes the readings of a Deye hybrid inverter as
// Prometheus metrics. It only ever reads from the inverter.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/devops247-online/deye-go-exporter/internal/config"
	"github.com/devops247-online/deye-go-exporter/internal/deye"
	"github.com/devops247-online/deye-go-exporter/internal/metrics"
	"github.com/devops247-online/deye-go-exporter/internal/poller"
	"github.com/devops247-online/deye-go-exporter/internal/solarman"
)

const (
	requestTimeout = 5 * time.Second
	slowInterval   = 5 * time.Minute
	maxBackoff     = time.Minute
)

var version = "dev" // set by the linker in releases

// pickVersion prefers the linked version. "go install" does not set one, but the
// toolchain records the module version.
func pickVersion(linked, module string) string {
	if linked != "dev" || module == "" || module == "(devel)" {
		return linked
	}
	return module
}

func main() {
	if info, ok := debug.ReadBuildInfo(); ok {
		version = pickVersion(version, info.Main.Version)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	switch {
	case errors.Is(err, flag.ErrHelp):
	case err != nil:
		fmt.Fprintln(os.Stderr, "deye-go-exporter:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		return err
	}
	if cfg.Version {
		_, err := fmt.Fprintln(stdout, "deye-go-exporter", version, runtime.Version())
		return err
	}
	reader, err := newReader(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	if cfg.Probe {
		return probe(ctx, reader, stdout)
	}
	return serve(ctx, cfg, reader, slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel})))
}

// newReader opens the configured transport. Another one needs a case here and one in
// the config package, for its default port and settings; nothing else above it changes.
func newReader(cfg config.Config) (deye.RegisterReader, error) {
	switch cfg.Transport {
	case config.TransportSolarman:
		return solarman.New(solarman.Config{
			Addr: cfg.Addr, Serial: cfg.LoggerSerial, Unit: cfg.ModbusID, Timeout: requestTimeout,
		}), nil
	default:
		return nil, fmt.Errorf("transport %q has no client", cfg.Transport)
	}
}

func serve(ctx context.Context, cfg config.Config, reader deye.RegisterReader, log *slog.Logger) error {
	var p *poller.Poller
	m := metrics.New(func() poller.State { return p.State() }, cfg.StaleAfter,
		metrics.BuildInfo{Version: version, GoVersion: runtime.Version()})
	p = poller.New(poller.Config{Interval: cfg.PollInterval, SlowInterval: slowInterval, MaxBackoff: maxBackoff}, reader, m, log)

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           metrics.Handler(m, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Info("listening", "addr", listener.Addr().String(), "version", version,
		"transport", cfg.Transport, "poll_interval", cfg.PollInterval.String())

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	polling, serving := make(chan error, 1), make(chan error, 1)
	go func() { polling <- p.Run(ctx) }()
	go func() { serving <- server.Serve(listener) }()

	select {
	case err = <-polling: // cancelled, or an unsupported inverter
	case err = <-serving:
		cancel()
		return errors.Join(fmt.Errorf("HTTP server: %w", err), <-polling)
	}
	// The parent context is already cancelled, and a scrape may still be running.
	shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	return errors.Join(err, server.Shutdown(shutdown))
}
