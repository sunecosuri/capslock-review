package review

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

// MaxEvidenceCallPathsPerGrant is the default per-grant call-path limit in evidence JSON.
const MaxEvidenceCallPathsPerGrant = 10

// EvidencePack is the versioned machine-readable capability diff payload.
type EvidencePack struct {
	Version        int                     `json:"version"`
	Verdict        string                  `json:"verdict"`
	Counts         EvidenceCounts          `json:"counts"`
	Modules        []EvidenceModule        `json:"modules"`
	ModuleReplaces []EvidenceModuleReplace `json:"module_replaces"`
	Added          []EvidenceAddedGrant    `json:"added"`
	NewPaths       []EvidenceNewPath       `json:"new_paths"`
	TypeArgOnly    []EvidenceNewPath       `json:"type_arg_only_paths"`
	Removed        []EvidenceRemovedGrant  `json:"removed"`
}

// EvidenceCounts summarizes added, removed, new-path, ignored, and per-severity counts.
type EvidenceCounts struct {
	Added           int `json:"added"`
	Removed         int `json:"removed"`
	NewPaths        int `json:"new_paths"`
	TypeArgOnly     int `json:"type_arg_only_paths"`
	IgnoredAdded    int `json:"ignored_added"`
	IgnoredRemoved  int `json:"ignored_removed"`
	IgnoredNewPaths int `json:"ignored_new_paths"`
	High            int `json:"high"`
	Medium          int `json:"medium"`
	Low             int `json:"low"`
}

// EvidenceModule records a Go module version or presence change between base and head.
type EvidenceModule struct {
	Path        string         `json:"path"`
	Change      ModuleDiffKind `json:"change"`
	BaseVersion string         `json:"base_version,omitempty"`
	HeadVersion string         `json:"head_version,omitempty"`
}

// EvidenceModuleReplace records an added, removed, or changed go.mod replace directive.
type EvidenceModuleReplace struct {
	OldPath        string                `json:"old_path"`
	OldVersion     string                `json:"old_version,omitempty"`
	Change         ModuleReplaceDiffKind `json:"change"`
	BaseNewPath    string                `json:"base_new_path,omitempty"`
	BaseNewVersion string                `json:"base_new_version,omitempty"`
	HeadNewPath    string                `json:"head_new_path,omitempty"`
	HeadNewVersion string                `json:"head_new_version,omitempty"`
}

// EvidenceGrantModule associates a package grant with its enclosing Go module.
type EvidenceGrantModule struct {
	Path        string `json:"path"`
	BaseVersion string `json:"base_version,omitempty"`
	HeadVersion string `json:"head_version,omitempty"`
}

// EvidenceAddedGrant describes an added capability grant and its call-path evidence.
type EvidenceAddedGrant struct {
	Package            string               `json:"package"`
	PackageName        string               `json:"package_name"`
	Module             *EvidenceGrantModule `json:"module"`
	Capability         string               `json:"capability"`
	Severity           string               `json:"severity"`
	Direct             bool                 `json:"direct"`
	Transitive         bool                 `json:"transitive"`
	ViaPackages        []string             `json:"via_packages"`
	NewFunctions       []string             `json:"new_functions"`
	CallPaths          []EvidenceCallPath   `json:"call_paths"`
	CallPathCount      int                  `json:"call_path_count"`
	CallPathsTruncated bool                 `json:"call_paths_truncated"`
}

// EvidenceNewPath describes newly detected call paths or via packages on an existing grant.
type EvidenceNewPath struct {
	Package            string               `json:"package"`
	PackageName        string               `json:"package_name"`
	Module             *EvidenceGrantModule `json:"module"`
	Capability         string               `json:"capability"`
	Severity           string               `json:"severity"`
	Direct             bool                 `json:"direct"`
	Transitive         bool                 `json:"transitive"`
	BecameDirect       bool                 `json:"became_direct"`
	NewViaPackages     []string             `json:"new_via_packages"`
	NewFunctions       []string             `json:"new_functions"`
	CallPaths          []EvidenceCallPath   `json:"call_paths"`
	CallPathCount      int                  `json:"call_path_count"`
	CallPathsTruncated bool                 `json:"call_paths_truncated"`
}

