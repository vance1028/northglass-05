package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/arcticexpress/coldchain/internal/app"
	"github.com/arcticexpress/coldchain/internal/scheduler"
	"github.com/arcticexpress/coldchain/internal/server"
	"github.com/arcticexpress/coldchain/internal/store"
)

// Config holds runtime configuration loaded from a JSON file with env overrides.
type Config struct {
	Listen               string `json:"listen"`
	DataFile             string `json:"data_file"`
	SchedulerTickSeconds int    `json:"scheduler_tick_seconds"`
}

func defaultConfig() Config {
	return Config{
		Listen:               ":49178",
		DataFile:             "data/state.json",
		SchedulerTickSeconds: 30,
	}
}

func loadConfig(path string) Config {
	cfg := defaultConfig()
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if v := os.Getenv("COLDCCHAIN_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("COLDCCHAIN_DATA_FILE"); v != "" {
		cfg.DataFile = v
	}
	if cfg.Listen == "" {
		cfg.Listen = ":49178"
	}
	if cfg.DataFile == "" {
		cfg.DataFile = "data/state.json"
	}
	if cfg.SchedulerTickSeconds <= 0 {
		cfg.SchedulerTickSeconds = 30
	}
	return cfg
}

func main() {
	cfgPath := flag.String("config", "config.json", "path to the JSON config file")
	flag.Parse()
	cfg := loadConfig(*cfgPath)

	st, err := store.Open(cfg.DataFile)
	if err != nil {
		log.Fatalf("open store at %s: %v", cfg.DataFile, err)
	}

	svc := app.New(st)
	sched := scheduler.New(svc, time.Duration(cfg.SchedulerTickSeconds)*time.Second)
	sched.Start()
	defer sched.Stop()

	srv := server.New(svc)
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("cold-chain slot coordination service listening on %s", cfg.Listen)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("shutdown signal received, draining...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("http shutdown: %v", err)
	}
	log.Println("service stopped")
}
