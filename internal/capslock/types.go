package capslock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// CapabilityName is a normalized capslock capability identifier without the CAPABILITY_ prefix.
type CapabilityName string

// NormalizeCapabilityName normalizes a raw capability name from JSON or YAML config.
func NormalizeCapabilityName(raw string) CapabilityName {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "CAPABILITY_")
	return CapabilityName(s)
}

// GrantKey uniquely identifies a capability held by one Go package.
type GrantKey struct {
	PackageDir string
	Capability CapabilityName
}

// Site identifies a source location within a call path.
type Site struct {
	Filename string
	Line     int64
	Column   int64
}

// CallStep represents one frame in a capslock capability call chain.
type CallStep struct {
	Name    string
	Package string
	Site    *Site
}

// CallPath represents a recorded call chain reaching a capability.
type CallPath struct {
	DepPath string
	Steps   []CallStep
}

// Grant aggregates all capslock findings for a (PackageDir, Capability) pair.
type Grant struct {
	PackageName string
	Direct      bool
	Transitive  bool
	ViaPackages []string
	Functions   []string
	CallPaths   []CallPath
}

// Snapshot is the normalized domain representation of one capslock -output=json run.
type Snapshot struct {
	Grants   map[GrantKey]Grant
	Modules  map[string]string
	Packages []string
}

type wireReport struct {
	CapabilityInfo []wireCapabilityInfo `json:"capabilityInfo"`
	ModuleInfo     []wireModuleInfo     `json:"moduleInfo"`
	PackageInfo    []wirePackageInfo    `json:"packageInfo"`
}

type wireCapabilityInfo struct {
	PackageName    string         `json:"packageName"`
	CapabilityName string         `json:"capabilityName"`
	Capability     string         `json:"capability"`
	DepPath        string         `json:"depPath"`
	Path           []wireCallSite `json:"path"`
	PackageDir     string         `json:"packageDir"`
	CapabilityType string         `json:"capabilityType"`
}

type wireCallSite struct {
	Name    string    `json:"name"`
	Site    *wireSite `json:"site"`
	Package string    `json:"package"`
}

type wireSite struct {
	Filename string    `json:"filename"`
	Line     flexInt64 `json:"line"`
	Column   flexInt64 `json:"column"`
}

type wireModuleInfo struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

type wirePackageInfo struct {
	Path         string   `json:"path"`
	IgnoredFiles []string `json:"ignoredFiles"`
}

// flexInt64 decodes protojson string-encoded int64 fields ("20") as well as JSON numbers (20).
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("decode quoted int64: %w", err)
		}
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("parse quoted int64 %q: %w", s, err)
		}
		*f = flexInt64(v)
		return nil
	}
	v, err := strconv.ParseInt(string(trimmed), 10, 64)
	if err != nil {
		return fmt.Errorf("parse numeric int64 %q: %w", string(trimmed), err)
	}
	*f = flexInt64(v)
	return nil
}
