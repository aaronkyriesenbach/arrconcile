package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"holyarrs-declarative/internal/jsonx"
)

const redacted = "[hidden]"

type Resolver struct {
	LookupEnv func(string) (string, bool)
	ReadFile  func(string) ([]byte, error)

	mu     sync.Mutex
	values map[string]struct{}
}

func NewResolver() *Resolver {
	return &Resolver{LookupEnv: os.LookupEnv, ReadFile: os.ReadFile, values: map[string]struct{}{}}
}

func (r *Resolver) Remember(v string) {
	r.remember(v)
}

func (r *Resolver) remember(v string) {
	if len(v) < 3 {
		return
	}
	r.mu.Lock()
	r.values[v] = struct{}{}
	r.mu.Unlock()
}

func (r *Resolver) Redact(s string) string {
	r.mu.Lock()
	vals := make([]string, 0, len(r.values))
	for v := range r.values {
		vals = append(vals, v)
	}
	r.mu.Unlock()
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for _, v := range vals {
		s = strings.ReplaceAll(s, v, redacted)
	}
	return s
}

type token struct {
	source string
	name   string
	def    *string
	filter string
}

func parseToken(inner string) (token, error) {
	t := token{}
	if i := strings.LastIndex(inner, "|"); i >= 0 {
		t.filter = inner[i+1:]
		inner = inner[:i]
	}
	idx := strings.Index(inner, ":")
	if idx < 0 {
		return t, fmt.Errorf("expected ${env:NAME} or ${file:PATH}, got ${%s}", inner)
	}
	t.source = inner[:idx]
	rest := inner[idx+1:]
	if j := strings.Index(rest, ":-"); j >= 0 {
		d := rest[j+2:]
		t.def = &d
		rest = rest[:j]
	}
	t.name = rest
	if t.name == "" {
		return t, fmt.Errorf("empty name in ${%s}", inner)
	}
	return t, nil
}

func (r *Resolver) fetch(t token) (string, error) {
	switch t.source {
	case "env":
		v, ok := r.LookupEnv(t.name)
		if !ok || v == "" {
			if t.def != nil {
				return *t.def, nil
			}
			return "", fmt.Errorf("environment variable %s is not set", t.name)
		}
		return v, nil
	case "file":
		b, err := r.ReadFile(t.name)
		if err != nil {
			if t.def != nil {
				return *t.def, nil
			}
			return "", fmt.Errorf("cannot read secret file %s: %w", t.name, errReason(err))
		}
		s := string(b)
		s = strings.TrimSuffix(s, "\n")
		s = strings.TrimSuffix(s, "\r")
		return s, nil
	}
	return "", fmt.Errorf("unknown interpolation source %q", t.source)
}

func errReason(err error) error {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err
	}
	return err
}

func applyFilter(filter, v string) (json.RawMessage, error) {
	switch filter {
	case "", "string":
		return jsonx.Quote(v), nil
	case "int":
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("value is not an integer")
		}
		return json.RawMessage(strconv.FormatInt(n, 10)), nil
	case "float":
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return nil, fmt.Errorf("value is not a number")
		}
		return json.RawMessage(strconv.FormatFloat(f, 'f', -1, 64)), nil
	case "bool":
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("value is not a boolean")
		}
		return json.RawMessage(strconv.FormatBool(b)), nil
	case "json":
		if !json.Valid([]byte(v)) {
			return nil, fmt.Errorf("value is not valid JSON")
		}
		return json.RawMessage(v), nil
	}
	return nil, fmt.Errorf("unknown filter %q (use int, float, bool, json or string)", filter)
}

type segment struct {
	literal string
	tok     *token
}

func split(s string) ([]segment, error) {
	var segs []segment
	var lit strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "$${") {
			lit.WriteString("${")
			i += 3
			continue
		}
		if strings.HasPrefix(s[i:], "${") {
			end := strings.Index(s[i:], "}")
			if end < 0 {
				return nil, fmt.Errorf("unterminated ${ in a value")
			}
			inner := s[i+2 : i+end]
			if strings.HasPrefix(inner, "ref:") {
				lit.WriteString(s[i : i+end+1])
				i += end + 1
				continue
			}
			t, err := parseToken(inner)
			if err != nil {
				return nil, err
			}
			if lit.Len() > 0 {
				segs = append(segs, segment{literal: lit.String()})
				lit.Reset()
			}
			segs = append(segs, segment{tok: &t})
			i += end + 1
			continue
		}
		lit.WriteByte(s[i])
		i++
	}
	if lit.Len() > 0 {
		segs = append(segs, segment{literal: lit.String()})
	}
	return segs, nil
}

