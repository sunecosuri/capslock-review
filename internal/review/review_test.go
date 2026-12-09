package review_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/config"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func loadFixture(t *testing.T, name string) capslock.Snapshot {
	t.Helper()
	snap, err := capslock.ParseFile(filepath.Join("..", "..", "testdata", name))
	if err != nil {
		t.Fatalf("ParseFile(%s) error: %v", name, err)
	}
	return snap
}

// Case 1: No capability diff produces an LGTM-style safe summary.
func TestCase1NoCapabilityDiffProducesSafeSummary(t *testing.T) {
	cases := []string{"base.json", "pure.json"}
	cfg := config.Default()

	for _, fixture := range cases {
		t.Run(fixture, func(t *testing.T) {
			snap := loadFixture(t, fixture)
			report := review.Analyze(snap, snap, cfg)

			if report.Verdict != review.VerdictSafe {
				t.Fatalf("Verdict = %v, want VerdictSafe", report.Verdict)
			}
			if len(report.Added) != 0 || len(report.Removed) != 0 {
				t.Fatalf("expected no diffs, got added=%d removed=%d", len(report.Added), len(report.Removed))
			}

			md := review.RenderMarkdown(report)
			for _, want := range []string{"## ✅ No new capabilities", "LGTM"} {
				if !strings.Contains(md, want) {
					t.Errorf("markdown missing %q:\n%s", want, md)
				}
			}
			for _, unwanted := range []string{"⚠️ New capabilities detected", "### Added capabilities", "### Removed capabilities"} {
				if strings.Contains(md, unwanted) {
					t.Errorf("markdown unexpectedly contained %q:\n%s", unwanted, md)
				}
			}
		})
	}
}

// Case 2: Removals only also produces an LGTM-style safe summary.
func TestCase2RemovalsOnlyProducesSafeSummary(t *testing.T) {
	base := loadFixture(t, "base.json")
	reduced := loadFixture(t, "reduced.json")
	cfg := config.Default()

	report := review.Analyze(base, reduced, cfg)
	if report.Verdict != review.VerdictSafe {
		t.Fatalf("Verdict = %v, want VerdictSafe", report.Verdict)
	}
	if len(report.Added) != 0 {
		t.Fatalf("Added len = %d, want 0", len(report.Added))
	}
	if len(report.Removed) != 2 {
		t.Fatalf("Removed len = %d, want 2", len(report.Removed))
	}
	if report.Removed[0].Capability != "NETWORK" || report.Removed[0].Severity != review.SeverityHigh {
		t.Errorf("Removed[0] = (%s, %v), want (NETWORK, high)", report.Removed[0].Capability, report.Removed[0].Severity)
	}
	if report.Removed[1].Capability != "UNANALYZED" || report.Removed[1].Severity != review.SeverityLow {
		t.Errorf("Removed[1] = (%s, %v), want (UNANALYZED, low)", report.Removed[1].Capability, report.Removed[1].Severity)
	}

	md := review.RenderMarkdown(report)
	for _, want := range []string{
		"## ✅ No new capabilities",
		"LGTM",
		"**2** capability grant(s) were removed",
		"### Removed capabilities",
		"`NETWORK`",
		"`UNANALYZED`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "### Added capabilities") {
		t.Errorf("markdown should not contain Added capabilities table:\n%s", md)
	}
}

