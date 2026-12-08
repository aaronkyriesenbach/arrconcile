package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"holyarrs-declarative/internal/api"
	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
	"holyarrs-declarative/internal/spec"
)

const maskValue = "••••••••"

type Engine struct {
	Client   *api.Client
	Registry *manifest.Registry
	Resolver *secrets.Resolver
	Spec     *spec.Doc
	Apply    bool

	sent    map[string]string
	warned  map[string]bool
	failed  map[string]int
	views   map[string]map[string]json.RawMessage
	planned map[string]map[string]bool
	cfg     *config.Config
	report  *Report
	prunes  []pruneJob
}

type pruneJob struct {
	res    *manifest.Resource
	byKey  map[string]jsonx.Object
	wanted map[string]bool
}

func New(c *api.Client, reg *manifest.Registry, res *secrets.Resolver, doc *spec.Doc, apply bool) *Engine {
	return &Engine{
		Client:   c,
		Registry: reg,
		Resolver: res,
		Spec:     doc,
		Apply:    apply,
		sent:     map[string]string{},
		warned:   map[string]bool{},
	}
}

func (e *Engine) warnOnce(id, msg string) {
	if e.warned[id] {
		return
	}
	e.warned[id] = true
	e.report.Warnings = append(e.report.Warnings, e.Resolver.Redact(msg))
}

func (e *Engine) fail(resource, key string, err error) {
	e.failed[resource]++
	e.report.Errors = append(e.report.Errors, Problem{Resource: resource, Key: key, Message: e.Resolver.Redact(err.Error())})
}

func (e *Engine) addChange(c Change) {
	for i, d := range c.Details {
		c.Details[i] = e.Resolver.Redact(d)
	}
	e.report.add(c)
}

func (e *Engine) warn(msg string) {
	e.report.Warnings = append(e.report.Warnings, e.Resolver.Redact(msg))
}

func (e *Engine) Reconcile(ctx context.Context, cfg *config.Config) *Report {
	e.cfg = cfg
	e.report = &Report{Applied: e.Apply}
	e.prunes = nil
	e.failed = map[string]int{}
	e.views = map[string]map[string]json.RawMessage{}
	e.planned = map[string]map[string]bool{}
	for _, r := range e.Registry.Ordered() {
		raw, ok := cfg.Sections[r.Name]
		if !ok {
			continue
		}
		if ctx.Err() != nil {
			e.fail(r.Name, "", ctx.Err())
			break
		}
		if err := e.checkSupport(r); err != nil {
			e.fail(r.Name, "", err)
			continue
		}
		var err error
		if r.Kind == manifest.Singleton {
			err = e.singleton(ctx, r, raw)
		} else {
			err = e.collection(ctx, r, raw)
		}
		if err != nil {
			e.fail(r.Name, "", err)
		}
	}
	for i := len(e.prunes) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			break
		}
		j := e.prunes[i]
		if e.failed[j.res.Name] > 0 {
			e.warn(fmt.Sprintf("%s: not pruning, because %d entr(ies) of it failed in this run and a failed entry must never cause a delete", j.res.Name, e.failed[j.res.Name]))
			continue
		}
		e.prune(ctx, j.res, j.byKey, j.wanted)
	}
	return e.report
}

func (e *Engine) checkSupport(r *manifest.Resource) error {
	if e.Spec == nil {
		return nil
	}
	if !e.Spec.HasOperation(r.Path, "GET") {
		return fmt.Errorf("this HolyArrs version has no GET %s; the resource is not supported here", r.Path)
	}
	if r.Kind == manifest.Singleton {
		if !e.Spec.HasOperation(r.Path, "PUT") {
			return fmt.Errorf("this HolyArrs version has no PUT %s", r.Path)
		}
		return nil
	}
	if !r.NoCreate && !r.UpdateOnly && !e.Spec.HasOperation(r.Path, "POST") {
		return fmt.Errorf("this HolyArrs version has no POST %s", r.Path)
	}
	if !r.CreateOnly {
		item := specItemPath(r)
		if !e.Spec.HasOperation(item, "PUT") {
			return fmt.Errorf("this HolyArrs version has no PUT %s", item)
		}
	}
	return nil
}

func specItemPath(r *manifest.Resource) string {
	if r.SpecItemPath != "" {
		return r.SpecItemPath
	}
	if r.ItemPath != "" {
		return strings.NewReplacer("{key}", "{id}").Replace(r.ItemPath)
	}
	return r.Path + "/{id}"
}

func itemPath(r *manifest.Resource, id, key string) string {
	tpl := r.ItemPath
	if tpl == "" {
		tpl = r.Path + "/{id}"
	}
	return strings.NewReplacer("{id}", id, "{key}", key).Replace(tpl)
}

func isMask(raw json.RawMessage, present bool) bool {
	if !present {
		return false
	}
	s, ok := jsonx.String(raw)
	return ok && s == maskValue
}

func isUnset(raw json.RawMessage, present bool) bool {
	if !present {
		return false
	}
	if jsonx.IsNull(raw) {
		return true
	}
	s, ok := jsonx.String(raw)
	return ok && s == ""
}

func (e *Engine) knownFields(r *manifest.Resource, view []jsonx.Object, singleton jsonx.Object) map[string]bool {
	known := map[string]bool{}
	grounded := len(r.Extra) > 0 || len(view) > 0 || len(singleton) > 0
	if e.Spec != nil {
		for k := range e.Spec.KnownFields(r.Path, r.Kind == manifest.Collection, r.ListKey, r.ViewPath) {
			known[k] = true
		}
		grounded = grounded || len(known) > 0
	}
	if !grounded {
		return nil
	}
	for _, k := range r.Extra {
		known[k] = true
	}
	known[r.Key] = r.Key != ""
	if r.State != nil {
		known[r.State.Field] = true
	}
	for _, k := range r.Secrets {
		known[k] = true
	}
	for _, o := range view {
		for k := range o {
			known[k] = true
		}
	}
	for k := range singleton {
		known[k] = true
	}
	return known
}

func (e *Engine) unknownFields(label string, desired jsonx.Object, known map[string]bool) error {
	if len(known) == 0 {
		return nil
	}
	var bad []string
	for _, k := range desired.SortedKeys() {
		if !known[k] {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	msg := fmt.Sprintf("%s: unknown field(s) %s (not in the HolyArrs API description or in what the server returns); possible typo", label, strings.Join(bad, ", "))
	if e.cfg.Options.Strict {
		return fmt.Errorf("%s", msg)
	}
	e.warnOnce("unknown/"+label+"/"+strings.Join(bad, ","), msg)
	return nil
}
