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
		if _, exists := base.Grants[key]; exists {
			continue
		}
		sev := resolveSeverity(resolver, key.Capability)
		if sev == SeverityIgnore {
			report.IgnoredAdded++
			continue
		}
		change := newCapabilityChange(key, grant, sev, base.Modules, head.Modules)
		change.NewFunctions = diffFunctions(grant.Functions, base.Grants[key].Functions)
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
	paths := make([]capslock.CallPath, len(grant.CallPaths))
	for i, p := range grant.CallPaths {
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

func diffFunctions(headFuncs, baseFuncs []string) []string {
	if len(headFuncs) == 0 {
		return nil
	}
	baseSet := make(map[string]struct{}, len(baseFuncs))
	for _, fn := range baseFuncs {
		if fn != "" {
			baseSet[fn] = struct{}{}
		}
	}
	diffSet := make(map[string]struct{}, len(headFuncs))
	for _, fn := range headFuncs {
		if fn == "" {
			continue
		}
		if _, exists := baseSet[fn]; !exists {
			diffSet[fn] = struct{}{}
		}
	}
	if len(diffSet) == 0 {
		return nil
	}
	out := make([]string, 0, len(diffSet))
	for fn := range diffSet {
		out = append(out, fn)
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
