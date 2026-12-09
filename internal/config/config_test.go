package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/config"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func TestDefaultSeveritiesAndResolutionOrder(t *testing.T) {
	cfg := config.Default()

	cases := []struct {
		cap  capslock.CapabilityName
		want review.Severity
	}{
		{"ARBITRARY_EXECUTION", review.SeverityHigh},
		{"EXEC", review.SeverityHigh},
		{"UNSAFE_POINTER", review.SeverityHigh},
		{"CGO", review.SeverityHigh},
		{"SYSTEM_CALLS", review.SeverityHigh},
		{"NETWORK", review.SeverityHigh},
		{"FILES", review.SeverityHigh},
		{"OPERATING_SYSTEM", review.SeverityMedium},
		{"MODIFY_SYSTEM_STATE", review.SeverityMedium},
		{"MODIFY_SYSTEM_STATE/ENV", review.SeverityMedium},
		{"READ_SYSTEM_STATE", review.SeverityMedium},
		{"RUNTIME", review.SeverityMedium},
		{"REFLECT", review.SeverityMedium},
		{"UNANALYZED", review.SeverityLow},
		{"UNKNOWN_FUTURE_CAP", review.SeverityMedium},
	}

	for _, tc := range cases {
		if got := cfg.SeverityFor(tc.cap); got != tc.want {
			t.Errorf("Default().SeverityFor(%q) = %v, want %v", tc.cap, got, tc.want)
		}
	}
}

func TestParseBytesOverridesAndNormalization(t *testing.T) {
	yamlData := []byte(`
version: 1
default_severity: low
capabilities:
  CAPABILITY_UNANALYZED: ignore
  REFLECT: high
  MODIFY_SYSTEM_STATE/ENV: high
  FILES: medium
`)
	cfg, err := config.ParseBytes(yamlData)
	if err != nil {
		t.Fatalf("ParseBytes unexpected error: %v", err)
	}

	if got := cfg.SeverityFor("UNANALYZED"); got != review.SeverityIgnore {
		t.Errorf("UNANALYZED = %v, want ignore", got)
	}
	if got := cfg.SeverityFor("REFLECT"); got != review.SeverityHigh {
		t.Errorf("REFLECT = %v, want high", got)
	}
	if got := cfg.SeverityFor("MODIFY_SYSTEM_STATE/ENV"); got != review.SeverityHigh {
		t.Errorf("MODIFY_SYSTEM_STATE/ENV = %v, want high", got)
	}
	if got := cfg.SeverityFor("MODIFY_SYSTEM_STATE"); got != review.SeverityMedium {
		t.Errorf("MODIFY_SYSTEM_STATE = %v, want medium", got)
	}
	if got := cfg.SeverityFor("FILES"); got != review.SeverityMedium {
		t.Errorf("FILES = %v, want medium", got)
	}
	if got := cfg.SeverityFor("UNLISTED_CAP"); got != review.SeverityLow {
		t.Errorf("UNLISTED_CAP = %v, want default_severity low", got)
	}
}

func TestParseBytesParentOverrideAppliesToSubcapability(t *testing.T) {
	yamlData := []byte(`
capabilities:
  MODIFY_SYSTEM_STATE: ignore
`)
	cfg, err := config.ParseBytes(yamlData)
	if err != nil {
		t.Fatalf("ParseBytes unexpected error: %v", err)
	}
	if got := cfg.SeverityFor("MODIFY_SYSTEM_STATE/ENV"); got != review.SeverityIgnore {
		t.Errorf("MODIFY_SYSTEM_STATE/ENV = %v, want ignore via parent", got)
	}
}

func TestParseBytesRejectsInvalidYAML(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{name: "unknown field", yaml: "unknown_key: true\n"},
		{name: "bad version", yaml: "version: 2\n"},
		{name: "bad default severity", yaml: "default_severity: critical\n"},
		{name: "bad capability severity", yaml: "capabilities:\n  EXEC: critical\n"},
		{name: "duplicate normalized key", yaml: "capabilities:\n  EXEC: high\n  CAPABILITY_EXEC: low\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := config.ParseBytes([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadBehavior(t *testing.T) {
	dir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	// Omitted --config with no .capslock-review.yaml falls back to defaults.
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load(\"\") without file unexpected error: %v", err)
	}
	if cfg.SeverityFor("EXEC") != review.SeverityHigh {
		t.Errorf("expected default EXEC=high, got %v", cfg.SeverityFor("EXEC"))
	}

	// Explicit missing --config returns error.
	if _, err := config.Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("Load(explicit missing) expected error, got nil")
	}

	// Default file present in CWD is picked up automatically.
	if err := os.WriteFile(filepath.Join(dir, config.DefaultConfigFile), []byte("capabilities:\n  EXEC: ignore\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatalf("Load(\"\") with default file unexpected error: %v", err)
	}
	if cfg.SeverityFor("EXEC") != review.SeverityIgnore {
		t.Errorf("expected EXEC=ignore from default file, got %v", cfg.SeverityFor("EXEC"))
	}
}
