package engine

import (
	"context"
	"encoding/json"
	"fmt"

	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
)

func (e *Engine) listKey(r *manifest.Resource, root jsonx.Object) (string, error) {
	if r.ListKey != "" {
		return r.ListKey, nil
	}
	if e.Spec != nil {
		if k := e.Spec.ListKey(r.Path); k != "" {
			return k, nil
		}
	}
	var arrays []string
	for _, k := range root.SortedKeys() {
		if jsonx.Kind(root[k]) == '[' {
			arrays = append(arrays, k)
		}
	}
	if len(arrays) == 1 {
		return arrays[0], nil
	}
	return "", fmt.Errorf("cannot tell which key of the GET %s answer holds the list", r.Path)
}

func (e *Engine) listView(ctx context.Context, r *manifest.Resource) ([]jsonx.Object, error) {
	raw, err := e.Client.Get(ctx, r.Path)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", r.Path, err)
	}
	var arr []json.RawMessage
	if jsonx.Kind(raw) == '[' {
		arr, err = jsonx.ParseArray(raw)
		if err != nil {
			return nil, err
		}
	} else {
		root, err := jsonx.ParseObject(raw)
		if err != nil {
			return nil, fmt.Errorf("GET %s: %w", r.Path, err)
		}
		key, err := e.listKey(r, root)
		if err != nil {
			return nil, err
		}
		arr, err = jsonx.ParseArray(root[key])
		if err != nil {
			return nil, fmt.Errorf("GET %s: key %q is not a list", r.Path, key)
		}
	}
	out := make([]jsonx.Object, 0, len(arr))
	for _, a := range arr {
		o, err := jsonx.ParseObject(a)
		if err != nil {
			return nil, fmt.Errorf("GET %s: list entry is not an object", r.Path)
		}
		out = append(out, o)
	}
	return out, nil
}

func (e *Engine) collection(ctx context.Context, r *manifest.Resource, raw json.RawMessage) error {
	list, err := jsonx.ParseArray(raw)
	if err != nil {
		return fmt.Errorf("expected a list of entries")
	}
	view, err := e.listView(ctx, r)
	if err != nil {
		return err
	}
	byKey := map[string]jsonx.Object{}
	ids := map[string]json.RawMessage{}
	for _, o := range view {
		k, ok := viewKey(r, o)
		if !ok {
			continue
		}
		if prev, dup := byKey[k]; dup {
			return fmt.Errorf("HolyArrs holds two entries whose %s differ only by case or spaces (%q and %q); resolve that in HolyArrs first, nothing was changed for %s", r.Key, viewName(r, prev, k), viewName(r, o, k), r.Name)
		}
		byKey[k] = o
		if id, has := o[r.ID()]; has {
			ids[k] = id
		}
	}
	e.views[r.Name] = ids
	known := e.knownFields(r, view, nil)
	wanted := map[string]bool{}
	for i, entry := range list {
		it, err := e.buildItem(ctx, r, entry)
		if err != nil {
			e.fail(r.Name, fmt.Sprintf("#%d", i+1), err)
			continue
		}
		if wanted[it.key] {
			e.fail(r.Name, it.key, fmt.Errorf("listed more than once"))
			continue
		}
		wanted[it.key] = true
		if err := e.unknownFields(it.label, it.desired, known); err != nil {
			e.fail(r.Name, it.key, err)
			continue
		}
		if err := e.syncItem(ctx, r, it, byKey[it.key]); err != nil {
			e.fail(r.Name, it.key, err)
		}
	}
	if e.cfg.PruneEnabled(r.Name) && !r.NoDelete {
		e.prunes = append(e.prunes, pruneJob{res: r, byKey: byKey, wanted: wanted})
	}
	return nil
}

func (e *Engine) syncItem(ctx context.Context, r *manifest.Resource, it *item, cur jsonx.Object) error {
	if cur == nil {
		return e.createItem(ctx, r, it)
	}
	if r.Detail {
		id := jsonx.Scalar(cur[r.ID()])
		if id == "" {
			return fmt.Errorf("HolyArrs did not return an %s for this entry", r.ID())
		}
		full, err := e.fetchDetail(ctx, r, id, it.key)
		if err != nil {
			return err
		}
		cur = full
	}
	return e.updateItem(ctx, r, it, cur)
}

