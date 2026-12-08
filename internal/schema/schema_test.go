package schema

import (
	"encoding/json"
	"testing"

	"holyarrs-declarative/internal/manifest"
)

func TestGenerateWithoutSpecStillDescribesEveryResource(t *testing.T) {
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Generate(reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var root Node
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Ordered() {
		node, ok := root.Properties[r.Name]
		if !ok {
			t.Fatalf("%s missing from the schema", r.Name)
		}
		if r.Kind == manifest.Collection && node.Items == nil {
			t.Fatalf("%s should be an array", r.Name)
		}
	}
	for _, k := range []string{"holyarrs", "watch", "options", "prune"} {
		if _, ok := root.Properties[k]; !ok {
			t.Fatalf("%s missing", k)
		}
	}
	if root.AdditionalProperties == nil || *root.AdditionalProperties {
		t.Fatal("the top level must reject unknown keys")
	}
}

func TestSecretFieldsAcceptInterpolation(t *testing.T) {
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Generate(reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var root Node
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	sources := root.Properties["sources"].Items
	if sources.Properties["api_key"] == nil || len(sources.Properties["api_key"].AnyOf) != 2 {
		t.Fatalf("api_key should accept a string or an interpolation: %+v", sources.Properties["api_key"])
	}
	state := sources.Properties["state"]
	if len(state.Enum) != 2 {
		t.Fatalf("state enum wrong: %+v", state)
	}
	if len(sources.Required) != 1 || sources.Required[0] != "name" {
		t.Fatalf("name must be required: %v", sources.Required)
	}
}
