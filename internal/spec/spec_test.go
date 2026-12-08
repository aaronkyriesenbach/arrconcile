package spec

import (
	"encoding/json"
	"testing"
)

const fixture = `{
  "openapi": "3.1.0",
  "info": {"title": "T", "version": "5.15"},
  "paths": {
    "/api/v1/sources": {
      "get": {"responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {"sources": {"type": "array", "items": {"$ref": "#/components/schemas/Source"}}}}}}}}},
      "post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/SourceInput"}}}}, "x-holyarrs-scope": "write"}
    },
    "/api/v1/sources/{id}": {"put": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/SourceInput"}}}}}},
    "/api/v1/alerts": {
      "get": {"responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {
        "moments": {"type": "array", "items": {"type": "string"}},
        "alerts": {"type": "array", "items": {"$ref": "#/components/schemas/Alert"}}}}}}}}}
    },
    "/api/v1/settings/naming": {
      "get": {"responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/NamingView"}}}}}},
      "put": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/NamingSettings"}}}}}
    }
  },
  "components": {"schemas": {
    "Source": {"type": "object", "properties": {"id": {"type": "integer"}, "name": {"type": "string"}, "state": {"type": "string"}}},
    "SourceInput": {"type": "object", "properties": {"name": {"type": "string"}, "priority": {"type": "integer", "minimum": 1, "maximum": 50}, "tags": {"type": ["array", "null"], "items": {"type": "string"}}}},
    "Alert": {"type": "object", "properties": {"name": {"type": "string"}}},
    "NamingSettings": {"type": "object", "properties": {"episode_pattern": {"type": "string"}}},
    "NamingView": {"type": "object", "properties": {"naming": {"$ref": "#/components/schemas/NamingSettings"}, "example": {"type": "string"}}}
  }}
}`

func parseFixture(t *testing.T) *Doc {
	t.Helper()
	d, err := Parse(json.RawMessage(fixture))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPathsAreNormalised(t *testing.T) {
	d := parseFixture(t)
	if !d.HasOperation("/sources", "GET") || !d.HasOperation("/sources/{id}", "PUT") {
		t.Fatal("paths should be stored without the /api/v1 prefix")
	}
	if d.HasOperation("/sources", "DELETE") || d.HasOperation("/nope", "GET") {
		t.Fatal("unexpected operations")
	}
	if d.Scope("/sources", "POST") != "write" {
		t.Fatal("scope not read")
	}
}

func TestListKeyPicksTheArrayOfObjects(t *testing.T) {
	d := parseFixture(t)
	if got := d.ListKey("/sources"); got != "sources" {
		t.Fatalf("sources: %q", got)
	}
	if got := d.ListKey("/alerts"); got != "alerts" {
		t.Fatalf("alerts has a second string array that must be ignored: %q", got)
	}
}

func TestDetectViewPath(t *testing.T) {
	d := parseFixture(t)
	if got := d.DetectViewPath("/settings/naming"); got != "naming" {
		t.Fatalf("got %q", got)
	}
	if got := d.DetectViewPath("/sources"); got != "" {
		t.Fatalf("collections have no view path: %q", got)
	}
}

func TestKnownFieldsUnionInputAndView(t *testing.T) {
	d := parseFixture(t)
	known := d.KnownFields("/sources", true, "sources", "")
	for _, k := range []string{"name", "priority", "tags", "id", "state"} {
		if !known[k] {
			t.Fatalf("%s should be known: %v", k, known)
		}
	}
	if known["bogus"] {
		t.Fatal("bogus must not be known")
	}
	naming := d.KnownFields("/settings/naming", false, "", "naming")
	if !naming["episode_pattern"] || naming["example"] {
		t.Fatalf("view path should select the wrapped object: %v", naming)
	}
}

func TestSchemaTypeHandlesNullableUnions(t *testing.T) {
	d := parseFixture(t)
	tags := d.InputProps("/sources", true)["tags"]
	if SchemaType(tags) != "array" {
		t.Fatalf("got %q", SchemaType(tags))
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := Parse(json.RawMessage(`not json`)); err == nil {
		t.Fatal("want an error")
	}
}