func (e *Engine) stateDetail(r *manifest.Resource, it *item, cur jsonx.Object) (string, bool) {
	if !it.hasState || r.State == nil {
		return "", false
	}
	have := ""
	if cur != nil {
		if v, ok := cur[r.State.Field]; ok {
			have = jsonx.Scalar(v)
		}
	}
	if have == it.state {
		return "", false
	}
	if have == "" {
		return fmt.Sprintf("%s: → %s", r.State.Field, it.state), true
	}
	return fmt.Sprintf("%s: %s → %s", r.State.Field, have, it.state), true
}

func (e *Engine) applyState(ctx context.Context, r *manifest.Resource, it *item, cur jsonx.Object) error {
	action := r.State.Actions[it.state]
	if action == "" {
		return nil
	}
	id := jsonx.Scalar(cur[r.ID()])
	if id == "" {
		return fmt.Errorf("HolyArrs did not return an %s for this entry", r.ID())
	}
	if _, err := e.Client.Post(ctx, itemPath(r, id, it.key)+"/"+action, nil); err != nil {
		return fmt.Errorf("set %s to %s: %w", r.State.Field, it.state, err)
	}
	return nil
}

func (e *Engine) createItem(ctx context.Context, r *manifest.Resource, it *item) error {
	if r.NoCreate || r.UpdateOnly {
		return fmt.Errorf("does not exist, and HolyArrs does not allow creating it; check the %s", r.Key)
	}
	change := Change{Resource: r.Name, Key: it.key, Op: "create", Drift: true}
	if detail, ok := e.stateDetail(r, it, nil); ok {
		change.Details = append(change.Details, detail)
	}
	if !e.Apply {
		e.markPlanned(r, it.key)
		e.addChange(change)
		return nil
	}
	resp, err := e.Client.Post(ctx, r.Path, sendBody(r, it.desired))
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	e.addChange(change)
	e.markSent(r.Name+"/"+it.key, it)
	if err := e.verify(r, it, resp); err != nil {
		return err
	}
	cur, perr := jsonx.ParseObject(resp)
	if perr != nil {
		return nil
	}
	e.rememberID(r, it.key, cur)
	if _, need := e.stateDetail(r, it, cur); need {
		return e.applyState(ctx, r, it, cur)
	}
	return nil
}

func (e *Engine) updateItem(ctx context.Context, r *manifest.Resource, it *item, cur jsonx.Object) error {
	for _, f := range r.Immutable {
		want, ok := it.desired[f]
		if !ok || it.pending[f] {
			continue
		}
		have, present := cur[f]
		if !jsonx.Subset(want, have, present) {
			return fmt.Errorf("%s cannot be changed on an existing entry (is %s, config says %s); remove the entry and let prune delete it, or delete it in HolyArrs first", f, jsonx.Short(have, 60), jsonx.Short(want, 60))
		}
	}
	e.nestedWarnings(it, cur)
	var diffs []string
	var st secretState
	if !r.CreateOnly {
		diffs = e.diff(r, it, cur)
		st = e.secretCheck(r.Name+"/"+it.key, it, cur)
	}
	stateText, stateChanged := e.stateDetail(r, it, cur)
	if len(diffs) == 0 && !st.stale && !stateChanged {
		return nil
	}
	change := Change{Resource: r.Name, Key: it.key, Op: "update"}
	change.Details = append(change.Details, diffs...)
	change.Details = append(change.Details, st.details...)
	if stateChanged {
		change.Details = append(change.Details, stateText)
	}
	change.Drift = len(diffs) > 0 || st.drift || stateChanged
	if !change.Drift {
		change.Op = "resend"
		if !e.Apply {
			return nil
		}
	}
	if !e.Apply {
		e.addChange(change)
		return nil
	}
	if len(diffs) > 0 || st.stale {
		id := jsonx.Scalar(cur[r.ID()])
		if id == "" {
			return fmt.Errorf("HolyArrs did not return an %s for this entry", r.ID())
		}
		resp, err := e.Client.Put(ctx, itemPath(r, id, it.key), sendBody(r, it.desired))
		if err != nil {
			return fmt.Errorf("update: %w", err)
		}
		e.markSent(r.Name+"/"+it.key, it)
		if err := e.verify(r, it, resp); err != nil {
			e.addChange(change)
			return err
		}
	}
	e.addChange(change)
	if stateChanged {
		return e.applyState(ctx, r, it, cur)
	}
	return nil
}

