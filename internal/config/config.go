package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/review"
)

// DefaultConfigFile is the config filename searched in the current directory when --config is omitted.
const DefaultConfigFile = ".capslock-review.yaml"

var builtinSeverities = map[capslock.CapabilityName]review.Severity{
	"ARBITRARY_EXECUTION": review.SeverityHigh,
	"EXEC":                review.SeverityHigh,
	"UNSAFE_POINTER":      review.SeverityHigh,
	"CGO":                 review.SeverityHigh,
	"SYSTEM_CALLS":        review.SeverityHigh,
	"NETWORK":             review.SeverityHigh,
	"FILES":               review.SeverityHigh,

	"OPERATING_SYSTEM":    review.SeverityMedium,
	"MODIFY_SYSTEM_STATE": review.SeverityMedium,
	"READ_SYSTEM_STATE":   review.SeverityMedium,
	"RUNTIME":             review.SeverityMedium,
	"REFLECT":             review.SeverityMedium,

	"UNANALYZED": review.SeverityLow,
}

// Config holds validated risk policy loaded from .capslock-review.yaml or built-in defaults.
type Config struct {
	Version         int
	DefaultSeverity review.Severity
	Capabilities    map[capslock.CapabilityName]review.Severity
}

type rawConfig struct {
	Version         *int              `yaml:"version"`
	DefaultSeverity string            `yaml:"default_severity"`
	Capabilities    map[string]string `yaml:"capabilities"`
}

// Default returns the built-in default policy configuration.
func Default() Config {
	return Config{
		Version:         1,
		DefaultSeverity: review.SeverityMedium,
		Capabilities:    make(map[capslock.CapabilityName]review.Severity),
	}
}

// Load reads configuration from explicitPath if non-empty, or from DefaultConfigFile in the
// working directory if it exists, falling back to Default() when the default file is absent.
func Load(explicitPath string) (Config, error) {
	path := explicitPath
	required := true
	if path == "" {
		path = DefaultConfigFile
		required = false
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !required && errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	cfg, err := ParseBytes(data)
	if err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

// ParseBytes decodes and validates YAML configuration bytes.
func ParseBytes(data []byte) (Config, error) {
	cfg := Default()

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var raw rawConfig
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("decode YAML: %w", err)
	}

	var extra any
	if err := dec.Decode(&extra); err == nil {
		return Config{}, errors.New("multiple YAML documents are not supported")
	} else if !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("decode trailing YAML: %w", err)
	}

	if raw.Version != nil {
		if *raw.Version != 1 {
			return Config{}, fmt.Errorf("unsupported config version %d (supported: 1)", *raw.Version)
		}
		cfg.Version = *raw.Version
	}

	if strings.TrimSpace(raw.DefaultSeverity) != "" {
		sev, err := review.ParseSeverity(raw.DefaultSeverity)
		if err != nil {
			return Config{}, fmt.Errorf("default_severity: %w", err)
		}
		cfg.DefaultSeverity = sev
	}

	for rawKey, rawVal := range raw.Capabilities {
		norm := capslock.NormalizeCapabilityName(rawKey)
		if norm == "" {
			return Config{}, fmt.Errorf("capabilities: empty capability key %q", rawKey)
		}
		sev, err := review.ParseSeverity(rawVal)
		if err != nil {
			return Config{}, fmt.Errorf("capabilities[%q]: %w", rawKey, err)
		}
		if _, dup := cfg.Capabilities[norm]; dup {
			return Config{}, fmt.Errorf("capabilities: duplicate normalized key %q", norm)
		}
		cfg.Capabilities[norm] = sev
	}

	return cfg, nil
}

// SeverityFor resolves the effective severity for capability using exact match, parent prefix
// before '/', built-in defaults, and finally DefaultSeverity.
func (c Config) SeverityFor(capability capslock.CapabilityName) review.Severity {
	norm := capslock.NormalizeCapabilityName(string(capability))

	if sev, ok := lookupCapability(c.Capabilities, builtinSeverities, norm); ok {
		return sev
	}
	if parent, _, hasSub := strings.Cut(string(norm), "/"); hasSub {
		if sev, ok := lookupCapability(c.Capabilities, builtinSeverities, capslock.CapabilityName(parent)); ok {
			return sev
		}
	}
	return c.DefaultSeverity
}

func lookupCapability(
	overrides map[capslock.CapabilityName]review.Severity,
	builtins map[capslock.CapabilityName]review.Severity,
	key capslock.CapabilityName,
) (review.Severity, bool) {
	if sev, ok := overrides[key]; ok {
		return sev, true
	}
	if sev, ok := builtins[key]; ok {
		return sev, true
	}
	return 0, false
}
