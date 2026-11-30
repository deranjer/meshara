package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"meshara/internal/db"
	"meshara/internal/server"
	"meshara/web"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("Meshara stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	addr := os.Getenv("MESHARA_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	startup, cancelStartup := context.WithTimeout(ctx, 20*time.Second)
	pool, err := db.Open(startup, dsn)
	cancelStartup()
	if err != nil {
		return err
	}
	defer pool.Close()

	base := os.Getenv("MESHARA_LIBRARY_BASE")
	if base != "" {
		base, err = filepath.Abs(base)
		if err != nil {
			return err
		}
	}
	setupKey, configured := os.LookupEnv("MESHARA_SETUP_KEY")
	if !configured {
		setupKey = os.Getenv("MESHARA_PASSWORD")
	}
	service := server.New(ctx, pool, base, setupKey)
	if value := os.Getenv("MESHARA_SCAN_INTERVAL"); value != "" {
		interval, err := time.ParseDuration(value)
		if err != nil || interval <= 0 {
			return errors.New("MESHARA_SCAN_INTERVAL must be a positive duration")
		}
		service.Schedule(interval)
	}
	router := chi.NewRouter()
	router.Use(middleware.Recoverer)
	router.Use(service.Access)
	router.Use(middleware.Compress(5, "application/json"))
	router.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintln(w, "ok")
	})
	api := humachi.New(router, huma.DefaultConfig("Meshara API", "0.1.0"))
	service.Register(router, api)
	if err := service.MountMCP(router, api.OpenAPI(), os.Getenv("MESHARA_PUBLIC_URL")); err != nil {
		return err
	}
	router.Handle("/*", web.Handler())

	httpServer := &http.Server{Addr: addr, Handler: router, ReadHeaderTimeout: 5 * time.Second}
	serverDone := make(chan error, 1)
	go func() {
		slog.Info("Meshara listening", "address", addr)
		serverDone <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-serverDone:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdown)
	}
}
