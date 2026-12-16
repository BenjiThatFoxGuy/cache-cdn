package main

import (
	"log"
)

func main() {
	cfg := LoadConfig()
	srv := NewServer(cfg)

	log.Printf("cache-cdn starting with %d pair(s)", len(cfg.Pairs))
	for _, p := range cfg.Pairs {
		log.Printf("  pair %d: port %d cold=%s hot=%s strip=%q workers=%d maxage=%ds",
			p.Index, p.Port, p.ColdDir, p.HotDir, p.StripPrefix, p.BackfillWorkers, p.CacheMaxAge)
	}

	srv.Start()
}