// EvidenceCallPath represents a call chain reaching a capability.
type EvidenceCallPath struct {
	DepPath string             `json:"dep_path"`
	Steps   []EvidenceCallStep `json:"steps"`
}

// EvidenceCallStep represents one frame in an EvidenceCallPath.
type EvidenceCallStep struct {
	Name    string        `json:"name"`
	Package string        `json:"package"`
	Site    *EvidenceSite `json:"site,omitempty"`
}

// EvidenceSite identifies a source location for a call step.
type EvidenceSite struct {
	Filename string `json:"filename"`
	Line     int64  `json:"line"`
	Column   int64  `json:"column"`
}

// EvidenceRemovedGrant describes a removed capability grant.
type EvidenceRemovedGrant struct {
	Package     string `json:"package"`
	PackageName string `json:"package_name,omitempty"`
	Capability  string `json:"capability"`
	Severity    string `json:"severity"`
}

// RenderEvidenceJSON encodes report as pretty-printed version-1 evidence JSON ending in a newline.
func RenderEvidenceJSON(report Report) ([]byte, error) {
	return renderEvidenceJSONWithMaxPaths(report, MaxEvidenceCallPathsPerGrant)
}

func renderEvidenceJSONWithMaxPaths(report Report, maxCallPaths int) ([]byte, error) {
	pack, err := buildEvidencePack(report, maxCallPaths)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(pack, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal evidence JSON: %w", err)
	}
	return append(data, '\n'), nil
}

func buildEvidencePack(report Report, maxCallPaths int) (EvidencePack, error) {
	verdictStr, err := verdictString(report.Verdict)
	if err != nil {
		return EvidencePack{}, err
	}
	if maxCallPaths < 0 {
		maxCallPaths = 0
	}

	modules := make([]EvidenceModule, 0, len(report.ModuleDiffs))
	for _, m := range report.ModuleDiffs {
		modules = append(modules, EvidenceModule{
			Path:        m.Path,
			Change:      m.Kind,
			BaseVersion: m.BaseVersion,
			HeadVersion: m.HeadVersion,
		})
	}

	moduleReplaces := make([]EvidenceModuleReplace, 0, len(report.ModuleReplaces))
	for _, r := range report.ModuleReplaces {
		moduleReplaces = append(moduleReplaces, EvidenceModuleReplace{
			OldPath:        r.OldPath,
			OldVersion:     r.OldVersion,
			Change:         r.Kind,
			BaseNewPath:    r.BaseNewPath,
			BaseNewVersion: r.BaseNewVersion,
			HeadNewPath:    r.HeadNewPath,
			HeadNewVersion: r.HeadNewVersion,
		})
	}

	added := make([]EvidenceAddedGrant, 0, len(report.Added))
	for _, ch := range report.Added {
		mod := buildEvidenceGrantModule(ch)
		callPaths, totalPaths, truncated := capEvidenceCallPaths(ch.CallPaths, maxCallPaths)

		added = append(added, EvidenceAddedGrant{
			Package:            ch.PackageDir,
			PackageName:        ch.PackageName,
			Module:             mod,
			Capability:         string(ch.Capability),
			Severity:           ch.Severity.String(),
			Direct:             ch.Direct,
			Transitive:         ch.Transitive,
			ViaPackages:        nonNilStrings(ch.ViaPackages),
			NewFunctions:       nonNilStrings(ch.NewFunctions),
			CallPaths:          callPaths,
			CallPathCount:      totalPaths,
			CallPathsTruncated: truncated,
		})
	}

	newPaths := buildEvidenceNewPaths(report.NewPaths, maxCallPaths)
	typeArgOnly := buildEvidenceNewPaths(report.TypeArgOnlyPaths, maxCallPaths)

	removed := make([]EvidenceRemovedGrant, 0, len(report.Removed))
	for _, ch := range report.Removed {
		removed = append(removed, EvidenceRemovedGrant{
			Package:     ch.PackageDir,
			PackageName: ch.PackageName,
			Capability:  string(ch.Capability),
			Severity:    ch.Severity.String(),
		})
	}

	return EvidencePack{
		Version: 1,
		Verdict: verdictStr,
		Counts: EvidenceCounts{
			Added:           len(report.Added),
			Removed:         len(report.Removed),
			NewPaths:        len(report.NewPaths),
			TypeArgOnly:     len(report.TypeArgOnlyPaths),
			IgnoredAdded:    report.IgnoredAdded,
			IgnoredRemoved:  report.IgnoredRemoved,
			IgnoredNewPaths: report.IgnoredNewPaths,
			High:            report.CountsBySeverity[SeverityHigh],
			Medium:          report.CountsBySeverity[SeverityMedium],
			Low:             report.CountsBySeverity[SeverityLow],
		},
		Modules:        modules,
		ModuleReplaces: moduleReplaces,
		Added:          added,
		NewPaths:       newPaths,
		TypeArgOnly:    typeArgOnly,
		Removed:        removed,
	}, nil
}