func (r *Resolver) resolveString(s string) (json.RawMessage, bool, error) {
	segs, err := split(s)
	if err != nil {
		return nil, false, err
	}
	hasTok := false
	for _, sg := range segs {
		if sg.tok != nil {
			hasTok = true
		}
	}
	if !hasTok {
		var lit strings.Builder
		for _, sg := range segs {
			lit.WriteString(sg.literal)
		}
		return jsonx.Quote(lit.String()), false, nil
	}
	if len(segs) == 1 {
		v, err := r.fetch(*segs[0].tok)
		if err != nil {
			return nil, false, err
		}
		r.remember(v)
		out, err := applyFilter(segs[0].tok.filter, v)
		if err != nil {
			return nil, false, fmt.Errorf("${%s:%s}: %w", segs[0].tok.source, segs[0].tok.name, err)
		}
		return out, true, nil
	}
	var b strings.Builder
	for _, sg := range segs {
		if sg.tok == nil {
			b.WriteString(sg.literal)
			continue
		}
		if sg.tok.filter != "" && sg.tok.filter != "string" {
			return nil, false, fmt.Errorf("filter |%s needs the interpolation to be the whole value", sg.tok.filter)
		}
		v, err := r.fetch(*sg.tok)
		if err != nil {
			return nil, false, err
		}
		r.remember(v)
		b.WriteString(v)
	}
	return jsonx.Quote(b.String()), true, nil
}

func (r *Resolver) Resolve(raw json.RawMessage) (json.RawMessage, bool, error) {
	switch jsonx.Kind(raw) {
	case '{':
		o, err := jsonx.ParseObject(raw)
		if err != nil {
			return nil, false, err
		}
		found := false
		for k, v := range o {
			nv, s, err := r.Resolve(v)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", k, err)
			}
			o[k] = nv
			found = found || s
		}
		return o.Raw(), found, nil
	case '[':
		a, err := jsonx.ParseArray(raw)
		if err != nil {
			return nil, false, err
		}
		found := false
		for i, v := range a {
			nv, s, err := r.Resolve(v)
			if err != nil {
				return nil, false, fmt.Errorf("[%d]: %w", i, err)
			}
			a[i] = nv
			found = found || s
		}
		out, err := jsonx.Array(a)
		return out, found, err
	case '"':
		s, _ := jsonx.String(raw)
		return r.resolveString(s)
	}
	return raw, false, nil
}

type Fields struct {
	Values    jsonx.Object
	WriteOnly map[string]bool
}

func (r *Resolver) ResolveObject(o jsonx.Object) (Fields, error) {
	out := Fields{Values: make(jsonx.Object, len(o)), WriteOnly: map[string]bool{}}
	for _, k := range o.SortedKeys() {
		nv, secret, err := r.Resolve(o[k])
		if err != nil {
			return Fields{}, fmt.Errorf("%s: %w", k, err)
		}
		out.Values[k] = nv
		if secret {
			out.WriteOnly[k] = true
		}
	}
	return out, nil
}

func Fingerprint(raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func Sources(raw json.RawMessage) []string {
	var out []string
	seen := map[string]bool{}
	var visit func(json.RawMessage)
	visit = func(n json.RawMessage) {
		switch jsonx.Kind(n) {
		case '{':
			o, err := jsonx.ParseObject(n)
			if err != nil {
				return
			}
			for _, k := range o.SortedKeys() {
				visit(o[k])
			}
		case '[':
			a, err := jsonx.ParseArray(n)
			if err != nil {
				return
			}
			for _, v := range a {
				visit(v)
			}
		case '"':
			s, _ := jsonx.String(n)
			segs, err := split(s)
			if err != nil {
				return
			}
			for _, sg := range segs {
				if sg.tok == nil {
					continue
				}
				id := sg.tok.source + ":" + sg.tok.name
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	visit(raw)
	return out
}
