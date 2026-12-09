package review

import (
	"cmp"
	"slices"
	"strings"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

// Analyze compares base and head capability snapshots using resolver and returns a sorted Report.
func Analyze(base, head capslock.Snapshot, resolver SeverityResolver) Report {
	report := Report{
		CountsBySeverity: map[Severity]int{
			SeverityHigh:   0,
			SeverityMedium: 0,
			SeverityLow:    0,
		},
	}

	for key, grant := range head.Grants {
		if baseGrant, exists := base.Grants[key]; exists {
			newVia := diffStrings(grant.ViaPackages, baseGrant.ViaPackages)
			newPaths, typeArgOnly := splitTypeArgOnlyPaths(
				diffCallPaths(grant.CallPaths, baseGrant.CallPaths),
				baseGrant.CallPaths,
			)
			if len(newVia) == 0 && len(newPaths) == 0 && len(typeArgOnly) == 0 {
				continue
			}
			sev := resolveSeverity(resolver, key.Capability)
			if sev == SeverityIgnore {
				report.IgnoredNewPaths++
				continue
			}
			if len(newVia) > 0 || len(newPaths) > 0 {
				change := newCapabilityChange(key, grant, sev, base.Modules, head.Modules)
				change.BecameDirect = !baseGrant.Direct && grant.Direct
				change.ViaPackages = newVia
				change.NewFunctions = diffStrings(grant.Functions, baseGrant.Functions)
				change.CallPaths = cloneCallPaths(newPaths)
				report.NewPaths = append(report.NewPaths, change)
			}
			if len(typeArgOnly) > 0 {
				change := newCapabilityChange(key, grant, sev, base.Modules, head.Modules)
				change.ViaPackages = nil
				change.NewFunctions = diffStrings(grant.Functions, baseGrant.Functions)
				change.CallPaths = cloneCallPaths(typeArgOnly)
				report.TypeArgOnlyPaths = append(report.TypeArgOnlyPaths, change)
			}
			continue
		}
		sev := resolveSeverity(resolver, key.Capability)
		if sev == SeverityIgnore {
			report.IgnoredAdded++
			continue
		}
		change := newCapabilityChange(key, grant, sev, base.Modules, head.Modules)
		change.NewFunctions = diffStrings(grant.Functions, nil)
		report.Added = append(report.Added, change)
		report.CountsBySeverity[sev]++
	}

	for key, grant := range base.Grants {
		if _, exists := head.Grants[key]; exists {
			continue
		}
		sev := resolveSeverity(resolver, key.Capability)
		if sev == SeverityIgnore {
			report.IgnoredRemoved++
			continue
		}
		report.Removed = append(report.Removed, newCapabilityChange(key, grant, sev, base.Modules, head.Modules))
	}

	if len(report.Added) == 0 {
		report.Verdict = VerdictSafe
	} else {
		report.Verdict = VerdictReviewRequired
	}

	sortChanges(report.Added)
	sortChanges(report.NewPaths)
	sortChanges(report.TypeArgOnlyPaths)
	sortChanges(report.Removed)
	report.ModuleDiffs = diffModules(base.Modules, head.Modules)

	return report
}

func resolveSeverity(resolver SeverityResolver, cap capslock.CapabilityName) Severity {
	if resolver == nil {
		return SeverityMedium
	}
	return resolver.SeverityFor(cap)
}

func newCapabilityChange(
	key capslock.GrantKey,
	grant capslock.Grant,
	sev Severity,
	baseMods, headMods map[string]string,
) CapabilityChange {
	via := slices.Clone(grant.ViaPackages)
	paths := cloneCallPaths(grant.CallPaths)
	modPath, modBaseVer, modHeadVer := resolveModule(key.PackageDir, baseMods, headMods)
	return CapabilityChange{
		PackageDir:        key.PackageDir,
		PackageName:       grant.PackageName,
		ModulePath:        modPath,
		ModuleBaseVersion: modBaseVer,
		ModuleHeadVersion: modHeadVer,
		Capability:        key.Capability,
		Severity:          sev,
		Direct:            grant.Direct,
		Transitive:        grant.Transitive,
		ViaPackages:       via,
		CallPaths:         paths,
	}
}

func resolveModule(pkgDir string, baseMods, headMods map[string]string) (string, string, string) {
	bestMod := ""
	consider := func(mods map[string]string) {
		for modPath := range mods {
			if modPath == "" {
				continue
			}
			if pkgDir == modPath || strings.HasPrefix(pkgDir, modPath+"/") {
				if len(modPath) > len(bestMod) {
					bestMod = modPath
				}
			}
		}
	}
	consider(baseMods)
	consider(headMods)
	if bestMod == "" {
		return "", "", ""
	}
	return bestMod, baseMods[bestMod], headMods[bestMod]
}

func cloneCallPaths(src []capslock.CallPath) []capslock.CallPath {
	if len(src) == 0 {
		return nil
	}
	paths := make([]capslock.CallPath, len(src))
	for i, p := range src {
		steps := make([]capslock.CallStep, len(p.Steps))
		for j, s := range p.Steps {
			var siteCopy *capslock.Site
			if s.Site != nil {
				sc := *s.Site
				siteCopy = &sc
			}
			steps[j] = capslock.CallStep{
				Name:    s.Name,
				Package: s.Package,
				Site:    siteCopy,
			}
		}
		paths[i] = capslock.CallPath{
			DepPath: p.DepPath,
			Steps:   steps,
		}
	}
	return paths
}

func diffCallPaths(headPaths, basePaths []capslock.CallPath) []capslock.CallPath {
	if len(headPaths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(basePaths))
	for _, cp := range basePaths {
		seen[capslock.CallPathSignature(cp)] = struct{}{}
	}
	var out []capslock.CallPath
	for _, cp := range headPaths {
		sig := capslock.CallPathSignature(cp)
		if _, exists := seen[sig]; exists {
			continue
		}
		seen[sig] = struct{}{}
		out = append(out, cp)
	}
	return out
}

// splitTypeArgOnlyPaths separates newPaths into paths that are genuinely new and paths that
// match a base path once generic type argument lists are removed.
func splitTypeArgOnlyPaths(newPaths, basePaths []capslock.CallPath) (genuine, typeArgOnly []capslock.CallPath) {
	if len(newPaths) == 0 {
		return nil, nil
	}
	baseShapes := make(map[string]struct{}, len(basePaths))
	for _, cp := range basePaths {
		baseShapes[capslock.CallPathSignatureIgnoringTypeArgs(cp)] = struct{}{}
	}
	for _, cp := range newPaths {
		if _, ok := baseShapes[capslock.CallPathSignatureIgnoringTypeArgs(cp)]; ok {
			typeArgOnly = append(typeArgOnly, cp)
			continue
		}
		genuine = append(genuine, cp)
	}
	return genuine, typeArgOnly
}

func diffStrings(headItems, baseItems []string) []string {
	if len(headItems) == 0 {
		return nil
	}
	baseSet := make(map[string]struct{}, len(baseItems))
	for _, item := range baseItems {
		if item != "" {
			baseSet[item] = struct{}{}
		}
	}
	diffSet := make(map[string]struct{}, len(headItems))
	for _, item := range headItems {
		if item == "" {
			continue
		}
		if _, exists := baseSet[item]; !exists {
			diffSet[item] = struct{}{}
		}
	}
	if len(diffSet) == 0 {
		return nil
	}
	out := make([]string, 0, len(diffSet))
	for item := range diffSet {
		out = append(out, item)
	}
	slices.Sort(out)
	return out
}

func sortChanges(changes []CapabilityChange) {
	slices.SortFunc(changes, func(a, b CapabilityChange) int {
		if c := cmp.Compare(b.Severity, a.Severity); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Capability, b.Capability); c != 0 {
			return c
		}
		return cmp.Compare(a.PackageDir, b.PackageDir)
	})
}