func buildEvidenceNewPaths(changes []CapabilityChange, maxCallPaths int) []EvidenceNewPath {
	newPaths := make([]EvidenceNewPath, 0, len(changes))
	for _, ch := range changes {
		mod := buildEvidenceGrantModule(ch)
		callPaths, totalPaths, truncated := capEvidenceCallPaths(ch.CallPaths, maxCallPaths)

		newPaths = append(newPaths, EvidenceNewPath{
			Package:            ch.PackageDir,
			PackageName:        ch.PackageName,
			Module:             mod,
			Capability:         string(ch.Capability),
			Severity:           ch.Severity.String(),
			Direct:             ch.Direct,
			Transitive:         ch.Transitive,
			BecameDirect:       ch.BecameDirect,
			NewViaPackages:     nonNilStrings(ch.ViaPackages),
			NewFunctions:       nonNilStrings(ch.NewFunctions),
			CallPaths:          callPaths,
			CallPathCount:      totalPaths,
			CallPathsTruncated: truncated,
		})
	}

	return newPaths
}

func buildEvidenceGrantModule(ch CapabilityChange) *EvidenceGrantModule {
	if ch.ModulePath == "" {
		return nil
	}
	return &EvidenceGrantModule{
		Path:        ch.ModulePath,
		BaseVersion: ch.ModuleBaseVersion,
		HeadVersion: ch.ModuleHeadVersion,
	}
}

func capEvidenceCallPaths(src []capslock.CallPath, maxCallPaths int) ([]EvidenceCallPath, int, bool) {
	totalPaths := len(src)
	limit := min(maxCallPaths, totalPaths)
	callPaths := make([]EvidenceCallPath, 0, limit)
	for _, cp := range src[:limit] {
		callPaths = append(callPaths, convertEvidenceCallPath(cp))
	}
	return callPaths, totalPaths, limit < totalPaths
}

func convertEvidenceCallPath(cp capslock.CallPath) EvidenceCallPath {
	steps := make([]EvidenceCallStep, 0, len(cp.Steps))
	for _, s := range cp.Steps {
		var site *EvidenceSite
		if s.Site != nil {
			site = &EvidenceSite{
				Filename: s.Site.Filename,
				Line:     s.Site.Line,
				Column:   s.Site.Column,
			}
		}
		steps = append(steps, EvidenceCallStep{
			Name:    s.Name,
			Package: s.Package,
			Site:    site,
		})
	}
	return EvidenceCallPath{
		DepPath: cp.DepPath,
		Steps:   steps,
	}
}

func nonNilStrings(s []string) []string {
	if len(s) == 0 {
		return []string{}
	}
	return slices.Clone(s)
}
