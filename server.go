package main

import (
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Server runs one HTTP listener per configured Pair, each on its own port.
type Server struct {
	listeners []*http.Server
}

// handler serves a single (cold, hot) pair. One instance per pair.
// Embeds Pair so its fields (ColdDir, HotDir, StripPrefix, Port, ...) promote.
type handler struct {
	Pair
	backfill   chan backfillJob
	inflight   map[string]struct{}
	inflightMu sync.Mutex
}

type backfillJob struct {
	key      string
	coldPath string
	hotPath  string
}

func NewServer(cfg Config) *Server {
	s := &Server{}
	for _, p := range cfg.Pairs {
		h := &handler{
			Pair:     p,
			backfill: make(chan backfillJob, 256),
			inflight: make(map[string]struct{}),
		}
		if h.hotEnabled() {
			for i := 0; i < p.BackfillWorkers; i++ {
				go h.backfillWorker()
			}
		}
		s.listeners = append(s.listeners, &http.Server{Addr: fmt.Sprintf(":%d", p.Port), Handler: h})
	}
	return s
}

// Start launches one goroutine per pair and blocks forever.
func (s *Server) Start() {
	for _, ls := range s.listeners {
		ls := ls
		go func() {
			if err := ls.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("[%s] %v", ls.Addr, err)
			}
		}()
	}
	log.Printf("serving %d pair(s) on ports %v", len(s.listeners), s.addrs())
	select {}
}

func (s *Server) addrs() []string {
	out := make([]string, len(s.listeners))
	for i, ls := range s.listeners {
		out[i] = ls.Addr
	}
	return out
}

// ServeHTTP implements http.Handler for a single pair.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		corsHeaders(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if r.URL.Path == "/health" {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	key := strings.TrimPrefix(r.URL.Path, "/")
	if h.StripPrefix != "" {
		key = strings.TrimPrefix(key, strings.TrimPrefix(h.StripPrefix, "/")+"/")
	}
	if key == "" {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	ct := mimeFromPath(key)

	// 1. Check hot cache
	if h.hotEnabled() {
		hotPath := filepath.Join(h.HotDir, filepath.FromSlash(key))
		if f, stat, ok := openFile(hotPath); ok {
			defer f.Close()
			h.serveStream(w, r, f, ct, stat.Size(), "hot")
			return
		}
	}

	// 2. Serve from cold storage
	coldPath := filepath.Join(h.ColdDir, filepath.FromSlash(key))
	f, stat, ok := openFile(coldPath)
	if !ok {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	h.serveStream(w, r, f, ct, stat.Size(), "cold")

	// 3. Async backfill cold -> hot
	if h.hotEnabled() {
		hotPath := filepath.Join(h.HotDir, filepath.FromSlash(key))
		h.enqueueBackfill(key, coldPath, hotPath)
	}
}

func (h *handler) serveStream(w http.ResponseWriter, r *http.Request, body io.ReadCloser, contentType string, size int64, source string) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	corsHeaders(w)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", h.CacheMaxAge))
	w.Header().Set("X-Cache", source)
	if size >= 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		io.Copy(w, body)
	}
}

func (h *handler) hotEnabled() bool {
	return h.HotDir != "" && dirExists(h.HotDir)
}

func (h *handler) enqueueBackfill(key, coldPath, hotPath string) {
	select {
	case h.backfill <- backfillJob{key: key, coldPath: coldPath, hotPath: hotPath}:
	default:
		log.Printf("[backfill %d] queue full, dropping %s", h.Index, key)
	}
}

func (h *handler) backfillWorker() {
	for job := range h.backfill {
		if !h.markInflight(job.key) {
			continue
		}
		err := copyFile(job.coldPath, job.hotPath)
		h.clearInflight(job.key)
		if err != nil {
			log.Printf("[backfill %d] %s: %v", h.Index, job.key, err)
		} else {
			log.Printf("[backfill %d] done %s", h.Index, job.key)
		}
	}
}

func (h *handler) markInflight(key string) bool {
	h.inflightMu.Lock()
	defer h.inflightMu.Unlock()
	if _, ok := h.inflight[key]; ok {
		return false
	}
	h.inflight[key] = struct{}{}
	return true
}

func (h *handler) clearInflight(key string) {
	h.inflightMu.Lock()
	defer h.inflightMu.Unlock()
	delete(h.inflight, key)
}

// --- helpers ---

func corsHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range")
	w.Header().Set("Access-Control-Max-Age", "86400")
}

func mimeFromPath(path string) string {
	ext := filepath.Ext(path)
	if ext == "" {
		return "application/octet-stream"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func openFile(path string) (*os.File, os.FileInfo, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	stat, err := f.Stat()
	if err != nil || stat.IsDir() {
		f.Close()
		return nil, nil, false
	}
	return f, stat, true
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}