func viewName(r *manifest.Resource, cur jsonx.Object, fallback string) string {
	if v, ok := jsonx.Get(cur, r.KeyViewPath()); ok {
		return jsonx.Scalar(v)
	}
	return fallback
}

func (e *Engine) prune(ctx context.Context, r *manifest.Resource, byKey map[string]jsonx.Object, wanted map[string]bool) {
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	for _, k := range keys {
		if wanted[k] {
			continue
		}
		cur := byKey[k]
		if r.Preset != "" {
			if v, ok := cur[r.Preset]; ok && string(v) == "true" {
				continue
			}
		}
		change := Change{Resource: r.Name, Key: viewName(r, cur, k), Op: "delete", Drift: true}
		if !e.Apply {
			e.addChange(change)
			continue
		}
		id := jsonx.Scalar(cur[r.ID()])
		if id == "" {
			e.fail(r.Name, viewName(r, cur, k), fmt.Errorf("delete: HolyArrs did not return an %s for this entry", r.ID()))
			continue
		}
		if err := e.Client.Delete(ctx, itemPath(r, id, viewName(r, cur, k))); err != nil {
			e.fail(r.Name, viewName(r, cur, k), fmt.Errorf("delete: %w", err))
			continue
		}
		e.addChange(change)
	}
}

func (e *Engine) singleton(ctx context.Context, r *manifest.Resource, raw json.RawMessage) error {
	it, err := e.buildItem(ctx, r, raw)
	if err != nil {
		return err
	}
	rawView, err := e.Client.Get(ctx, r.Path)
	if err != nil {
		return fmt.Errorf("read %s: %w", r.Path, err)
	}
	view, err := jsonx.ParseObject(rawView)
	if err != nil {
		return fmt.Errorf("read %s: %w", r.Path, err)
	}
	if r.ViewPath != "" {
		inner, ok := view[r.ViewPath]
		if !ok {
			return fmt.Errorf("GET %s answer has no %q object", r.Path, r.ViewPath)
		}
		if view, err = jsonx.ParseObject(inner); err != nil {
			return fmt.Errorf("GET %s: %q is not an object", r.Path, r.ViewPath)
		}
	}
	if err := e.unknownFields(it.label, it.desired, e.knownFields(r, nil, view)); err != nil {
		return err
	}
	e.nestedWarnings(it, view)
	diffs := e.diff(r, it, view)
	st := e.secretCheck(r.Name+"/-", it, view)
	if len(diffs) == 0 && !st.stale {
		return nil
	}
	change := Change{Resource: r.Name, Op: "update", Details: append(diffs, st.details...), Drift: len(diffs) > 0 || st.drift}
	if !change.Drift {
		change.Op = "resend"
		if !e.Apply {
			return nil
		}
	}
	if !e.Apply {
		e.addChange(change)
		return nil
	}
	body := mergeTop(view, it.desired)
	for _, f := range r.ReadOnly {
		if _, wanted := it.desired[f]; !wanted {
			delete(body, f)
		}
	}
	if r.PartialPut {
		body = it.desired
	}
	resp, err := e.Client.Put(ctx, r.Path, sendBody(r, body))
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	e.addChange(change)
	e.markSent(r.Name+"/-", it)
	return e.verify(r, it, resp)
}

func sendBody(r *manifest.Resource, o jsonx.Object) json.RawMessage {
	if len(r.NullAsZero) == 0 {
		return o.Raw()
	}
	out := o.Clone()
	for _, f := range r.NullAsZero {
		if v, ok := out[f]; ok && jsonx.IsNull(v) {
			out[f] = json.RawMessage("0")
		}
	}
	return out.Raw()
}

func mergeTop(base, over jsonx.Object) jsonx.Object {
	out := base.Clone()
	for k, v := range over {
		out[k] = v
	}
	return out
}
