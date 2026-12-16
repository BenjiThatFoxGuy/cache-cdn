package main

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
)

// Pair is one (cold, hot) storage tier served on its own port.
type Pair struct {
	Index           int
	ColdDir         string
	HotDir          string // empty = serve mode (no cache)
	StripPrefix     string
	Port            int
	BackfillWorkers int
	CacheMaxAge     int
}

type Config struct {
	Pairs []Pair
}

// LoadConfig builds the list of pairs. A single pair is the default: set
// COLD_DIR (optionally HOT_DIR / STRIP_PREFIX). Multiple pairs are optional
// and detected from indexed env vars COLD_DIR_0, COLD_DIR_1, ...
// (and HOT_DIR_<i>, STRIP_PREFIX_<i>, PORT_<i>). Pair 0 (whether single or
// multi) listens on LISTEN_ADDR, or 8080 if unset. Any extra pairs go up
// sequentially from there (PORT_<i> overrides a single pair's port).
func LoadConfig() Config {
	workers, _ := strconv.Atoi(envOr("BACKFILL_WORKERS", "4"))
	maxAge, _ := strconv.Atoi(envOr("CACHE_MAX_AGE", "86400"))

	// Base port for pair 0: LISTEN_ADDR, else 8080.
	basePort := 8080
	if la := os.Getenv("LISTEN_ADDR"); la != "" {
		basePort = parsePort(la, basePort)
	}

	cfg := Config{}

	// Detect indexed pairs: COLD_DIR_<i> present.
	for i := 0; ; i++ {
		cold := os.Getenv(fmt.Sprintf("COLD_DIR_%d", i))
		if cold == "" {
			if i == 0 {
				// single pair is the DEFAULT: COLD_DIR (no index) = pair 0
				cold = os.Getenv("COLD_DIR")
				if cold == "" {
					log.Fatal("COLD_DIR (or COLD_DIR_0) is required")
				}
				cfg.Pairs = append(cfg.Pairs, Pair{
					Index:           0,
					ColdDir:         cold,
					HotDir:          os.Getenv("HOT_DIR"),
					StripPrefix:     os.Getenv("STRIP_PREFIX"),
					Port:            basePort,
					BackfillWorkers: workers,
					CacheMaxAge:     maxAge,
				})
			}
			break
		}

		port := basePort + i // sequential from base
		if p := os.Getenv(fmt.Sprintf("PORT_%d", i)); p != "" {
			if v, err := strconv.Atoi(p); err == nil {
				port = v
			}
		}
		cfg.Pairs = append(cfg.Pairs, Pair{
			Index:           i,
			ColdDir:         cold,
			HotDir:          os.Getenv(fmt.Sprintf("HOT_DIR_%d", i)),
			StripPrefix:     os.Getenv(fmt.Sprintf("STRIP_PREFIX_%d", i)),
			Port:            port,
			BackfillWorkers: workers,
			CacheMaxAge:     maxAge,
		})
	}

	for i := range cfg.Pairs {
		cfg.Pairs[i].StripPrefix = strings.TrimRight(cfg.Pairs[i].StripPrefix, "/")
	}
	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// parsePort extracts a port from a listen address like ":8080", "0.0.0.0:8080",
// or a bare "8080". Returns fallback if no port can be parsed.
func parsePort(addr string, fallback int) int {
	if addr == "" {
		return fallback
	}
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		if p, err := strconv.Atoi(addr[i+1:]); err == nil {
			return p
		}
	}
	if p, err := strconv.Atoi(addr); err == nil {
		return p
	}
	return fallback
}
