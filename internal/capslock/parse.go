package capslock

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// ParseFile reads and normalizes a capslock -output=json file.
func ParseFile(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read capslock report %s: %w", path, err)
	}
	snap, err := ParseBytes(data)
	if err != nil {
		return Snapshot{}, fmt.Errorf("parse capslock report %s: %w", path, err)
	}
	return snap, nil
}

// Parse reads and normalizes capslock -output=json content from r.
func Parse(r io.Reader) (Snapshot, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read capslock report: %w", err)
	}
	return ParseBytes(data)
}

// ParseBytes decodes and normalizes raw capslock -output=json bytes into a Snapshot.
func ParseBytes(data []byte) (Snapshot, error) {
	var raw wireReport
	if err := json.Unmarshal(data, &raw); err != nil {
		return Snapshot{}, fmt.Errorf("decode capslock JSON: %w", err)
	}

	snap := Snapshot{
		Grants:  make(map[GrantKey]Grant),
		Modules: make(map[string]string, len(raw.ModuleInfo)),
	}

	for _, mod := range raw.ModuleInfo {
		if mod.Path == "" {
			continue
		}
		snap.Modules[mod.Path] = mod.Version
	}

	pkgSet := make(map[string]struct{}, len(raw.PackageInfo))
	for _, pkg := range raw.PackageInfo {
		if pkg.Path == "" {
			continue
		}
		pkgSet[pkg.Path] = struct{}{}
	}
	if len(pkgSet) > 0 {
		snap.Packages = make([]string, 0, len(pkgSet))
		for p := range pkgSet {
			snap.Packages = append(snap.Packages, p)
		}
		slices.Sort(snap.Packages)
	}

	viaSets := make(map[GrantKey]map[string]struct{})
	seenPaths := make(map[GrantKey]map[string]struct{})

	for i, entry := range raw.CapabilityInfo {
		capName := normalizeWireCapability(entry)
		if capName == "" {
			return Snapshot{}, fmt.Errorf("capabilityInfo[%d]: missing capability name", i)
		}
		pkgDir := entry.PackageDir
		if pkgDir == "" {
			pkgDir = entry.PackageName
		}
		if pkgDir == "" {
			return Snapshot{}, fmt.Errorf("capabilityInfo[%d] (%s): missing packageDir and packageName", i, capName)
		}

		key := GrantKey{
			PackageDir: pkgDir,
			Capability: capName,
		}
		grant := snap.Grants[key]
		if grant.PackageName == "" {
			grant.PackageName = entry.PackageName
		}
		switch strings.ToUpper(strings.TrimSpace(entry.CapabilityType)) {
		case "CAPABILITY_TYPE_DIRECT", "DIRECT":
			grant.Direct = true
		case "CAPABILITY_TYPE_TRANSITIVE", "TRANSITIVE":
			grant.Transitive = true
		}

		viaSet := viaSets[key]
		if viaSet == nil {
			viaSet = make(map[string]struct{})
			viaSets[key] = viaSet
		}

		steps := make([]CallStep, 0, len(entry.Path))
		for _, ws := range entry.Path {
			var site *Site
			if ws.Site != nil {
				site = &Site{
					Filename: ws.Site.Filename,
					Line:     int64(ws.Site.Line),
					Column:   int64(ws.Site.Column),
				}
			}
			steps = append(steps, CallStep{
				Name:    ws.Name,
				Package: ws.Package,
				Site:    site,
			})
			if ws.Package != "" && ws.Package != pkgDir && !isStdlibPackage(ws.Package) {
				viaSet[ws.Package] = struct{}{}
			}
		}

		if entry.DepPath != "" || len(steps) > 0 {
			seen := seenPaths[key]
			if seen == nil {
				seen = make(map[string]struct{})
				seenPaths[key] = seen
			}
			sig := callPathSignature(entry.DepPath, steps)
			if _, ok := seen[sig]; !ok {
				seen[sig] = struct{}{}
				grant.CallPaths = append(grant.CallPaths, CallPath{
					DepPath: entry.DepPath,
					Steps:   steps,
				})
			}
		}

		snap.Grants[key] = grant
	}

	for key, grant := range snap.Grants {
		if viaSet := viaSets[key]; len(viaSet) > 0 {
			grant.ViaPackages = make([]string, 0, len(viaSet))
			for p := range viaSet {
				grant.ViaPackages = append(grant.ViaPackages, p)
			}
			slices.Sort(grant.ViaPackages)
		}
		grant.Functions = extractGrantFunctions(key.PackageDir, grant.CallPaths)
		snap.Grants[key] = grant
	}

	return snap, nil
}

func extractGrantFunctions(packageDir string, callPaths []CallPath) []string {
	if len(callPaths) == 0 {
		return nil
	}
	funcSet := make(map[string]struct{})
	for _, cp := range callPaths {
		for _, step := range cp.Steps {
			if step.Package == packageDir && step.Name != "" {
				funcSet[step.Name] = struct{}{}
			}
		}
	}
	if len(funcSet) == 0 {
		for _, cp := range callPaths {
			if len(cp.Steps) > 0 && cp.Steps[0].Name != "" {
				funcSet[cp.Steps[0].Name] = struct{}{}
			}
		}
	}
	if len(funcSet) == 0 {
		return nil
	}
	funcs := make([]string, 0, len(funcSet))
	for fn := range funcSet {
		funcs = append(funcs, fn)
	}
	slices.Sort(funcs)
	return funcs
}

func normalizeWireCapability(entry wireCapabilityInfo) CapabilityName {
	if entry.CapabilityName != "" {
		return NormalizeCapabilityName(entry.CapabilityName)
	}
	return NormalizeCapabilityName(entry.Capability)
}

func isStdlibPackage(pkg string) bool {
	first, _, _ := strings.Cut(pkg, "/")
	return !strings.Contains(first, ".")
}

// CallPathSignature returns a canonical comparison key for cp using depPath and each step's
// package and function name while ignoring source file line and column numbers.
func CallPathSignature(cp CallPath) string {
	return callPathSignature(cp.DepPath, cp.Steps)
}

// CallPathSignatureIgnoringTypeArgs returns CallPathSignature with generic type argument
// lists removed from every function name. capslock may spell the same instantiation with a
// type alias (os.DirEntry) or its target (io/fs.DirEntry) from run to run, so two call paths
// whose CallPathSignature differs but whose CallPathSignatureIgnoringTypeArgs matches differ
// only in type argument spelling.
func CallPathSignatureIgnoringTypeArgs(cp CallPath) string {
	steps := make([]CallStep, len(cp.Steps))
	for i, s := range cp.Steps {
		steps[i] = CallStep{Name: stripTypeArgs(s.Name), Package: s.Package}
	}
	return callPathSignature(stripTypeArgs(cp.DepPath), steps)
}

// stripTypeArgs removes bracketed generic type argument lists, including nested brackets,
// such as "[[]io/fs.DirEntry, io/fs.DirEntry]" from s.
func stripTypeArgs(s string) string {
	if !strings.Contains(s, "[") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	depth := 0
	for _, r := range s {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func callPathSignature(depPath string, steps []CallStep) string {
	var b strings.Builder
	b.WriteString("dep:")
	b.WriteString(depPath)
	for _, s := range steps {
		b.WriteByte('\x00')
		b.WriteString(s.Package)
		b.WriteByte('|')
		b.WriteString(s.Name)
	}
	return b.String()
}
