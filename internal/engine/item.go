package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
)

var refPattern = regexp.MustCompile(`^\$\{ref:([A-Za-z0-9_]+)/(.+)\}$`)

type item struct {
	key       string
	label     string
	desired   jsonx.Object
	writeOnly map[string]bool
	pending   map[string]bool
	state     string
	hasState  bool
}

func (e *Engine) buildItem(ctx context.Context, r *manifest.Resource, raw json.RawMessage) (*item, error) {
	obj, err := jsonx.ParseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("expected a mapping")
	}
	pending := map[string]bool{}
	for _, k := range obj.SortedKeys() {
		nv, p, rerr := e.resolveRefs(ctx, obj[k])
		if rerr != nil {
			return nil, fmt.Errorf("%s: %w", k, rerr)
		}
		obj[k] = nv
		if p {
			pending[k] = true
		}
	}
	fields, err := e.Resolver.ResolveObject(obj)
	if err != nil {
		return nil, err
	}
	key, shown := "", ""
	if r.Kind == manifest.Collection {
		shown, err = itemKey(r, fields.Values)
		if err != nil {
			return nil, err
		}
		key = r.NormKey(shown)
	}
	it := &item{
		key:       key,
		label:     label(r.Name, shown),
		desired:   fields.Values,
		writeOnly: fields.WriteOnly,
		pending:   pending,
	}
	e.flagLiteralSecrets(r, it)
	if err := extractState(r, it); err != nil {
		return nil, err
	}
	if err := e.applyExtend(ctx, r, it); err != nil {
		return nil, err
	}
	return it, nil
}

func itemKey(r *manifest.Resource, values jsonx.Object) (string, error) {
	kv, ok := values[r.Key]
	if !ok || jsonx.IsNull(kv) || jsonx.Scalar(kv) == "" {
		return "", fmt.Errorf("every %s entry needs a %s", r.Name, r.Key)
	}
	if s := jsonx.Scalar(kv); s == "true" || s == "false" {
		if _, isStr := jsonx.String(kv); !isStr {
			return "", fmt.Errorf("%s was read as a YAML boolean (%s); put the value in quotes", r.Key, s)
		}
	}
	return jsonx.Scalar(kv), nil
}

func (e *Engine) flagLiteralSecrets(r *manifest.Resource, it *item) {
	for _, f := range r.Secrets {
		v, ok := it.desired[f]
		if !ok || it.writeOnly[f] {
			continue
		}
		it.writeOnly[f] = true
		if s, isStr := jsonx.String(v); isStr && s != "" && s != maskValue {
			e.Resolver.Remember(s)
			e.warnOnce("literal/"+it.label+"/"+f, fmt.Sprintf("%s: %s is written literally in the config file; use ${env:NAME} or ${file:PATH} so the secret stays out of the file", it.label, f))
		}
	}
}

func extractState(r *manifest.Resource, it *item) error {
	if r.State == nil {
		return nil
	}
	sv, ok := it.desired[r.State.Field]
	if !ok {
		return nil
	}
	s, isStr := jsonx.String(sv)
	if !isStr {
		return fmt.Errorf("%s must be a string", r.State.Field)
	}
	if _, valid := r.State.Actions[s]; !valid {
		return fmt.Errorf("%s must be one of %s", r.State.Field, strings.Join(stateValues(r), ", "))
	}
	it.state = s
	it.hasState = true
	delete(it.desired, r.State.Field)
	return nil
}

func (e *Engine) fetchDetail(ctx context.Context, r *manifest.Resource, id, key string) (jsonx.Object, error) {
	raw, err := e.Client.Get(ctx, itemPath(r, id, key))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", itemPath(r, id, key), err)
	}
	return jsonx.ParseObject(raw)
}

func (e *Engine) applyExtend(ctx context.Context, r *manifest.Resource, it *item) error {
	if r.Extend == nil {
		return nil
	}
	baseRaw, ok := it.desired[r.Extend.Field]
	if !ok {
		return nil
	}
	delete(it.desired, r.Extend.Field)
	baseName := jsonx.Scalar(baseRaw)
	ids, err := e.idsOf(ctx, r)
	if err != nil {
		return err
	}
	id, found := ids[r.NormKey(baseName)]
	if !found {
		return fmt.Errorf("%s: no %s named %q to extend", r.Extend.Field, r.Name, baseName)
	}
	base, err := e.fetchDetail(ctx, r, jsonx.Scalar(id), baseName)
	if err != nil {
		return err
	}
	for _, f := range r.Extend.Inherit {
		if _, has := it.desired[f]; has {
			continue
		}
		if v, ok := base[f]; ok {
			it.desired[f] = v
		}
	}
	patch, hasPatch := it.desired[r.Extend.Patch]
	baseBody, hasBase := base[r.Extend.Patch]
	switch {
	case hasPatch && hasBase:
		merged, err := jsonx.MergePatch(baseBody, patch)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Extend.Patch, err)
		}
		it.desired[r.Extend.Patch] = merged
	case hasBase:
		it.desired[r.Extend.Patch] = baseBody
	}
	return nil
}

