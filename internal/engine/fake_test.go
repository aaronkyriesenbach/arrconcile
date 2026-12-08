package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"holyarrs-declarative/internal/api"
	"holyarrs-declarative/internal/jsonx"
)

type fakeCollection struct {
	listKey  string
	nextID   int
	items    []jsonx.Object
	defaults jsonx.Object
	secrets  []string
	ignore   map[string]bool
}

type fakeServer struct {
	mu          sync.Mutex
	collections map[string]*fakeCollection
	singletons  map[string]jsonx.Object
	wraps       map[string]string
	requests    []string
	srv         *httptest.Server
}

func newFake(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{
		collections: map[string]*fakeCollection{},
		singletons:  map[string]jsonx.Object{},
		wraps:       map[string]string{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func (f *fakeServer) addCollection(path, listKey string, defaults jsonx.Object, secrets ...string) *fakeCollection {
	c := &fakeCollection{listKey: listKey, nextID: 1, defaults: defaults, secrets: secrets, ignore: map[string]bool{}}
	f.collections[path] = c
	return c
}

func (f *fakeServer) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeServer) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			n++
		}
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, body json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, jsonx.Object{"error": jsonx.Quote(msg)}.Raw())
}

func (c *fakeCollection) view(o jsonx.Object) jsonx.Object {
	out := o.Clone()
	for _, s := range c.secrets {
		if v, ok := out[s]; ok {
			if str, _ := jsonx.String(v); str != "" {
				out[s] = raw(`"` + maskValue + `"`)
			}
		}
	}
	return out
}

func (c *fakeCollection) merge(dst, in jsonx.Object) {
	for k, v := range in {
		if c.ignore[k] {
			continue
		}
		if s, _ := jsonx.String(v); s == maskValue {
			continue
		}
		dst[k] = v
	}
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	f.requests = append(f.requests, r.Method+" "+path)
	if r.Header.Get("X-Api-Key") != "test-key" {
		writeErr(w, 401, "bad key")
		return
	}
	var body jsonx.Object
	if r.Body != nil && r.Method != http.MethodGet {
		var buf strings.Builder
		b := make([]byte, 4096)
		for {
			n, err := r.Body.Read(b)
			buf.Write(b[:n])
			if err != nil {
				break
			}
		}
		if buf.Len() > 0 {
			body, _ = jsonx.ParseObject(raw(buf.String()))
		}
	}
	if s, ok := f.singletons[path]; ok {
		f.singleton(w, r, path, s, body)
		return
	}
	for base, c := range f.collections {
		if path == base {
			f.collectionRoot(w, r, c, body)
			return
		}
		if strings.HasPrefix(path, base+"/") {
			f.collectionItem(w, r, c, strings.TrimPrefix(path, base+"/"), body)
			return
		}
	}
	writeErr(w, 404, "no such route "+path)
}

func (f *fakeServer) singleton(w http.ResponseWriter, r *http.Request, path string, s, body jsonx.Object) {
	if r.Method == http.MethodPut {
		for k, v := range body {
			if k == "ignored" {
				continue
			}
			s[k] = v
		}
	}
	out := s.Raw()
	if wrap := f.wraps[path]; wrap != "" {
		wrapped := jsonx.Object{wrap: s.Raw(), "example": raw(`"x"`)}
		out = wrapped.Raw()
	}
	writeJSON(w, 200, out)
}

func (f *fakeServer) collectionRoot(w http.ResponseWriter, r *http.Request, c *fakeCollection, body jsonx.Object) {
	switch r.Method {
	case http.MethodGet:
		list := make([]json.RawMessage, 0, len(c.items))
		for _, it := range c.items {
			list = append(list, c.view(it).Raw())
		}
		arr, _ := jsonx.Array(list)
		writeJSON(w, 200, jsonx.Object{c.listKey: arr}.Raw())
	case http.MethodPost:
		name := jsonx.Scalar(body["name"])
		for _, it := range c.items {
			if jsonx.Scalar(it["name"]) == name {
				writeErr(w, 409, "another one has that name")
				return
			}
		}
		it := c.defaults.Clone()
		it["id"] = raw(strconv.Itoa(c.nextID))
		c.nextID++
		c.merge(it, body)
		c.items = append(c.items, it)
		writeJSON(w, 201, c.view(it).Raw())
	default:
		writeErr(w, 405, "method")
	}
}

func (f *fakeServer) collectionItem(w http.ResponseWriter, r *http.Request, c *fakeCollection, rest string, body jsonx.Object) {
	parts := strings.SplitN(rest, "/", 2)
	idx := -1
	for i, it := range c.items {
		if jsonx.Scalar(it["id"]) == parts[0] {
			idx = i
		}
	}
	if idx < 0 {
		writeErr(w, 404, "not found")
		return
	}
	it := c.items[idx]
	if len(parts) == 2 {
		switch parts[1] {
		case "pause":
			it["state"] = raw(`"disabled"`)
		case "resume":
			it["state"] = raw(`"enabled"`)
		}
		writeJSON(w, 200, c.view(it).Raw())
		return
	}
	switch r.Method {
	case http.MethodPut:
		c.merge(it, body)
		writeJSON(w, 200, c.view(it).Raw())
	case http.MethodDelete:
		c.items = append(c.items[:idx], c.items[idx+1:]...)
		w.WriteHeader(204)
	default:
		writeErr(w, 405, "method")
	}
}

func (f *fakeServer) client(t *testing.T) *api.Client {
	t.Helper()
	c, err := api.New(api.Options{BaseURL: f.srv.URL, Key: func() (string, error) { return "test-key", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
