package schema

import (
	"encoding/json"
	"sort"

	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/spec"
)

type Node struct {
	Schema               string            `json:"$schema,omitempty"`
	Title                string            `json:"title,omitempty"`
	Type                 json.RawMessage   `json:"type,omitempty"`
	Description          string            `json:"description,omitempty"`
	Enum                 []json.RawMessage `json:"enum,omitempty"`
	Properties           map[string]*Node  `json:"properties,omitempty"`
	Items                *Node             `json:"items,omitempty"`
	AnyOf                []*Node           `json:"anyOf,omitempty"`
	Minimum              *float64          `json:"minimum,omitempty"`
	Maximum              *float64          `json:"maximum,omitempty"`
	Pattern              string            `json:"pattern,omitempty"`
	Required             []string          `json:"required,omitempty"`
	AdditionalProperties *bool             `json:"additionalProperties,omitempty"`
}

const interpolationPattern = `^\$\{`

func typeNode(t string) json.RawMessage {
	return json.RawMessage(`"` + t + `"`)
}

func interpolation() *Node {
	return &Node{Type: typeNode("string"), Pattern: interpolationPattern, Description: "${env:NAME}, ${file:PATH} or ${ref:resource/key}"}
}

func convert(doc *spec.Doc, s *spec.Schema, depth int) *Node {
	s = doc.Resolve(s)
	if s == nil || depth > 6 {
		return &Node{}
	}
	n := &Node{Description: s.Description, Enum: s.Enum, Minimum: s.Minimum, Maximum: s.Maximum}
	t := spec.SchemaType(s)
	if t != "" {
		n.Type = typeNode(t)
	}
	switch t {
	case "object":
		if len(s.Properties) > 0 {
			n.Properties = map[string]*Node{}
			for k, p := range s.Properties {
				n.Properties[k] = convert(doc, p, depth+1)
			}
		}
		return n
	case "array":
		if s.Items != nil {
			n.Items = convert(doc, s.Items, depth+1)
		}
		return n
	case "":
		return n
	}
	return &Node{AnyOf: []*Node{n, interpolation()}}
}

func looseString() *Node {
	return &Node{AnyOf: []*Node{{}, interpolation()}}
}

func itemNode(doc *spec.Doc, r *manifest.Resource) *Node {
	props := map[string]*Node{}
	collection := r.Kind == manifest.Collection
	if doc != nil {
		for k, p := range doc.ViewProps(r.Path, collection, r.ListKey, r.ViewPath) {
			props[k] = convert(doc, p, 1)
		}
		for k, p := range doc.InputProps(r.Path, collection) {
			props[k] = convert(doc, p, 1)
		}
	}
	for _, k := range r.Extra {
		if _, ok := props[k]; !ok {
			props[k] = &Node{}
		}
	}
	for _, k := range r.Secrets {
		props[k] = looseString()
	}
	if r.Key != "" {
		if _, ok := props[r.Key]; !ok {
			props[r.Key] = &Node{}
		}
	}
	if r.State != nil {
		var enum []json.RawMessage
		keys := make([]string, 0, len(r.State.Actions))
		for k := range r.State.Actions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			enum = append(enum, json.RawMessage(`"`+k+`"`))
		}
		props[r.State.Field] = &Node{Type: typeNode("string"), Enum: enum, Description: "Desired state, applied through the pause and resume actions"}
	}
	open := true
	n := &Node{Type: typeNode("object"), Properties: props, AdditionalProperties: &open}
	if collection {
		n.Required = []string{r.Key}
	}
	return n
}

func Generate(reg *manifest.Registry, doc *spec.Doc) ([]byte, error) {
	root := &Node{
		Schema: "https://json-schema.org/draft/2020-12/schema",
		Title:  "holyarrs-declarative configuration",
		Type:   typeNode("object"),
		Properties: map[string]*Node{
			"holyarrs": {Type: typeNode("object"), Properties: map[string]*Node{
				"url":          {Type: typeNode("string")},
				"apiKeyFile":   {Type: typeNode("string")},
				"apiKey":       {Type: typeNode("string")},
				"readyTimeout": {Type: typeNode("string")},
			}},
			"watch": {Type: typeNode("object"), Properties: map[string]*Node{
				"interval":   {Type: typeNode("string")},
				"poll":       {Type: typeNode("string")},
				"healthAddr": {Type: typeNode("string")},
			}},
			"options": {Type: typeNode("object"), Properties: map[string]*Node{
				"strict": {Type: typeNode("boolean")},
			}},
			"prune": {Description: "true or false for everything, or a mapping of resource name to true or false", AnyOf: []*Node{{Type: typeNode("boolean")}, {Type: typeNode("object")}}},
		},
	}
	closed := false
	root.AdditionalProperties = &closed
	for _, r := range reg.Ordered() {
		item := itemNode(doc, r)
		item.Description = r.Description
		if r.Kind == manifest.Collection {
			root.Properties[r.Name] = &Node{Type: typeNode("array"), Items: item, Description: r.Description}
		} else {
			root.Properties[r.Name] = item
		}
	}
	return json.MarshalIndent(root, "", "  ")
}