func stateValues(r *manifest.Resource) []string {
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

func (e *Engine) resolveRefs(ctx context.Context, raw json.RawMessage) (json.RawMessage, bool, error) {
	switch jsonx.Kind(raw) {
	case '{':
		o, err := jsonx.ParseObject(raw)
		if err != nil {
			return nil, false, err
		}
		pending := false
		for k, v := range o {
			nv, p, err := e.resolveRefs(ctx, v)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", k, err)
			}
			o[k] = nv
			pending = pending || p
		}
		return o.Raw(), pending, nil
	case '[':
		a, err := jsonx.ParseArray(raw)
		if err != nil {
			return nil, false, err
		}
		pending := false
		for i, v := range a {
			nv, p, err := e.resolveRefs(ctx, v)
			if err != nil {
				return nil, false, err
			}
			a[i] = nv
			pending = pending || p
		}
		out, err := jsonx.Array(a)
		return out, pending, err
	case '"':
		s, _ := jsonx.String(raw)
		m := refPattern.FindStringSubmatch(s)
		if m == nil {
			return raw, false, nil
		}
		return e.lookupRef(ctx, m[1], m[2])
	}
	return raw, false, nil
}

func (e *Engine) lookupRef(ctx context.Context, target, key string) (json.RawMessage, bool, error) {
	tr, ok := e.Registry.Get(target)
	if !ok || tr.Kind != manifest.Collection {
		return nil, false, fmt.Errorf("${ref:%s/%s}: %q is not a resource that can be referenced", target, key, target)
	}
	ids, err := e.idsOf(ctx, tr)
	if err != nil {
		return nil, false, fmt.Errorf("${ref:%s/%s}: %w", target, key, err)
	}
	if id, found := ids[tr.NormKey(key)]; found {
		return id, false, nil
	}
	if !e.Apply && e.planned[target][tr.NormKey(key)] {
		return json.RawMessage("0"), true, nil
	}
	return nil, false, fmt.Errorf("${ref:%s/%s}: no %s with %s %q exists", target, key, target, tr.Key, key)
}

func (e *Engine) idsOf(ctx context.Context, r *manifest.Resource) (map[string]json.RawMessage, error) {
	if ids, ok := e.views[r.Name]; ok {
		return ids, nil
	}
	view, err := e.listView(ctx, r)
	if err != nil {
		return nil, err
	}
	ids := map[string]json.RawMessage{}
	for _, o := range view {
		if k, ok := viewKey(r, o); ok {
			if id, ok := o[r.ID()]; ok {
				ids[k] = id
			}
		}
	}
	e.views[r.Name] = ids
	return ids, nil
}

func (e *Engine) markPlanned(r *manifest.Resource, key string) {
	if e.planned[r.Name] == nil {
		e.planned[r.Name] = map[string]bool{}
	}
	e.planned[r.Name][key] = true
}

func (e *Engine) rememberID(r *manifest.Resource, key string, view jsonx.Object) {
	ids, ok := e.views[r.Name]
	if !ok {
		return
	}
	if id, has := view[r.ID()]; has {
		ids[key] = id
	}
}

func viewKey(r *manifest.Resource, o jsonx.Object) (string, bool) {
	v, ok := jsonx.Get(o, r.KeyViewPath())
	if !ok || jsonx.IsNull(v) {
		return "", false
	}
	return r.NormKey(jsonx.Scalar(v)), true
}

func display(r *manifest.Resource, it *item, field string, raw json.RawMessage) string {
	if it.writeOnly[field] || r.IsSecret(field) {
		return "[hidden]"
	}
	if s, ok := jsonx.String(raw); ok {
		if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			if _, hasPass := u.User.Password(); hasPass || u.RawQuery != "" {
				u.User = nil
				if u.RawQuery != "" {
					u.RawQuery = "[hidden]"
				}
				return jsonx.Short(jsonx.Quote(u.String()), 80)
			}
		}
	}
	return jsonx.Short(raw, 80)
}

func comparable(r *manifest.Resource, desired jsonx.Object, cur jsonx.Object, k string) (json.RawMessage, json.RawMessage, bool) {
	if a, ok := r.Aliases[k]; ok {
		if a.Values == nil {
			have, present := jsonx.Get(cur, a.View)
			if !present {
				return desired[k], nil, false
			}
			return jsonx.Quote(jsonx.Scalar(desired[k])), jsonx.Quote(jsonx.Scalar(have)), true
		}
		mapped, known := a.Values[jsonx.Scalar(desired[k])]
		if !known {
			return desired[k], nil, false
		}
		have, present := jsonx.Get(cur, a.View)
		return jsonx.Quote(mapped), have, present
	}
	have, present := cur[k]
	return desired[k], have, present
}

