package review

import (
	"fmt"
	"strings"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

// Severity ranks the risk level assigned to a capability.
type Severity uint8

const (
	SeverityIgnore Severity = iota
	SeverityLow
	SeverityMedium
	SeverityHigh
)

// String returns the canonical lowercase severity name.
func (s Severity) String() string {
	switch s {
	case SeverityIgnore:
		return "ignore"
	case SeverityLow:
		return "low"
	case SeverityMedium:
		return "medium"
	case SeverityHigh:
		return "high"
	default:
		return fmt.Sprintf("severity(%d)", uint8(s))
	}
}

// ParseSeverity parses a severity string from configuration.
func ParseSeverity(raw string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ignore":
		return SeverityIgnore, nil
	case "low":
		return SeverityLow, nil
	case "medium":
		return SeverityMedium, nil
	case "high":
		return SeverityHigh, nil
	default:
		return SeverityIgnore, fmt.Errorf("invalid severity %q (allowed: high, medium, low, ignore)", raw)
	}
}

// SeverityResolver returns the effective severity for a normalized capability.
type SeverityResolver interface {
	SeverityFor(cap capslock.CapabilityName) Severity
}

// Verdict summarizes whether new non-ignored capabilities were introduced.
type Verdict uint8

const (
	VerdictSafe Verdict = iota
	VerdictReviewRequired
)

// String returns a human-readable identifier for the verdict.
func (v Verdict) String() string {
	switch v {
	case VerdictSafe:
		return "safe"
	case VerdictReviewRequired:
		return "review_required"
	default:
		return fmt.Sprintf("verdict(%d)", uint8(v))
	}
}

// CapabilityChange describes one added, removed, or newly-pathed (package, capability) grant.
type CapabilityChange struct {
	PackageDir        string
	PackageName       string
	ModulePath        string
	ModuleBaseVersion string
	ModuleHeadVersion string
	Capability        capslock.CapabilityName
	Severity          Severity
	Direct            bool
	Transitive        bool
	BecameDirect      bool
	ViaPackages       []string
	NewFunctions      []string
	CallPaths         []capslock.CallPath
}

// ModuleDiffKind identifies how a Go module changed between base and head.
type ModuleDiffKind string

const (
	ModuleAdded   ModuleDiffKind = "added"
	ModuleRemoved ModuleDiffKind = "removed"
	ModuleUpdated ModuleDiffKind = "updated"
)

// ModuleDiff records a version or presence change for an external module.
type ModuleDiff struct {
	Path        string
	Kind        ModuleDiffKind
	BaseVersion string
	HeadVersion string
}

// ModuleReplace represents one replace directive from a go.mod file.
type ModuleReplace struct {
	OldPath    string
	OldVersion string
	NewPath    string
	NewVersion string
}

// ModuleReplaceDiffKind identifies how a go.mod replace directive changed between base and head.
type ModuleReplaceDiffKind string

const (
	ModuleReplaceAdded   ModuleReplaceDiffKind = "added"
	ModuleReplaceRemoved ModuleReplaceDiffKind = "removed"
	ModuleReplaceChanged ModuleReplaceDiffKind = "changed"
)

// ModuleReplaceDiff records an added, removed, or changed go.mod replace directive.
type ModuleReplaceDiff struct {
	OldPath        string
	OldVersion     string
	Kind           ModuleReplaceDiffKind
	BaseNewPath    string
	BaseNewVersion string
	HeadNewPath    string
	HeadNewVersion string
}

// Report holds the complete diff analysis and risk evaluation result.
//
// TypeArgOnlyPaths lists head-only call paths on existing grants that pair uniquely with a
// base-only call path and satisfy all strict type-argument-spelling demotion rules. They are
// reported separately from NewPaths so that capslock's unstable alias spelling does not inflate
// new-path counts or labels, while genuinely new or ambiguous paths fail closed into NewPaths.
type Report struct {
	Verdict          Verdict
	Added            []CapabilityChange
	NewPaths         []CapabilityChange
	TypeArgOnlyPaths []CapabilityChange
	Removed          []CapabilityChange
	IgnoredAdded     int
	IgnoredNewPaths  int
	IgnoredRemoved   int
	ModuleDiffs      []ModuleDiff
	ModuleReplaces   []ModuleReplaceDiff
	CountsBySeverity map[Severity]int
}