func diffModules(baseMods, headMods map[string]string) []ModuleDiff {
	var diffs []ModuleDiff
	for mod, headVer := range headMods {
		baseVer, ok := baseMods[mod]
		if !ok {
			diffs = append(diffs, ModuleDiff{
				Path:        mod,
				Kind:        ModuleAdded,
				HeadVersion: headVer,
			})
			continue
		}
		if baseVer != headVer {
			diffs = append(diffs, ModuleDiff{
				Path:        mod,
				Kind:        ModuleUpdated,
				BaseVersion: baseVer,
				HeadVersion: headVer,
			})
		}
	}
	for mod, baseVer := range baseMods {
		if _, ok := headMods[mod]; !ok {
			diffs = append(diffs, ModuleDiff{
				Path:        mod,
				Kind:        ModuleRemoved,
				BaseVersion: baseVer,
			})
		}
	}
	slices.SortFunc(diffs, func(a, b ModuleDiff) int {
		return cmp.Compare(a.Path, b.Path)
	})
	return diffs
}

type replaceKey struct {
	oldPath    string
	oldVersion string
}

type replaceTarget struct {
	newPath    string
	newVersion string
}

// DiffModuleReplaces compares base and head go.mod replace directives and returns sorted diffs.
func DiffModuleReplaces(baseReplaces, headReplaces []ModuleReplace) []ModuleReplaceDiff {
	baseMap := indexModuleReplaces(baseReplaces)
	headMap := indexModuleReplaces(headReplaces)

	var diffs []ModuleReplaceDiff
	for key, headTarget := range headMap {
		baseTarget, ok := baseMap[key]
		if !ok {
			diffs = append(diffs, ModuleReplaceDiff{
				OldPath:        key.oldPath,
				OldVersion:     key.oldVersion,
				Kind:           ModuleReplaceAdded,
				HeadNewPath:    headTarget.newPath,
				HeadNewVersion: headTarget.newVersion,
			})
			continue
		}
		if baseTarget != headTarget {
			diffs = append(diffs, ModuleReplaceDiff{
				OldPath:        key.oldPath,
				OldVersion:     key.oldVersion,
				Kind:           ModuleReplaceChanged,
				BaseNewPath:    baseTarget.newPath,
				BaseNewVersion: baseTarget.newVersion,
				HeadNewPath:    headTarget.newPath,
				HeadNewVersion: headTarget.newVersion,
			})
		}
	}
	for key, baseTarget := range baseMap {
		if _, ok := headMap[key]; !ok {
			diffs = append(diffs, ModuleReplaceDiff{
				OldPath:        key.oldPath,
				OldVersion:     key.oldVersion,
				Kind:           ModuleReplaceRemoved,
				BaseNewPath:    baseTarget.newPath,
				BaseNewVersion: baseTarget.newVersion,
			})
		}
	}

	slices.SortFunc(diffs, func(a, b ModuleReplaceDiff) int {
		if c := cmp.Compare(a.OldPath, b.OldPath); c != 0 {
			return c
		}
		return cmp.Compare(a.OldVersion, b.OldVersion)
	})
	return diffs
}

func indexModuleReplaces(replaces []ModuleReplace) map[replaceKey]replaceTarget {
	out := make(map[replaceKey]replaceTarget, len(replaces))
	for _, r := range replaces {
		if r.OldPath == "" {
			continue
		}
		out[replaceKey{oldPath: r.OldPath, oldVersion: r.OldVersion}] = replaceTarget{
			newPath:    r.NewPath,
			newVersion: r.NewVersion,
		}
	}
	return out
}
