package config

import "testing"

func TestExplicitEmptyHealthAddrTurnsTheEndpointsOff(t *testing.T) {
	cfg, err := parse(t, "watch:\n  healthAddr: \"\"\n", map[string]string{"HOLYARRS_DECLARATIVE_HEALTH_ADDR": "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Watch.HealthAddr != "" {
		t.Fatalf("an explicit empty value must win over the environment, got %q", cfg.Watch.HealthAddr)
	}
	fallback, err := parse(t, "watch:\n  interval: 1m\n", map[string]string{"HOLYARRS_DECLARATIVE_HEALTH_ADDR": "127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if fallback.Watch.HealthAddr != "127.0.0.1:8080" {
		t.Fatalf("the environment is the default, got %q", fallback.Watch.HealthAddr)
	}
}

func TestMultipleYAMLDocumentsAreRejected(t *testing.T) {
	if _, err := parse(t, "sources:\n  - name: a\n---\nsources: []\n", nil); err == nil {
		t.Fatal("a second document must not be silently ignored")
	}
}
