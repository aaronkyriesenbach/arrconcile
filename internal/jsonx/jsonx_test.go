package jsonx

import (
	"encoding/json"
	"testing"
)

func TestSubset(t *testing.T) {
	cases := []struct {
		name string
		want string
		have string
		ok   bool
	}{
		{"equal scalars", `5`, `5`, true},
		{"number formats", `5`, `5.0`, true},
		{"different numbers", `5`, `6`, false},
		{"strings", `"a"`, `"a"`, true},
		{"different strings", `"a"`, `"A"`, false},
		{"object subset", `{"a":1}`, `{"a":1,"b":2}`, true},
		{"object missing", `{"c":1}`, `{"a":1,"b":2}`, false},
		{"nested subset", `{"u":{"f":false}}`, `{"u":{"f":false,"g":true}}`, true},
		{"array exact", `[1,2]`, `[1,2]`, true},
		{"array order", `[1,2]`, `[2,1]`, false},
		{"array len", `[1]`, `[1,2]`, false},
		{"array of objects subset", `[{"a":1}]`, `[{"a":1,"b":2}]`, true},
		{"null vs null", `null`, `null`, true},
		{"bool", `true`, `true`, true},
		{"empty array vs empty", `[]`, `[]`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Subset(json.RawMessage(c.want), json.RawMessage(c.have), true); got != c.ok {
				t.Fatalf("Subset(%s,%s)=%v want %v", c.want, c.have, got, c.ok)
			}
		})
	}
}

func TestSubsetNullMatchesAbsent(t *testing.T) {
	if !Subset(json.RawMessage(`null`), nil, false) {
		t.Fatal("null should match absent")
	}
	if Subset(json.RawMessage(`1`), nil, false) {
		t.Fatal("value should not match absent")
	}
	o, err := ParseObject(json.RawMessage(`{"a":{"b":"x"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := Get(o, "a.b"); !ok || Scalar(v) != "x" {
		t.Fatalf("Get failed: %s %v", v, ok)
	}
	if _, ok := Get(o, "a.c"); ok {
		t.Fatal("unexpected hit")
	}
}