// Case 3: Newly added dangerous capabilities are warned, sorted high-first, and highlighted.
func TestCase3NewDangerousCapabilitiesWarnedAndHighlighted(t *testing.T) {
	base := loadFixture(t, "base.json")
	head := loadFixture(t, "head.json")
	cfg := config.Default()

	report := review.Analyze(base, head, cfg)
	if report.Verdict != review.VerdictReviewRequired {
		t.Fatalf("Verdict = %v, want VerdictReviewRequired", report.Verdict)
	}
	if len(report.Added) != 3 {
		t.Fatalf("Added len = %d, want 3", len(report.Added))
	}
	if report.CountsBySeverity[review.SeverityHigh] != 2 || report.CountsBySeverity[review.SeverityMedium] != 1 {
		t.Errorf("CountsBySeverity = %+v, want high=2 medium=1", report.CountsBySeverity)
	}

	// Verify high-severity items are sorted first, then alphabetically by capability.
	wantOrder := []struct {
		cap capslock.CapabilityName
		sev review.Severity
	}{
		{"EXEC", review.SeverityHigh},
		{"UNSAFE_POINTER", review.SeverityHigh},
		{"MODIFY_SYSTEM_STATE/ENV", review.SeverityMedium},
	}
	for i, w := range wantOrder {
		if report.Added[i].Capability != w.cap || report.Added[i].Severity != w.sev {
			t.Errorf("Added[%d] = (%s, %v), want (%s, %v)", i, report.Added[i].Capability, report.Added[i].Severity, w.cap, w.sev)
		}
	}

	if len(report.ModuleDiffs) != 1 || report.ModuleDiffs[0].Kind != review.ModuleUpdated || report.ModuleDiffs[0].Path != "example.com/extdep" {
		t.Errorf("ModuleDiffs = %+v, want 1 updated module example.com/extdep", report.ModuleDiffs)
	}

	md := review.RenderMarkdown(report)
	for _, want := range []string{
		"## ⚠️ New capabilities detected",
		"**3** new capability grant(s) (2 high, 1 medium, 0 low)",
		"### Module changes",
		"`example.com/extdep`: `v1.0.0` -> `v1.1.0`",
		"### Added capabilities",
		"🔴 **HIGH**",
		"**`EXEC`**",
		"**`UNSAFE_POINTER`**",
		"`MODIFY_SYSTEM_STATE/ENV`",
		"### Call path details",
		"<details>",
		"</details>",
		"os/exec.Command",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}

	// Verify high-risk rows appear before medium-risk rows in the rendered table.
	execIdx := strings.Index(md, "**`EXEC`**")
	envIdx := strings.Index(md, "`MODIFY_SYSTEM_STATE/ENV`")
	if execIdx < 0 || envIdx < 0 || execIdx > envIdx {
		t.Errorf("expected EXEC row before MODIFY_SYSTEM_STATE/ENV row (execIdx=%d, envIdx=%d)", execIdx, envIdx)
	}
}

// Case 4: .capslock-review.yaml overrides of warning and ignore targets affect verdict and output.
func TestCase4ConfigOverridesAffectVerdictAndOutput(t *testing.T) {
	base := loadFixture(t, "base.json")
	head := loadFixture(t, "head.json")

	t.Run("promote subcapability and ignore others", func(t *testing.T) {
		cfg, err := config.ParseBytes([]byte(`
version: 1
capabilities:
  EXEC: ignore
  CAPABILITY_UNSAFE_POINTER: ignore
  MODIFY_SYSTEM_STATE/ENV: high
`))
		if err != nil {
			t.Fatalf("config.ParseBytes error: %v", err)
		}

		report := review.Analyze(base, head, cfg)
		if report.Verdict != review.VerdictReviewRequired {
			t.Fatalf("Verdict = %v, want VerdictReviewRequired", report.Verdict)
		}
		if report.IgnoredAdded != 2 {
			t.Errorf("IgnoredAdded = %d, want 2", report.IgnoredAdded)
		}
		if len(report.Added) != 1 || report.Added[0].Capability != "MODIFY_SYSTEM_STATE/ENV" || report.Added[0].Severity != review.SeverityHigh {
			t.Fatalf("Added = %+v, want only MODIFY_SYSTEM_STATE/ENV at high", report.Added)
		}

		md := review.RenderMarkdown(report)
		for _, want := range []string{
			"## ⚠️ New capabilities detected",
			"Ignored by configuration: 2 added, 0 removed.",
			"**`MODIFY_SYSTEM_STATE/ENV`**",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		}
		for _, omitted := range []string{"`EXEC`", "`UNSAFE_POINTER`"} {
			if strings.Contains(md, omitted) {
				t.Errorf("markdown should omit ignored capability %s:\n%s", omitted, md)
			}
		}
	})

	t.Run("ignoring all added capabilities flips verdict to safe", func(t *testing.T) {
		cfg, err := config.ParseBytes([]byte(`
capabilities:
  EXEC: ignore
  UNSAFE_POINTER: ignore
  MODIFY_SYSTEM_STATE: ignore
`))
		if err != nil {
			t.Fatalf("config.ParseBytes error: %v", err)
		}

		report := review.Analyze(base, head, cfg)
		if report.Verdict != review.VerdictSafe {
			t.Fatalf("Verdict = %v, want VerdictSafe", report.Verdict)
		}
		if len(report.Added) != 0 || report.IgnoredAdded != 3 {
			t.Fatalf("Added=%d IgnoredAdded=%d, want 0 and 3", len(report.Added), report.IgnoredAdded)
		}

		md := review.RenderMarkdown(report)
		if !strings.Contains(md, "## ✅ No new capabilities") {
			t.Errorf("expected safe verdict header in markdown:\n%s", md)
		}
		if !strings.Contains(md, "Ignored by configuration: 3 added, 0 removed.") {
			t.Errorf("expected ignored count in markdown:\n%s", md)
		}
	})
}

