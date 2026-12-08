package spec

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const prefix = "/api/v1"

type Schema struct {
	Ref         string             `json:"$ref"`
	Type        json.RawMessage    `json:"type"`
	Description string             `json:"description"`
	Properties  map[string]*Schema `json:"properties"`
	Items       *Schema            `json:"items"`
	Required    []string           `json:"required"`
	Enum        []json.RawMessage  `json:"enum"`
	Nullable    bool               `json:"nullable"`
	Minimum     *float64           `json:"minimum"`
	Maximum     *float64           `json:"maximum"`
	AdditionalP json.RawMessage    `json:"additionalProperties"`
	Format      string             `json:"format"`
}

type media struct {
	Schema *Schema `json:"schema"`
}

type body struct {
	Content map[string]media `json:"content"`
}

type response struct {
	Content map[string]media `json:"content"`
}

type Operation struct {
	OperationID string              `json:"operationId"`
	RequestBody *body               `json:"requestBody"`
	Responses   map[string]response `json:"responses"`
	Scope       string              `json:"x-holyarrs-scope"`
	Permission  string              `json:"x-holyarrs-permission"`
	Part        string              `json:"x-holyarrs-part"`
}

type PathItem struct {
	Get    *Operation `json:"get"`
	Post   *Operation `json:"post"`
	Put    *Operation `json:"put"`
	Delete *Operation `json:"delete"`
}

type Info struct {
	Version string `json:"version"`
	Title   string `json:"title"`
}

type Doc struct {
	Info       Info                `json:"info"`
	Paths      map[string]PathItem `json:"paths"`
	Components struct {
		Schemas map[string]*Schema `json:"schemas"`
	} `json:"components"`
}

func Parse(raw json.RawMessage) (*Doc, error) {
	var d Doc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parse OpenAPI document: %w", err)
	}
	trimmed := make(map[string]PathItem, len(d.Paths))
	for p, item := range d.Paths {
		trimmed[strings.TrimPrefix(p, prefix)] = item
	}
	d.Paths = trimmed
	return &d, nil
}

func (d *Doc) Resolve(s *Schema) *Schema {
	for i := 0; s != nil && s.Ref != "" && i < 16; i++ {
		name := s.Ref[strings.LastIndex(s.Ref, "/")+1:]
		s = d.Components.Schemas[name]
	}
	return s
}

func (d *Doc) operation(path, method string) *Operation {
	item, ok := d.Paths[path]
	if !ok {
		return nil
	}
	switch method {
	case "GET":
		return item.Get
	case "POST":
		return item.Post
	case "PUT":
		return item.Put
	case "DELETE":
		return item.Delete
	}
	return nil
}

func (d *Doc) HasOperation(path, method string) bool {
	return d.operation(path, method) != nil
}

func (d *Doc) Scope(path, method string) string {
	if op := d.operation(path, method); op != nil {
		return op.Scope
	}
	return ""
}

func (d *Doc) BodySchema(path, method string) *Schema {
	op := d.operation(path, method)
	if op == nil || op.RequestBody == nil {
		return nil
	}
	m, ok := op.RequestBody.Content["application/json"]
	if !ok {
		return nil
	}
	return d.Resolve(m.Schema)
}

func (d *Doc) rawBodySchema(path, method string) *Schema {
	op := d.operation(path, method)
	if op == nil || op.RequestBody == nil {
		return nil
	}
	return op.RequestBody.Content["application/json"].Schema
}

func (d *Doc) responseSchema(path, method string) *Schema {
	op := d.operation(path, method)
	if op == nil {
		return nil
	}
	for _, code := range []string{"200", "201"} {
		if r, ok := op.Responses[code]; ok {
			if m, ok := r.Content["application/json"]; ok {
				return m.Schema
			}
		}
	}
	return nil
}

func isArray(s *Schema) bool {
	return s != nil && strings.Contains(string(s.Type), "array")
}

func (d *Doc) ListKey(path string) string {
	list := d.Resolve(d.responseSchema(path, "GET"))
	if list == nil {
		return ""
	}
	keys := make([]string, 0, len(list.Properties))
	for k, p := range list.Properties {
		if isArray(p) && p.Items != nil && p.Items.Ref != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 1 {
		return keys[0]
	}
	last := path[strings.LastIndex(path, "/")+1:]
	last = strings.ReplaceAll(last, "-", "_")
	for _, k := range keys {
		if k == last {
			return k
		}
	}
	return ""
}

func (d *Doc) DetectViewPath(path string) string {
	in := d.rawBodySchema(path, "PUT")
	view := d.Resolve(d.responseSchema(path, "GET"))
	if in == nil || in.Ref == "" || view == nil {
		return ""
	}
	for k, p := range view.Properties {
		if p.Ref == in.Ref {
			return k
		}
	}
	return ""
}

func propNames(s *Schema) map[string]*Schema {
	if s == nil {
		return nil
	}
	return s.Properties
}

func (d *Doc) InputProps(path string, collection bool) map[string]*Schema {
	if collection {
		if p := propNames(d.BodySchema(path, "POST")); p != nil {
			return p
		}
	}
	return propNames(d.BodySchema(path, "PUT"))
}

func (d *Doc) ViewProps(path string, collection bool, listKey, viewPath string) map[string]*Schema {
	root := d.Resolve(d.responseSchema(path, "GET"))
	if root == nil {
		return nil
	}
	if collection {
		if listKey == "" {
			return nil
		}
		arr := root.Properties[listKey]
		if arr == nil || arr.Items == nil {
			return nil
		}
		return propNames(d.Resolve(arr.Items))
	}
	if viewPath != "" {
		return propNames(d.Resolve(root.Properties[viewPath]))
	}
	return root.Properties
}

func (d *Doc) KnownFields(path string, collection bool, listKey, viewPath string) map[string]bool {
	known := map[string]bool{}
	for k := range d.InputProps(path, collection) {
		known[k] = true
	}
	for k := range d.ViewProps(path, collection, listKey, viewPath) {
		known[k] = true
	}
	return known
}

func SchemaType(s *Schema) string {
	if s == nil {
		return ""
	}
	var single string
	if json.Unmarshal(s.Type, &single) == nil {
		return single
	}
	var multi []string
	if json.Unmarshal(s.Type, &multi) == nil {
		for _, t := range multi {
			if t != "null" {
				return t
			}
		}
	}
	return ""
}
