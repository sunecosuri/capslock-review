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
