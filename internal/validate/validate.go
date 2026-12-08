package validate

import (
	"fmt"
	"regexp"
	"strings"

	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
	"holyarrs-declarative/internal/spec"
)

var refPattern = regexp.MustCompile(`^\$\{ref:([A-Za-z0-9_]+)/(.+)\}$`)

type Result struct {
	Errors   []string
	Warnings []string
}

func (r *Result) OK() bool {
	return len(r.Errors) == 0
}

func Check(cfg *config.Config, reg *manifest.Registry, res *secrets.Resolver, doc *spec.Doc) *Result {
	out := &Result{}
	for _, name := range config.SectionNames(cfg) {
		r, _ := reg.Get(name)
		raw := cfg.Sections[name]
		if r.Kind == manifest.Singleton {
			checkEntry(out, reg, res, doc, r, name, raw)
			continue
		}
		list, err := jsonx.ParseArray(raw)
		if err != nil {
			out.Errors = append(out.Errors, name+": expected a list of entries")
			continue
		}
		seen := map[string]bool{}
		for i, entry := range list {
			where := fmt.Sprintf("%s[%d]", name, i+1)
			obj, err := jsonx.ParseObject(entry)
			if err != nil {
				out.Errors = append(out.Errors, where+": expected a mapping")
				continue
			}
			kv, ok := obj[r.Key]
			if !ok || jsonx.IsNull(kv) {
				out.Errors = append(out.Errors, fmt.Sprintf("%s: missing %s", where, r.Key))
				continue
			}
			key := jsonx.Scalar(kv)
			if _, isStr := jsonx.String(kv); !isStr && (key == "true" || key == "false") {
				out.Errors = append(out.Errors, fmt.Sprintf("%s: %s was read as a YAML boolean (%s); put the value in quotes", where, r.Key, key))
				continue
			}
			if seen[key] {
				out.Errors = append(out.Errors, fmt.Sprintf("%s: %q is listed more than once", name, key))
			}
			seen[key] = true
			checkEntry(out, reg, res, doc, r, fmt.Sprintf("%s/%s", name, key), entry)
		}
	}
	return out
}

func checkEntry(out *Result, reg *manifest.Registry, res *secrets.Resolver, doc *spec.Doc, r *manifest.Resource, where string, raw []byte) {
	obj, err := jsonx.ParseObject(raw)
	if err != nil {
		out.Errors = append(out.Errors, where+": expected a mapping")
		return
	}
	fields, err := res.ResolveObject(obj)
	if err != nil {
		out.Errors = append(out.Errors, fmt.Sprintf("%s: %s", where, res.Redact(err.Error())))
		return
	}
	for _, f := range r.Secrets {
		if v, ok := obj[f]; ok && !fields.WriteOnly[f] {
			if s, isStr := jsonx.String(v); isStr && s != "" {
				out.Warnings = append(out.Warnings, fmt.Sprintf("%s: %s is written literally; use ${env:NAME} or ${file:PATH}", where, f))
			}
		}
	}
	for _, k := range obj.SortedKeys() {
		walkRefs(out, reg, where+"."+k, obj[k])
	}
	if r.State != nil {
		if sv, ok := obj[r.State.Field]; ok {
			if s, isStr := jsonx.String(sv); !isStr || r.State.Actions[s] == "" {
				out.Errors = append(out.Errors, fmt.Sprintf("%s: %s must be one of %s", where, r.State.Field, strings.Join(stateNames(r), ", ")))
			}
		}
	}
	if doc == nil {
		return
	}
	known := doc.KnownFields(r.Path, r.Kind == manifest.Collection, r.ListKey, r.ViewPath)
	for _, k := range r.Extra {
		known[k] = true
	}
	for _, k := range r.Secrets {
		known[k] = true
	}
	known[r.Key] = true
	if r.State != nil {
		known[r.State.Field] = true
	}
	if len(known) <= 1 {
		return
	}
	for _, k := range obj.SortedKeys() {
		if !known[k] {
			out.Warnings = append(out.Warnings, fmt.Sprintf("%s: unknown field %q (not in the HolyArrs API description); possible typo", where, k))
		}
	}
}

func stateNames(r *manifest.Resource) []string {
	var out []string
	for k := range r.State.Actions {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func walkRefs(out *Result, reg *manifest.Registry, where string, raw []byte) {
	switch jsonx.Kind(raw) {
	case '{':
		o, err := jsonx.ParseObject(raw)
		if err != nil {
			return
		}
		for _, k := range o.SortedKeys() {
			walkRefs(out, reg, where+"."+k, o[k])
		}
	case '[':
		a, err := jsonx.ParseArray(raw)
		if err != nil {
			return
		}
		for _, v := range a {
			walkRefs(out, reg, where, v)
		}
	case '"':
		s, _ := jsonx.String(raw)
		if !strings.Contains(s, "${ref:") {
			return
		}
		m := refPattern.FindStringSubmatch(s)
		if m == nil {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: a ${ref:resource/key} must be the whole value", where))
			return
		}
		t, ok := reg.Get(m[1])
		if !ok || t.Kind != manifest.Collection {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: ${ref:%s/...} names a resource that cannot be referenced", where, m[1]))
		}
	}
}
