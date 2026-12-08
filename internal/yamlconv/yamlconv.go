package yamlconv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"holyarrs-declarative/internal/jsonx"
)

func ToJSON(data []byte) (json.RawMessage, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return json.RawMessage("null"), nil
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("line %d: the file holds more than one YAML document (a stray ---); everything after it would be ignored", extra.Line)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return json.RawMessage("null"), nil
	}
	return convert(doc.Content[0], 0)
}

func convert(n *yaml.Node, depth int) (json.RawMessage, error) {
	if depth > 64 {
		return nil, fmt.Errorf("line %d: nesting is too deep", n.Line)
	}
	switch n.Kind {
	case yaml.AliasNode:
		return convert(n.Alias, depth+1)
	case yaml.MappingNode:
		return convertMapping(n, depth)
	case yaml.SequenceNode:
		items := make([]json.RawMessage, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := convert(c, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return jsonx.Array(items)
	case yaml.ScalarNode:
		return convertScalar(n)
	}
	return nil, fmt.Errorf("line %d: unsupported YAML construct", n.Line)
}

func convertMapping(n *yaml.Node, depth int) (json.RawMessage, error) {
	out := jsonx.Object{}
	seen := map[string]bool{}
	var merges []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
			merges = append(merges, v)
			continue
		}
		if k.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("line %d: mapping keys must be plain text", k.Line)
		}
		if seen[k.Value] {
			return nil, fmt.Errorf("line %d: key %q appears twice", k.Line, k.Value)
		}
		seen[k.Value] = true
		val, err := convert(v, depth+1)
		if err != nil {
			return nil, err
		}
		out[k.Value] = val
	}
	filled := map[string]bool{}
	for _, m := range merges {
		sources := []*yaml.Node{m}
		if m.Kind == yaml.SequenceNode {
			sources = m.Content
		}
		for _, s := range sources {
			if s.Kind == yaml.AliasNode {
				s = s.Alias
			}
			raw, err := convert(s, depth+1)
			if err != nil {
				return nil, err
			}
			base, err := jsonx.ParseObject(raw)
			if err != nil {
				return nil, fmt.Errorf("line %d: a merge key needs a mapping", s.Line)
			}
			for bk, bv := range base {
				if !seen[bk] && !filled[bk] {
					out[bk] = bv
					filled[bk] = true
				}
			}
		}
	}
	return out.Raw(), nil
}

func parseInt(s string) (int64, error) {
	lower := strings.ToLower(strings.TrimLeft(s, "+-"))
	if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "0o") || strings.HasPrefix(lower, "0b") {
		return strconv.ParseInt(s, 0, 64)
	}
	return strconv.ParseInt(s, 10, 64)
}

func convertScalar(n *yaml.Node) (json.RawMessage, error) {
	switch n.ShortTag() {
	case "!!null":
		return json.RawMessage("null"), nil
	case "!!bool":
		var b bool
		if err := n.Decode(&b); err != nil {
			return nil, fmt.Errorf("line %d: %w", n.Line, err)
		}
		return json.RawMessage(strconv.FormatBool(b)), nil
	case "!!int":
		i, err := parseInt(n.Value)
		if err != nil {
			return nil, fmt.Errorf("line %d: %q is not a valid integer", n.Line, n.Value)
		}
		return json.RawMessage(strconv.FormatInt(i, 10)), nil
	case "!!float":
		f, err := strconv.ParseFloat(n.Value, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, fmt.Errorf("line %d: %q is not a usable number", n.Line, n.Value)
		}
		return json.RawMessage(strconv.FormatFloat(f, 'f', -1, 64)), nil
	}
	return jsonx.Quote(n.Value), nil
}
