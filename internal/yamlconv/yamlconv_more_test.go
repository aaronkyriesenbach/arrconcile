package yamlconv

import (
	"strings"
	"testing"
)

func TestSecondDocumentIsAnError(t *testing.T) {
	_, err := ToJSON([]byte("sources:\n  - name: a\n---\nsources:\n  - name: b\n"))
	if err == nil || !strings.Contains(err.Error(), "more than one YAML document") {
		t.Fatalf("want a multi-document error, got %v", err)
	}
}

func TestEarlierMergeSourcesWin(t *testing.T) {
	got := convertText(t, "a: &a\n  x: 1\n  y: 1\nb: &b\n  x: 2\n  z: 2\nitem:\n  <<: [*a, *b]\n  own: 3\n")
	if !strings.Contains(got, `"item":{"own":3,"x":1,"y":1,"z":2}`) {
		t.Fatalf("the first merge source must win for overlapping keys: %s", got)
	}
}

func TestExplicitKeysBeatMergedOnes(t *testing.T) {
	got := convertText(t, "a: &a\n  x: 1\nitem:\n  x: 9\n  <<: *a\n")
	if !strings.Contains(got, `"item":{"x":9}`) {
		t.Fatalf("an explicit key must beat a merged one: %s", got)
	}
}

func TestLeadingZeroIntegersAreDecimal(t *testing.T) {
	got := convertText(t, "a: 010\nb: 0x10\nc: 0o17\n")
	for _, want := range []string{`"a":10`, `"b":16`, `"c":15`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}
