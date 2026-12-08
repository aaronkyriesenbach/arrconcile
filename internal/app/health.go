package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

type Status struct {
	Ready           bool      `json:"ready"`
	LastRun         time.Time `json:"lastRun"`
	LastSuccess     time.Time `json:"lastSuccess"`
	Drift           int       `json:"lastDrift"`
	Warnings        int       `json:"lastWarnings"`
	Errors          []string  `json:"lastErrors,omitempty"`
	Failures        int       `json:"consecutiveFailures"`
	HolyArrsVersion string    `json:"holyarrsVersion,omitempty"`
}

type StatusBoard struct {
	mu sync.Mutex
	s  Status
}

func (b *StatusBoard) Update(fn func(*Status)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fn(&b.s)
}

func (b *StatusBoard) Snapshot() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.s
}

func healthHandler(b *StatusBoard) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		s := b.Snapshot()
		w.Header().Set("Content-Type", "application/json")
		if !s.Ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(s)
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b.Snapshot())
	})
	return mux
}

func serveHealth(ctx context.Context, addr string, b *StatusBoard) (func(), error) {
	if addr == "" {
		return func() {}, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: healthHandler(b), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return
		}
	}()
	return func() {
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}, nil
}
