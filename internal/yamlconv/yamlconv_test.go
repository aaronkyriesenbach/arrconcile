package yamlconv

import (
	"strings"
	"testing"
)

func convertText(t *testing.T, text string) string {
	t.Helper()
	out, err := ToJSON([]byte(text))
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}
	return string(out)
}

func TestYAML11BooleanWordsStayText(t *testing.T) {
	got := convertText(t, "on: yes\noff: no\nname: n\nflag: true\nother: false\nquoted: \"on\"\n")
	for _, want := range []string{`"on":"yes"`, `"off":"no"`, `"name":"n"`, `"flag":true`, `"other":false`, `"quoted":"on"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestScalarsAndNesting(t *testing.T) {
	got := convertText(t, "a: 5\nb: 1.5\nc: 0x10\nd: ~\ne: [1, two, {f: g}]\nh: 2024-01-01\ni: |\n  line\n")
	for _, want := range []string{`"a":5`, `"b":1.5`, `"c":16`, `"d":null`, `"e":[1,"two",{"f":"g"}]`, `"h":"2024-01-01"`, `"i":"line\n"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestSpecialCharactersAreNotHTMLEscaped(t *testing.T) {
	got := convertText(t, "url: \"http://h/?a=1&b=2\"\n")
	if !strings.Contains(got, `a=1&b=2`) {
		t.Fatalf("got %s", got)
	}
}

func TestAnchorsAliasesAndMergeKeys(t *testing.T) {
	got := convertText(t, "base: &b\n  allow_local_network: true\n  priority: 5\nitem:\n  <<: *b\n  priority: 9\n  name: x\n")
	if !strings.Contains(got, `"item":{"allow_local_network":true,"name":"x","priority":9}`) {
		t.Fatalf("merge key not applied: %s", got)
	}
}

func TestDuplicateKeysAreRejected(t *testing.T) {
	if _, err := ToJSON([]byte("a: 1\na: 2\n")); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("want a duplicate key error, got %v", err)
	}
}

func TestEmptyAndInvalidDocuments(t *testing.T) {
	if got := convertText(t, ""); got != "null" {
		t.Fatalf("empty document: %s", got)
	}
	if _, err := ToJSON([]byte("a: [1, 2")); err == nil {
		t.Fatal("invalid YAML must fail")
	}
	if _, err := ToJSON([]byte("? [a, b]\n: c\n")); err == nil {
		t.Fatal("non-text keys must fail")
	}
}
