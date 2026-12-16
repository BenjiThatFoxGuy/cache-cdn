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

type Server struct {
	cfg      Config
	backfill chan backfillJob
}

type backfillJob struct {
	key      string
	coldPath string
	hotPath  string
}

func NewServer(cfg Config) *Server {
	s := &Server{
		cfg:      cfg,
		backfill: make(chan backfillJob, 256),
	}

	if s.hotEnabled() {
		for i := 0; i < cfg.BackfillWorkers; i++ {
			go s.backfillWorker()
		}
	}

	return s
}

func (s *Server) hotEnabled() bool {
	return s.cfg.HotDir != "" && dirExists(s.cfg.HotDir)
}

func (s *Server) backfillWorker() {
	for job := range s.backfill {
		if !markInflight(job.key) {
			continue
		}
		err := copyFile(job.coldPath, job.hotPath)
		clearInflight(job.key)
		if err != nil {
			log.Printf("[backfill] %s: %v", job.key, err)
		} else {
			log.Printf("[backfill] done %s", job.key)
		}
	}
}

func (s *Server) enqueueBackfill(key, coldPath, hotPath string) {
	select {
	case s.backfill <- backfillJob{key: key, coldPath: coldPath, hotPath: hotPath}:
	default:
		log.Printf("[backfill] queue full, dropping %s", key)
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	if s.cfg.StripPrefix != "" {
		key = strings.TrimPrefix(key, strings.TrimPrefix(s.cfg.StripPrefix, "/")+"/")
	}
	if key == "" {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	ct := mimeFromPath(key)

	// 1. Check hot cache
	if s.hotEnabled() {
		hotPath := filepath.Join(s.cfg.HotDir, filepath.FromSlash(key))
		if f, stat, ok := openFile(hotPath); ok {
			defer f.Close()
			s.serveStream(w, r, f, ct, stat.Size(), "hot")
			return
		}
	}

	// 2. Serve from cold storage
	coldPath := filepath.Join(s.cfg.ColdDir, filepath.FromSlash(key))
	f, stat, ok := openFile(coldPath)
	if !ok {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	s.serveStream(w, r, f, ct, stat.Size(), "cold")

	// 3. Async backfill cold → hot
	if s.hotEnabled() {
		hotPath := filepath.Join(s.cfg.HotDir, filepath.FromSlash(key))
		s.enqueueBackfill(key, coldPath, hotPath)
	}
}

func (s *Server) serveStream(w http.ResponseWriter, r *http.Request, body io.ReadCloser, contentType string, size int64, source string) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	corsHeaders(w)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", s.cfg.CacheMaxAge))
	w.Header().Set("X-Cache", source)
	if size >= 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		io.Copy(w, body)
	}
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

var (
	inflightMu   sync.Mutex
	inflightKeys = make(map[string]bool)
)

func markInflight(key string) bool {
	inflightMu.Lock()
	defer inflightMu.Unlock()
	if inflightKeys[key] {
		return false
	}
	inflightKeys[key] = true
	return true
}

func clearInflight(key string) {
	inflightMu.Lock()
	defer inflightMu.Unlock()
	delete(inflightKeys, key)
}
