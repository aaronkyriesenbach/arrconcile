package secrets

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

func testResolver(env map[string]string, files map[string]string) *Resolver {
	r := NewResolver()
	r.LookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	r.ReadFile = func(p string) ([]byte, error) {
		v, ok := files[p]
		if !ok {
			return nil, errors.New("no such file")
		}
		return []byte(v), nil
	}
	return r
}

func TestResolveString(t *testing.T) {
	r := testResolver(
		map[string]string{"KEY": "abc123", "PORT": "8080", "ON": "true", "EMPTY": ""},
		map[string]string{"/run/s/key": "filekey\n", "/run/s/crlf": "v\r\n"},
	)
	cases := []struct {
		name   string
		in     string
		want   string
		secret bool
		fail   string
	}{
		{"plain", `"hello"`, `"hello"`, false, ""},
		{"env", `"${env:KEY}"`, `"abc123"`, true, ""},
		{"file trims newline", `"${file:/run/s/key}"`, `"filekey"`, true, ""},
		{"file trims crlf", `"${file:/run/s/crlf}"`, `"v"`, true, ""},
		{"embedded", `"https://h/api?k=${env:KEY}&x=1"`, `"https://h/api?k=abc123&x=1"`, true, ""},
		{"int filter", `"${env:PORT|int}"`, `8080`, true, ""},
		{"bool filter", `"${env:ON|bool}"`, `true`, true, ""},
		{"default used", `"${env:MISSING:-fallback}"`, `"fallback"`, true, ""},
		{"empty env uses default", `"${env:EMPTY:-d}"`, `"d"`, true, ""},
		{"escape", `"$${env:KEY}"`, `"${env:KEY}"`, false, ""},
		{"ref untouched", `"${ref:pickRules/Standard}"`, `"${ref:pickRules/Standard}"`, false, ""},
		{"missing env", `"${env:MISSING}"`, ``, false, "MISSING is not set"},
		{"missing file", `"${file:/nope}"`, ``, false, "cannot read secret file /nope"},
		{"unknown source", `"${vault:x}"`, ``, false, "unknown interpolation source"},
		{"bad int", `"${env:KEY|int}"`, ``, false, "not an integer"},
		{"filter in embedded", `"a${env:PORT|int}"`, ``, false, "whole value"},
		{"unterminated", `"${env:KEY"`, ``, false, "unterminated"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, secret, err := r.Resolve(json.RawMessage(c.in))
			if c.fail != "" {
				if err == nil || !strings.Contains(err.Error(), c.fail) {
					t.Fatalf("want error containing %q, got %v", c.fail, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(got) != c.want {
				t.Fatalf("got %s want %s", got, c.want)
			}
			if secret != c.secret {
				t.Fatalf("secret flag got %v want %v", secret, c.secret)
			}
		})
	}
}

func TestResolveObjectMarksWriteOnlyFields(t *testing.T) {
	r := testResolver(map[string]string{"K": "supersecret"}, nil)
	in := jsonx.Object{
		"name":    json.RawMessage(`"usenet"`),
		"api_key": json.RawMessage(`"${env:K}"`),
		"nested":  json.RawMessage(`{"a":["x","${env:K}"]}`),
	}
	got, err := r.ResolveObject(in)
	if err != nil {
		t.Fatal(err)
	}
	if got.WriteOnly["name"] || !got.WriteOnly["api_key"] || !got.WriteOnly["nested"] {
		t.Fatalf("unexpected write-only set: %v", got.WriteOnly)
	}
	if string(got.Values["api_key"]) != `"supersecret"` {
		t.Fatalf("got %s", got.Values["api_key"])
	}
}

func TestRedact(t *testing.T) {
	r := testResolver(map[string]string{"K": "supersecret"}, nil)
	if _, _, err := r.Resolve(json.RawMessage(`"${env:K}"`)); err != nil {
		t.Fatal(err)
	}
	got := r.Redact("request failed for key supersecret at host")
	if strings.Contains(got, "supersecret") || !strings.Contains(got, "[hidden]") {
		t.Fatalf("not redacted: %s", got)
	}
}

func TestSources(t *testing.T) {
	raw := json.RawMessage(`{"a":"${env:A}","b":["${file:/x}","$${env:no}"],"c":"${ref:r/x}"}`)
	got := Sources(raw)
	if len(got) != 2 || got[0] != "env:A" || got[1] != "file:/x" {
		t.Fatalf("got %v", got)
	}
}

func TestFingerprintDiffers(t *testing.T) {
	if Fingerprint(json.RawMessage(`"a"`)) == Fingerprint(json.RawMessage(`"b"`)) {
		t.Fatal("fingerprints should differ")
	}
}
