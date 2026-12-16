package main

import (
	"log"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	// Listen address
	ListenAddr string

	// Cold storage directory (source of truth - durable storage mount)
	ColdDir string

	// Hot cache directory (optional - fast/ephemeral storage mount)
	// When present, files are served from here first. On miss, served
	// from ColdDir and async-copied to HotDir.
	HotDir string

	// Optional path prefix to strip from request URLs.
	StripPrefix string

	// Backfill concurrency limit (cold → hot copies)
	BackfillWorkers int

	// Cache-Control max-age for served responses (seconds)
	CacheMaxAge int
}

func LoadConfig() Config {
	workers, _ := strconv.Atoi(envOr("BACKFILL_WORKERS", "4"))
	maxAge, _ := strconv.Atoi(envOr("CACHE_MAX_AGE", "86400"))

	cfg := Config{
		ListenAddr:      envOr("LISTEN_ADDR", ":8080"),
		ColdDir:         envOr("COLD_DIR", "/cold"),
		HotDir:          os.Getenv("HOT_DIR"),
		StripPrefix:     os.Getenv("STRIP_PREFIX"),
		BackfillWorkers: workers,
		CacheMaxAge:     maxAge,
	}

	if cfg.ColdDir == "" {
		log.Fatal("COLD_DIR is required")
	}

	cfg.StripPrefix = strings.TrimRight(cfg.StripPrefix, "/")

	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
