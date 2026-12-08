package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func noSleep(context.Context, time.Duration) error { return nil }

func newTestClient(t *testing.T, srv *httptest.Server, key KeyFunc) *Client {
	t.Helper()
	c, err := New(Options{BaseURL: srv.URL, Key: key, Sleep: noSleep})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRejectsBadBaseURL(t *testing.T) {
	for _, u := range []string{"", "localhost:6262", "ftp://x", "http://"} {
		if _, err := New(Options{BaseURL: u}); err == nil {
			t.Fatalf("%q should be rejected", u)
		}
	}
}

func TestSendsKeyAndParsesErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"another Source has that name","field":"name"}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, func() (string, error) { return "k1", nil })
	_, err := c.Post(context.Background(), "/sources", json.RawMessage(`{}`))
	if !IsStatus(err, 409) {
		t.Fatalf("want 409, got %v", err)
	}
	if err.Error() != "HTTP 409: another Source has that name (field name)" {
		t.Fatalf("unexpected message %q", err.Error())
	}
}

func TestRereadsKeyOnceAfter401(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Header.Get("X-Api-Key") != "new" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	var reads int32
	c := newTestClient(t, srv, func() (string, error) {
		if atomic.AddInt32(&reads, 1) == 1 {
			return "old", nil
		}
		return "new", nil
	})
	if _, err := c.Get(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("want one retry after re-reading the key, got %d calls", calls)
	}
}

func TestDoesNotLoopOnPersistent401(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, func() (string, error) { return "same", nil })
	if _, err := c.Get(context.Background(), "/x"); !IsStatus(err, 401) {
		t.Fatalf("want 401, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("unchanged key must not be retried, got %d calls", calls)
	}
}

func TestRetriesTransientStatuses(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, nil)
	if _, err := c.Post(context.Background(), "/x", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("want 3 calls, got %d", calls)
	}
}

func TestWritesAreNotRetriedAfterAGatewayError(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusServiceUnavailable} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(status)
		}))
		c := newTestClient(t, srv, nil)
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			atomic.StoreInt32(&calls, 0)
			if _, err := c.Do(context.Background(), method, "/x", json.RawMessage(`{}`)); !IsStatus(err, status) {
				t.Fatalf("%s %d: want the status as an error, got %v", method, status, err)
			}
			if got := atomic.LoadInt32(&calls); got != 1 {
				t.Fatalf("%s must not be retried after %d, got %d calls", method, status, got)
			}
		}
		srv.Close()
	}
}

func TestReadsAreRetriedAfterAGatewayError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, nil)
	if _, err := c.Get(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("want a retry, got %d calls", calls)
	}
}

func TestRedirectsAreErrorsAndNeverFollowed(t *testing.T) {
	var leaked int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" {
			atomic.AddInt32(&leaked, 1)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/landed", http.StatusFound)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, func() (string, error) { return "secret-api-key", nil })
	if _, err := c.Post(context.Background(), "/sources", json.RawMessage(`{}`)); !IsStatus(err, http.StatusFound) {
		t.Fatalf("a redirect on a write must be an error, got %v", err)
	}
	if _, err := c.Get(context.Background(), "/sources"); !IsStatus(err, http.StatusFound) {
		t.Fatalf("a redirect on a read must be an error, got %v", err)
	}
	if atomic.LoadInt32(&leaked) != 0 {
		t.Fatal("the API key was sent to another host")
	}
}

func TestLongErrorMessagesAreCapped(t *testing.T) {
	long := make([]byte, 5000)
	for i := range long {
		long[i] = 'x'
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"` + string(long) + `"}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, nil)
	_, err := c.Get(context.Background(), "/x")
	if err == nil || len(err.Error()) > 400 {
		t.Fatalf("the error text must be capped, got %d bytes", len(err.Error()))
	}
}

func TestWaitReadyWaitsForHealthzAndAbout(t *testing.T) {
	var health int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			if atomic.AddInt32(&health, 1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("ok"))
		case "/api/v1/app/about":
			_, _ = w.Write([]byte(`{"version":"1.3.28"}`))
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv, func() (string, error) { return "k", nil })
	about, err := c.WaitReady(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if about.Version != "1.3.28" {
		t.Fatalf("got %q", about.Version)
	}
}

func TestWaitReadyTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, nil)
	if _, err := c.WaitReady(context.Background(), 0); err == nil {
		t.Fatal("want a timeout error")
	}
}