func (e *Engine) diff(r *manifest.Resource, it *item, cur jsonx.Object) []string {
	var out []string
	for _, k := range it.desired.SortedKeys() {
		if it.writeOnly[k] || it.pending[k] {
			continue
		}
		want, have, ok := comparable(r, it.desired, cur, k)
		if isMask(have, ok) || (k == r.Key && ok && r.NormKey(jsonx.Scalar(want)) == r.NormKey(jsonx.Scalar(have))) {
			continue
		}
		if !jsonx.Subset(want, have, ok) {
			old := "(unset)"
			if ok {
				old = display(r, it, k, have)
			}
			out = append(out, fmt.Sprintf("%s: %s → %s", k, old, display(r, it, k, want)))
		}
	}
	return out
}

func (e *Engine) nestedWarnings(it *item, cur jsonx.Object) {
	for _, k := range it.desired.SortedKeys() {
		want := it.desired[k]
		have, ok := cur[k]
		if !ok || !jsonx.IsObject(want) || !jsonx.IsObject(have) || it.writeOnly[k] {
			continue
		}
		wo, err1 := jsonx.ParseObject(want)
		ho, err2 := jsonx.ParseObject(have)
		if err1 != nil || err2 != nil {
			continue
		}
		var missing []string
		for _, hk := range ho.SortedKeys() {
			if _, in := wo[hk]; !in {
				missing = append(missing, hk)
			}
		}
		if len(missing) > 0 {
			e.warnOnce("nested/"+it.label+"/"+k, fmt.Sprintf("%s: %s omits %s; HolyArrs replaces nested objects as written and may reset the omitted keys. Write the whole object to keep it exact", it.label, k, strings.Join(missing, ", ")))
		}
	}
}

type secretState struct {
	stale   bool
	drift   bool
	details []string
}

func (e *Engine) secretCheck(scope string, it *item, cur jsonx.Object) secretState {
	var st secretState
	for _, f := range sortedWriteOnly(it) {
		fp := secrets.Fingerprint(it.desired[f])
		prev, known := e.sent[scope+"/"+f]
		have, present := cur[f]
		switch {
		case !known:
			st.stale = true
		case prev != fp:
			st.stale, st.drift = true, true
			st.details = append(st.details, f+": secret changed")
		}
		if isUnset(have, present) && !jsonx.IsNull(it.desired[f]) {
			if s, _ := jsonx.String(it.desired[f]); s != "" {
				st.stale, st.drift = true, true
				st.details = append(st.details, f+": secret is not set on the server")
			}
		}
	}
	return st
}

func sortedWriteOnly(it *item) []string {
	out := make([]string, 0, len(it.writeOnly))
	for f := range it.writeOnly {
		out = append(out, f)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (e *Engine) markSent(scope string, it *item) {
	for f := range it.writeOnly {
		e.sent[scope+"/"+f] = secrets.Fingerprint(it.desired[f])
	}
}

func (e *Engine) verify(r *manifest.Resource, it *item, resp json.RawMessage) error {
	if len(resp) == 0 || !jsonx.IsObject(resp) {
		return nil
	}
	got, err := jsonx.ParseObject(resp)
	if err != nil {
		return nil
	}
	if r.Kind == manifest.Singleton && r.ViewPath != "" {
		if inner, ok := got[r.ViewPath]; ok && jsonx.IsObject(inner) {
			if got, err = jsonx.ParseObject(inner); err != nil {
				return nil
			}
		}
	}
	var bad []string
	for _, k := range it.desired.SortedKeys() {
		if it.writeOnly[k] || it.pending[k] {
			continue
		}
		want, have, ok := comparable(r, it.desired, got, k)
		if isMask(have, ok) {
			continue
		}
		if !jsonx.Subset(want, have, ok) {
			stored := "not returned"
			if ok {
				stored = display(r, it, k, have)
			}
			bad = append(bad, fmt.Sprintf("%s (HolyArrs has %s)", k, stored))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	msg := fmt.Sprintf("%s: HolyArrs did not keep %s as written; it normalises some values (names, URLs, tags, paths) or ignores unknown fields. Write the value the way HolyArrs stores it, or the next run reports it again", it.label, strings.Join(bad, ", "))
	if e.cfg.Options.Strict {
		return fmt.Errorf("%s", msg)
	}
	e.warnOnce("verify/"+it.label+"/"+strings.Join(bad, ","), msg)
	return nil
}
