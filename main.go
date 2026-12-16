package main

import (
	"log"
	"net/http"
)

func main() {
	cfg := LoadConfig()
	srv := NewServer(cfg)

	log.Printf("cache-cdn starting on %s", cfg.ListenAddr)
	log.Printf("  cold: %s", cfg.ColdDir)
	if srv.hotEnabled() {
		log.Printf("  hot:  %s", cfg.HotDir)
		log.Printf("  backfill workers: %d", cfg.BackfillWorkers)
	} else {
		log.Printf("  hot:  disabled (serve mode)")
	}
	log.Printf("  cache max-age: %ds", cfg.CacheMaxAge)

	if err := http.ListenAndServe(cfg.ListenAddr, srv); err != nil {
		log.Fatalf("listen: %v", err)
	}
}