// Case 5: Oversized reports truncate safely within GitHub's PR comment limit without corrupting Markdown.
func TestCase5OversizedReportTruncatesSafely(t *testing.T) {
	base := loadFixture(t, "pure.json")
	head := capslock.Snapshot{
		Grants: make(map[capslock.GrantKey]capslock.Grant),
	}

	// Generate enough grants and multi-byte UTF-8 call paths to blow past 65,536 chars if untruncated.
	for i := 0; i < 400; i++ {
		pkgDir := fmt.Sprintf("example.com/megamodule/pkg%03d/日本語パッケージ", i)
		key := capslock.GrantKey{
			PackageDir: pkgDir,
			Capability: "EXEC",
		}
		head.Grants[key] = capslock.Grant{
			PackageName: fmt.Sprintf("pkg%03d", i),
			Transitive:  true,
			ViaPackages: []string{"example.com/vendor/runner"},
			CallPaths: []capslock.CallPath{
				{
					Steps: []capslock.CallStep{
						{Name: pkgDir + ".Entrypoint", Package: pkgDir},
						{
							Name:    "example.com/vendor/runner.ExecuteCommandWithVeryLongDescriptiveNameForTesting",
							Package: "example.com/vendor/runner",
							Site:    &capslock.Site{Filename: "runner.go", Line: int64(i + 10), Column: 5},
						},
						{
							Name:    "os/exec.Command",
							Package: "os/exec",
							Site:    &capslock.Site{Filename: "exec.go", Line: 42, Column: 12},
						},
					},
				},
			},
		}
	}

	report := review.Analyze(base, head, config.Default())
	md := review.RenderMarkdown(report)

	runeCount := utf8.RuneCountInString(md)
	if runeCount > review.MaxCommentRunes {
		t.Fatalf("rendered report has %d runes, exceeds MaxCommentRunes (%d)", runeCount, review.MaxCommentRunes)
	}
	if runeCount >= 65536 {
		t.Fatalf("rendered report has %d runes, exceeds GitHub 65536 limit", runeCount)
	}
	if !utf8.ValidString(md) {
		t.Fatal("rendered report contains invalid UTF-8")
	}
	if !strings.Contains(md, "Report truncated") {
		t.Error("expected truncation notice in oversized report")
	}
	if !strings.Contains(md, "## ⚠️ New capabilities detected") {
		t.Error("expected summary header to be preserved")
	}

	openDetails := strings.Count(md, "<details>")
	closeDetails := strings.Count(md, "</details>")
	if openDetails != closeDetails {
		t.Errorf("unbalanced <details> tags: open=%d close=%d", openDetails, closeDetails)
	}

	// Every Markdown table line must be complete (start and end with '|').
	for lineNum, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "|") && !strings.HasSuffix(line, "|") {
			t.Errorf("line %d has truncated table row: %q", lineNum+1, line)
		}
	}
}

func TestOversizedSingleDetailBlockTruncatesCleanly(t *testing.T) {
	base := loadFixture(t, "pure.json")
	var paths []capslock.CallPath
	for i := 0; i < 1500; i++ {
		paths = append(paths, capslock.CallPath{
			Steps: []capslock.CallStep{
				{Name: fmt.Sprintf("example.com/app.CallSite%04d", i), Package: "example.com/app"},
				{Name: "os/exec.Command", Package: "os/exec", Site: &capslock.Site{Filename: "cmd.go", Line: int64(i + 1), Column: 3}},
			},
		})
	}
	head := capslock.Snapshot{
		Grants: map[capslock.GrantKey]capslock.Grant{
			{PackageDir: "example.com/app", Capability: "EXEC"}: {
				PackageName: "app",
				Direct:      true,
				CallPaths:   paths,
			},
		},
	}

	md := review.RenderMarkdown(review.Analyze(base, head, config.Default()))
	if got := utf8.RuneCountInString(md); got > review.MaxCommentRunes {
		t.Fatalf("rune count %d exceeds %d", got, review.MaxCommentRunes)
	}
	if gotOpen, gotClose := strings.Count(md, "<details>"), strings.Count(md, "</details>"); gotOpen != gotClose {
		t.Fatalf("unbalanced details tags: open=%d close=%d", gotOpen, gotClose)
	}
	if !strings.Contains(md, "Report truncated") {
		t.Fatal("expected truncation notice")
	}
}

