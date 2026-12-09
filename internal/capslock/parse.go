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
			if ws.Package != "" && ws.Package != pkgDir && !IsStdlibPackage(ws.Package) {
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

// IsStdlibPackage reports whether pkg is a Go standard library import path
// (non-empty and its first path element contains no dot).
func IsStdlibPackage(pkg string) bool {
	if pkg == "" {
		return false
	}
	first, _, _ := strings.Cut(pkg, "/")
	return !strings.Contains(first, ".")
}

// CallPathSignature returns a canonical comparison key for cp using depPath and each step's
// package and function name while ignoring source file line and column numbers.
func CallPathSignature(cp CallPath) string {
	return callPathSignature(cp.DepPath, cp.Steps)
}

// CallPathSignatureIgnoringTypeArgs returns CallPathSignature with generic type argument
// lists removed from every function name. If a string contains malformed brackets, quotes,
// or comments, it is left unmodified (fail-closed).
func CallPathSignatureIgnoringTypeArgs(cp CallPath) string {
	steps := make([]CallStep, len(cp.Steps))
	for i, s := range cp.Steps {
		stripped, ok := stripTypeArgsStrict(s.Name)
		if !ok {
			stripped = s.Name
		}
		steps[i] = CallStep{Name: stripped, Package: s.Package}
	}
	depPath, ok := stripTypeArgsStrict(cp.DepPath)
	if !ok {
		depPath = cp.DepPath
	}
	return callPathSignature(depPath, steps)
}

// stripTypeArgsStrict removes top-level bracketed generic type argument lists using lexical
// scanning that respects nested brackets, Go string/raw-string/rune literals, and comments.
// Returns ("", false) on any unmatched bracket, empty "[]", or unterminated literal/comment.
func stripTypeArgsStrict(s string) (string, bool) {
	if !strings.ContainsAny(s, "[]\"`'/") {
		return s, true
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		switch s[i] {
		case '[':
			end, ok := scanBalancedBracket(s, i)
			if !ok {
				return "", false
			}
			if strings.TrimSpace(s[i+1:end-1]) == "" {
				return "", false
			}
			i = end
		case ']':
			return "", false
		case '"', '`', '\'':
			end, ok := scanLiteral(s, i)
			if !ok {
				return "", false
			}
			b.WriteString(s[i:end])
			i = end
		case '/':
			if i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '*') {
				end, ok := scanComment(s, i)
				if !ok {
					return "", false
				}
				b.WriteString(s[i:end])
				i = end
				continue
			}
			b.WriteByte(s[i])
			i++
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), true
}

func scanBalancedBracket(s string, start int) (int, bool) {
	depth := 1
	i := start + 1
	for i < len(s) && depth > 0 {
		switch s[i] {
		case '[':
			depth++
			i++
		case ']':
			depth--
			i++
		case '"', '`', '\'':
			end, ok := scanLiteral(s, i)
			if !ok {
				return 0, false
			}
			i = end
		case '/':
			if i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '*') {
				end, ok := scanComment(s, i)
				if !ok {
					return 0, false
				}
				i = end
				continue
			}
			i++
		default:
			i++
		}
	}
	if depth != 0 {
		return 0, false
	}
	return i, true
}

func scanLiteral(s string, start int) (int, bool) {
	quote := s[start]
	if quote == '`' {
		end := strings.IndexByte(s[start+1:], '`')
		if end < 0 {
			return 0, false
		}
		return start + 1 + end + 1, true
	}
	i := start + 1
	for i < len(s) {
		c := s[i]
		if c == '\n' {
			return 0, false
		}
		if c == '\\' {
			if i+1 >= len(s) {
				return 0, false
			}
			i += 2
			continue
		}
		if c == quote {
			return i + 1, true
		}
		i++
	}
	return 0, false
}

func scanComment(s string, start int) (int, bool) {
	if s[start+1] == '/' {
		nl := strings.IndexByte(s[start+2:], '\n')
		if nl < 0 {
			return len(s), true
		}
		return start + 2 + nl + 1, true
	}
	end := strings.Index(s[start+2:], "*/")
	if end < 0 {
		return 0, false
	}
	return start + 2 + end + 2, true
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
