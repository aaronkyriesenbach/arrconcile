package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Object map[string]json.RawMessage

func ParseObject(raw json.RawMessage) (Object, error) {
	var o Object
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	if o == nil {
		return nil, fmt.Errorf("expected an object")
	}
	return o, nil
}

func ParseArray(raw json.RawMessage) ([]json.RawMessage, error) {
	var a []json.RawMessage
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	return a, nil
}

func encode(fn func(*json.Encoder) error) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := fn(enc); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func Array(a []json.RawMessage) (json.RawMessage, error) {
	return encode(func(e *json.Encoder) error { return e.Encode(a) })
}

func (o Object) Raw() json.RawMessage {
	b, err := encode(func(e *json.Encoder) error { return e.Encode(map[string]json.RawMessage(o)) })
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

func (o Object) Clone() Object {
	return maps.Clone(o)
}

func (o Object) SortedKeys() []string {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func Kind(raw json.RawMessage) byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	return raw[0]
}

func IsNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func IsObject(raw json.RawMessage) bool {
	return Kind(raw) == '{'
}

func String(raw json.RawMessage) (string, bool) {
	if Kind(raw) != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func Number(raw json.RawMessage) (float64, bool) {
	k := Kind(raw)
	if k != '-' && (k < '0' || k > '9') {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(raw)), 64)
	return f, err == nil
}

func Scalar(raw json.RawMessage) string {
	if s, ok := String(raw); ok {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func Quote(s string) json.RawMessage {
	b, err := encode(func(e *json.Encoder) error { return e.Encode(s) })
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

func Subset(want, have json.RawMessage, havePresent bool) bool {
	want = bytes.TrimSpace(want)
	if IsNull(want) {
		return !havePresent || IsNull(have)
	}
	if !havePresent {
		return false
	}
	have = bytes.TrimSpace(have)
	switch Kind(want) {
	case '{':
		w, err := ParseObject(want)
		if err != nil {
			return false
		}
		h, err := ParseObject(have)
		if err != nil {
			return false
		}
		for k, wv := range w {
			hv, ok := h[k]
			if !Subset(wv, hv, ok) {
				return false
			}
		}
		return true
	case '[':
		w, err := ParseArray(want)
		if err != nil {
			return false
		}
		h, err := ParseArray(have)
		if err != nil || len(w) != len(h) {
			return false
		}
		for i := range w {
			if !Subset(w[i], h[i], true) {
				return false
			}
		}
		return true
	}
	if wf, ok := Number(want); ok {
		hf, ok2 := Number(have)
		return ok2 && wf == hf
	}
	if ws, ok := String(want); ok {
		hs, ok2 := String(have)
		return ok2 && ws == hs
	}
	return bytes.Equal(want, have)
}

func Get(o Object, path string) (json.RawMessage, bool) {
	cur := o
	parts := strings.Split(path, ".")
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return v, true
		}
		next, err := ParseObject(v)
		if err != nil {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

func Walk(raw json.RawMessage, fn func(path string, leaf json.RawMessage)) {
	walk("", raw, fn)
}

func walk(prefix string, raw json.RawMessage, fn func(string, json.RawMessage)) {
	switch Kind(raw) {
	case '{':
		o, err := ParseObject(raw)
		if err != nil {
			return
		}
		for _, k := range o.SortedKeys() {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			walk(p, o[k], fn)
		}
	case '[':
		a, err := ParseArray(raw)
		if err != nil {
			return
		}
		for i, v := range a {
			walk(prefix+"["+strconv.Itoa(i)+"]", v, fn)
		}
	default:
		fn(prefix, raw)
	}
}

func Marshal(v json.RawMessage) string {
	return string(bytes.TrimSpace(v))
}

func MergePatch(base, patch json.RawMessage) (json.RawMessage, error) {
	if !IsObject(patch) {
		return patch, nil
	}
	if !IsObject(base) {
		base = json.RawMessage("{}")
	}
	b, err := ParseObject(base)
	if err != nil {
		return nil, err
	}
	p, err := ParseObject(patch)
	if err != nil {
		return nil, err
	}
	for k, pv := range p {
		if IsNull(pv) {
			delete(b, k)
			continue
		}
		merged, err := MergePatch(b[k], pv)
		if err != nil {
			return nil, err
		}
		b[k] = merged
	}
	return b.Raw(), nil
}

func Short(raw json.RawMessage, limit int) string {
	s := Marshal(raw)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