func TestNewPathsToExistingCapabilities(t *testing.T) {
	t.Run("line shift only does not trigger new paths", func(t *testing.T) {
		base := capslock.Snapshot{
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Transitive:  true,
					ViaPackages: []string{"example.com/depA"},
					Functions:   []string{"example.com/cmd/app.main"},
					CallPaths: []capslock.CallPath{
						{
							DepPath: "example.com/cmd/app.main example.com/depA.Run os/exec.Command",
							Steps: []capslock.CallStep{
								{Name: "example.com/cmd/app.main", Package: "example.com/cmd/app"},
								{Name: "example.com/depA.Run", Package: "example.com/depA", Site: &capslock.Site{Filename: "main.go", Line: 10, Column: 2}},
								{Name: "os/exec.Command", Package: "os/exec", Site: &capslock.Site{Filename: "dep.go", Line: 5, Column: 4}},
							},
						},
					},
				},
			},
		}
		head := capslock.Snapshot{
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Transitive:  true,
					ViaPackages: []string{"example.com/depA"},
					Functions:   []string{"example.com/cmd/app.main"},
					CallPaths: []capslock.CallPath{
						{
							DepPath: "example.com/cmd/app.main example.com/depA.Run os/exec.Command",
							Steps: []capslock.CallStep{
								{Name: "example.com/cmd/app.main", Package: "example.com/cmd/app"},
								{Name: "example.com/depA.Run", Package: "example.com/depA", Site: &capslock.Site{Filename: "main.go", Line: 42, Column: 9}},
								{Name: "os/exec.Command", Package: "os/exec", Site: &capslock.Site{Filename: "dep.go", Line: 99, Column: 1}},
							},
						},
					},
				},
			},
		}

		report := review.Analyze(base, head, config.Default())
		if len(report.NewPaths) != 0 {
			t.Fatalf("expected 0 NewPaths on line shift only, got %+v", report.NewPaths)
		}
		if report.Verdict != review.VerdictSafe {
			t.Errorf("Verdict = %v, want VerdictSafe", report.Verdict)
		}
	})

	t.Run("new paths only keeps safe verdict, drops LGTM, separates counts, and tracks became direct", func(t *testing.T) {
		base := capslock.Snapshot{
			Modules: map[string]string{"example.com/depB": "v1.0.0"},
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Transitive:  true,
					ViaPackages: []string{"example.com/depA"},
					Functions:   []string{"example.com/cmd/app.main"},
					CallPaths: []capslock.CallPath{
						{
							DepPath: "example.com/cmd/app.main example.com/depA.Run os/exec.Command",
							Steps: []capslock.CallStep{
								{Name: "example.com/cmd/app.main", Package: "example.com/cmd/app"},
								{Name: "example.com/depA.Run", Package: "example.com/depA"},
								{Name: "os/exec.Command", Package: "os/exec"},
							},
						},
					},
				},
			},
		}
		head := capslock.Snapshot{
			Modules: map[string]string{"example.com/depB": "v1.1.0"},
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Direct:      true,
					Transitive:  true,
					ViaPackages: []string{"example.com/depA", "example.com/depB"},
					Functions:   []string{"example.com/cmd/app.helper", "example.com/cmd/app.main"},
					CallPaths: []capslock.CallPath{
						{
							DepPath: "example.com/cmd/app.main example.com/depA.Run os/exec.Command",
							Steps: []capslock.CallStep{
								{Name: "example.com/cmd/app.main", Package: "example.com/cmd/app"},
								{Name: "example.com/depA.Run", Package: "example.com/depA"},
								{Name: "os/exec.Command", Package: "os/exec"},
							},
						},
						{
							DepPath: "example.com/cmd/app.helper example.com/depB.init os/exec.Command",
							Steps: []capslock.CallStep{
								{Name: "example.com/cmd/app.helper", Package: "example.com/cmd/app"},
								{Name: "example.com/depB.init", Package: "example.com/depB"},
								{Name: "os/exec.Command", Package: "os/exec"},
							},
						},
					},
				},
			},
		}

		report := review.Analyze(base, head, config.Default())
		if report.Verdict != review.VerdictSafe {
			t.Fatalf("Verdict = %v, want VerdictSafe", report.Verdict)
		}
		if len(report.Added) != 0 {
			t.Fatalf("Added len = %d, want 0", len(report.Added))
		}
		if report.CountsBySeverity[review.SeverityHigh] != 0 {
			t.Errorf("CountsBySeverity[High] = %d, want 0 (must stay separate from Added)", report.CountsBySeverity[review.SeverityHigh])
		}
		if len(report.NewPaths) != 1 {
			t.Fatalf("NewPaths len = %d, want 1", len(report.NewPaths))
		}
		np := report.NewPaths[0]
		if np.Severity != review.SeverityHigh || !np.BecameDirect {
			t.Errorf("NewPaths[0] = %+v, want SeverityHigh and BecameDirect=true", np)
		}
		if len(np.ViaPackages) != 1 || np.ViaPackages[0] != "example.com/depB" {
			t.Errorf("ViaPackages = %v, want [example.com/depB]", np.ViaPackages)
		}
		if len(np.NewFunctions) != 1 || np.NewFunctions[0] != "example.com/cmd/app.helper" {
			t.Errorf("NewFunctions = %v, want [example.com/cmd/app.helper]", np.NewFunctions)
		}
		if len(np.CallPaths) != 1 || !strings.Contains(np.CallPaths[0].DepPath, "depB.init") {
			t.Errorf("CallPaths = %+v, want only new depB path", np.CallPaths)
		}

		md := review.RenderMarkdown(report)
		for _, want := range []string{
			"## ✅ No new capabilities",
			"**1** new path(s) to existing capability grant(s) were detected (review recommended)",
			"### New paths to existing capabilities",
			"direct, transitive (was transitive)",
			"`example.com/depB`",
			"### Call path details",
			"(HIGH, new path, 1 call path(s))",
			"example.com/depB.init",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		}
		if strings.Contains(md, "LGTM") {
			t.Errorf("markdown with NewPaths must not contain LGTM:\n%s", md)
		}
	})

	t.Run("ignore severity suppresses new paths and counts IgnoredNewPaths", func(t *testing.T) {
		cfg, err := config.ParseBytes([]byte("capabilities:\n  EXEC: ignore\n"))
		if err != nil {
			t.Fatal(err)
		}
		base := capslock.Snapshot{
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					Transitive:  true,
					ViaPackages: []string{"example.com/depA"},
				},
			},
		}
		head := capslock.Snapshot{
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					Transitive:  true,
					ViaPackages: []string{"example.com/depA", "example.com/depB"},
				},
			},
		}
		report := review.Analyze(base, head, cfg)
		if len(report.NewPaths) != 0 || report.IgnoredNewPaths != 1 {
			t.Fatalf("NewPaths=%d IgnoredNewPaths=%d, want 0 and 1", len(report.NewPaths), report.IgnoredNewPaths)
		}
		md := review.RenderMarkdown(report)
		if !strings.Contains(md, "LGTM") || !strings.Contains(md, "Ignored by configuration: 0 added, 0 removed, 1 new path(s).") {
			t.Errorf("unexpected markdown when all new paths ignored:\n%s", md)
		}
	})

	t.Run("oversized new paths report stays within MaxCommentRunes with valid details", func(t *testing.T) {
		base := capslock.Snapshot{Grants: map[capslock.GrantKey]capslock.Grant{}}
		head := capslock.Snapshot{Grants: map[capslock.GrantKey]capslock.Grant{}}
		for i := 0; i < 400; i++ {
			pkgDir := fmt.Sprintf("example.com/megamodule/pkg%03d/日本語パッケージ", i)
			key := capslock.GrantKey{PackageDir: pkgDir, Capability: "EXEC"}
			base.Grants[key] = capslock.Grant{
				PackageName: fmt.Sprintf("pkg%03d", i),
				Transitive:  true,
				ViaPackages: []string{"example.com/vendor/old"},
				CallPaths: []capslock.CallPath{{
					DepPath: pkgDir + ".Old example.com/vendor/old.Run os/exec.Command",
					Steps:   []capslock.CallStep{{Name: pkgDir + ".Old", Package: pkgDir}, {Name: "os/exec.Command", Package: "os/exec"}},
				}},
			}
			head.Grants[key] = capslock.Grant{
				PackageName: fmt.Sprintf("pkg%03d", i),
				Transitive:  true,
				ViaPackages: []string{"example.com/vendor/old", "example.com/vendor/new"},
				CallPaths: []capslock.CallPath{
					base.Grants[key].CallPaths[0],
					{
						DepPath: pkgDir + ".New example.com/vendor/new.Exec os/exec.Command",
						Steps: []capslock.CallStep{
							{Name: pkgDir + ".New", Package: pkgDir},
							{Name: "example.com/vendor/new.Exec", Package: "example.com/vendor/new", Site: &capslock.Site{Filename: "new.go", Line: 12, Column: 3}},
							{Name: "os/exec.Command", Package: "os/exec"},
						},
					},
				},
			}
		}

		report := review.Analyze(base, head, config.Default())
		md, err := review.RenderMarkdownWithEvidence(report)
		if err != nil {
			t.Fatalf("RenderMarkdownWithEvidence error: %v", err)
		}
		if got := utf8.RuneCountInString(md); got > review.MaxCommentRunes {
			t.Fatalf("rune count %d exceeds MaxCommentRunes (%d)", got, review.MaxCommentRunes)
		}
		if open, close := strings.Count(md, "<details>"), strings.Count(md, "</details>"); open != close {
			t.Fatalf("unbalanced details tags: open=%d close=%d", open, close)
		}
		if !utf8.ValidString(md) {
			t.Fatal("invalid UTF-8")
		}
	})
}

func TestDiffModuleReplacesAndRendering(t *testing.T) {
	base := []review.ModuleReplace{
		{OldPath: "example.com/unchanged", NewPath: "./same"},
		{OldPath: "example.com/removed", OldVersion: "v1.0.0", NewPath: "./gone"},
		{OldPath: "example.com/p2p", NewPath: "./old"},
		{OldPath: "example.com/v2v", OldVersion: "v1.0.0", NewPath: "example.com/fork", NewVersion: "v1.0.1"},
		{OldPath: "example.com/v2p", NewPath: "example.com/fork", NewVersion: "v1.2.0"},
	}
	head := []review.ModuleReplace{
		{OldPath: "example.com/unchanged", NewPath: "./same"},
		{OldPath: "example.com/added", NewPath: "./local-path"},
		{OldPath: "example.com/p2p", NewPath: "./new"},
		{OldPath: "example.com/v2v", OldVersion: "v1.0.0", NewPath: "example.com/fork", NewVersion: "v1.0.2"},
		{OldPath: "example.com/v2p", NewPath: "../local-v2p"},
	}

	diffs := review.DiffModuleReplaces(base, head)
	if len(diffs) != 5 {
		t.Fatalf("DiffModuleReplaces len = %d, want 5: %+v", len(diffs), diffs)
	}

	// Verify Module changes section still renders when ModuleDiffs is empty (module versions unchanged).
	snap := loadFixture(t, "pure.json")
	report := review.Analyze(snap, snap, config.Default())
	report.ModuleReplaces = diffs

	md := review.RenderMarkdown(report)
	for _, want := range []string{
		"### Module changes",
		"`example.com/added` (replace added): `=> ./local-path`",
		"`example.com/p2p` (replace changed): `./old` -> `./new`",
		"`example.com/removed v1.0.0` (replace removed): `=> ./gone`",
		"`example.com/v2p` (replace changed): `example.com/fork v1.2.0` -> `../local-v2p`",
		"`example.com/v2v v1.0.0` (replace changed): `example.com/fork v1.0.1` -> `example.com/fork v1.0.2`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestTypeArgOnlyPathsAreSeparatedFromNewPaths(t *testing.T) {
	key := capslock.GrantKey{PackageDir: "example.com/test/fixtures", Capability: "OPERATING_SYSTEM"}
	sortPath := func(typeArg string) capslock.CallPath {
		name := "slices.SortFunc[[]" + typeArg + ", " + typeArg + "]"
		return capslock.CallPath{
			DepPath: "example.com/test/fixtures.New io/fs.ReadDir " + name + " (*os.rootFS).ReadDir$1",
			Steps: []capslock.CallStep{
				{Name: "example.com/test/fixtures.New", Package: "example.com/test/fixtures"},
				{Name: "io/fs.ReadDir", Package: "io/fs"},
				{Name: name, Package: "slices"},
				{Name: "(*os.rootFS).ReadDir$1", Package: "os"},
			},
		}
	}
	snapshot := func(paths ...capslock.CallPath) capslock.Snapshot {
		return capslock.Snapshot{
			Grants: map[capslock.GrantKey]capslock.Grant{
				key: {PackageName: "fixtures", Transitive: true, CallPaths: paths},
			},
		}
	}

	t.Run("alias spelling only is listed separately and not counted as a new path", func(t *testing.T) {
		report := review.Analyze(snapshot(sortPath("io/fs.DirEntry")), snapshot(sortPath("os.DirEntry")), config.Default())

		if len(report.NewPaths) != 0 {
			t.Fatalf("NewPaths = %+v, want none", report.NewPaths)
		}
		if len(report.TypeArgOnlyPaths) != 1 || len(report.TypeArgOnlyPaths[0].CallPaths) != 1 {
			t.Fatalf("TypeArgOnlyPaths = %+v, want one grant with one path", report.TypeArgOnlyPaths)
		}

		md := review.RenderMarkdown(report)
		for _, want := range []string{
			"No new capabilities were added in this change",
			"differ from base only in generic type argument spelling",
			"### Paths differing only in type argument spelling",
			"type argument spelling only",
			"slices.SortFunc[[]os.DirEntry, os.DirEntry]",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q:\n%s", want, md)
			}
		}
		if strings.Contains(md, "### New paths to existing capabilities") {
			t.Errorf("markdown must not list type-argument-only paths as new paths:\n%s", md)
		}

		verdict, err := review.RenderVerdictJSON(report)
		if err != nil {
			t.Fatalf("RenderVerdictJSON error: %v", err)
		}
		if !strings.Contains(string(verdict), `"new_paths":0`) || !strings.Contains(string(verdict), `"type_arg_only_paths":1`) {
			t.Errorf("verdict JSON = %s", verdict)
		}

		evidence, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON error: %v", err)
		}
		if !strings.Contains(string(evidence), `"type_arg_only_paths": 1`) || !strings.Contains(string(evidence), `"type_arg_only_paths": [`) {
			t.Errorf("evidence JSON missing type_arg_only_paths:\n%s", evidence)
		}
	})

	t.Run("a new type from another package in type arguments stays in NewPaths", func(t *testing.T) {
		report := review.Analyze(snapshot(sortPath("io/fs.DirEntry")), snapshot(sortPath("example.com/evil.Entry")), config.Default())

		if len(report.TypeArgOnlyPaths) != 0 {
			t.Fatalf("TypeArgOnlyPaths = %+v, want none for cross-package non-stdlib type", report.TypeArgOnlyPaths)
		}
		if len(report.NewPaths) != 1 || len(report.NewPaths[0].CallPaths) != 1 {
			t.Fatalf("NewPaths = %+v, want one grant with one path", report.NewPaths)
		}
		if md := review.RenderMarkdown(report); !strings.Contains(md, "example.com/evil.Entry") {
			t.Errorf("markdown must show the type argument that changed:\n%s", md)
		}
	})

	t.Run("a path through a different function is still a new path", func(t *testing.T) {
		other := sortPath("io/fs.DirEntry")
		other.DepPath = "example.com/test/fixtures.New example.com/evil.Run os/exec.Command"
		other.Steps = []capslock.CallStep{
			{Name: "example.com/test/fixtures.New", Package: "example.com/test/fixtures"},
			{Name: "example.com/evil.Run", Package: "example.com/evil"},
			{Name: "os/exec.Command", Package: "os/exec"},
		}
		report := review.Analyze(snapshot(sortPath("io/fs.DirEntry")), snapshot(sortPath("os.DirEntry"), other), config.Default())

		if len(report.NewPaths) != 1 || len(report.NewPaths[0].CallPaths) != 1 || report.NewPaths[0].CallPaths[0].DepPath != other.DepPath {
			t.Fatalf("NewPaths = %+v, want only the genuinely new path", report.NewPaths)
		}
		if len(report.TypeArgOnlyPaths) != 1 {
			t.Fatalf("TypeArgOnlyPaths = %+v, want the alias-only path listed separately", report.TypeArgOnlyPaths)
		}
	})
}
