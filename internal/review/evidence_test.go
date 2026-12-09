package review_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/config"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func TestAnalyzeModuleAssociationAndNewFunctionsSnapshot(t *testing.T) {
	base := capslock.Snapshot{
		Modules: map[string]string{
			"example.com/extdep":     "v1.0.0",
			"example.com/extdep/sub": "v0.9.0",
			"example.com/other":      "v1.2.3",
		},
		Grants: map[capslock.GrantKey]capslock.Grant{
			{PackageDir: "example.com/extdep/sub/pkg", Capability: "EXEC"}: {
				PackageName: "pkg",
				Direct:      true,
				Functions:   []string{"example.com/extdep/sub/pkg.existing"},
			},
		},
	}
	head := capslock.Snapshot{
		Modules: map[string]string{
			"example.com/extdep": "v2.0.0",
			"example.com/other":  "v1.2.3",
		},
		Grants: map[capslock.GrantKey]capslock.Grant{
			// Exact match against removed base module "example.com/extdep/sub" (longer prefix wins over "example.com/extdep").
			{PackageDir: "example.com/extdep/sub/pkg", Capability: "EXEC"}: {
				PackageName: "pkg",
				Direct:      true,
				Functions:   []string{"example.com/extdep/sub/pkg.existing"},
			},
			// Added grant under module example.com/extdep (v1.0.0 -> v2.0.0).
			{PackageDir: "example.com/extdep/sub", Capability: "NETWORK"}: {
				PackageName: "sub",
				Direct:      true,
				Functions: []string{
					"example.com/extdep/sub.dial",
					"example.com/extdep/sub.dial",
					"example.com/extdep/sub.connect",
				},
			},
		},
	}

	report := review.Analyze(base, head, config.Default())
	if len(report.Added) != 1 {
		t.Fatalf("Added len = %d, want 1", len(report.Added))
	}
	got := report.Added[0]
	// Longest prefix in union of base/head modules is "example.com/extdep/sub" (from base v0.9.0, absent in head).
	if got.ModulePath != "example.com/extdep/sub" || got.ModuleBaseVersion != "v0.9.0" || got.ModuleHeadVersion != "" {
		t.Errorf("longest prefix module = (%q, %q, %q), want (example.com/extdep/sub, v0.9.0, \"\")",
			got.ModulePath, got.ModuleBaseVersion, got.ModuleHeadVersion)
	}

	// Test standard single external module update v1.0.0 -> v2.0.0 for package example.com/extdep/sub.
	base2 := capslock.Snapshot{
		Modules: map[string]string{
			"example.com/extdep": "v1.0.0",
		},
		Grants: map[capslock.GrantKey]capslock.Grant{},
	}
	head2 := capslock.Snapshot{
		Modules: map[string]string{
			"example.com/extdep": "v2.0.0",
		},
		Grants: map[capslock.GrantKey]capslock.Grant{
			{PackageDir: "example.com/extdep/sub", Capability: "EXEC"}: {
				PackageName: "sub",
				Direct:      true,
				Functions:   []string{"example.com/extdep/sub.Run", "example.com/extdep/sub.Init"},
				CallPaths: []capslock.CallPath{
					{
						DepPath: "example.com/extdep/sub.Run os/exec.Command",
						Steps: []capslock.CallStep{
							{Name: "example.com/extdep/sub.Run", Package: "example.com/extdep/sub"},
							{Name: "os/exec.Command", Package: "os/exec"},
						},
					},
				},
			},
		},
	}

	report2 := review.Analyze(base2, head2, config.Default())
	if len(report2.Added) != 1 {
		t.Fatalf("report2.Added len = %d, want 1", len(report2.Added))
	}
	ch := report2.Added[0]
	if ch.ModulePath != "example.com/extdep" || ch.ModuleBaseVersion != "v1.0.0" || ch.ModuleHeadVersion != "v2.0.0" {
		t.Errorf("module = (%q, %q, %q), want (example.com/extdep, v1.0.0, v2.0.0)",
			ch.ModulePath, ch.ModuleBaseVersion, ch.ModuleHeadVersion)
	}
	wantFuncs := []string{"example.com/extdep/sub.Init", "example.com/extdep/sub.Run"}
	if !slices.Equal(ch.NewFunctions, wantFuncs) {
		t.Errorf("NewFunctions = %v, want %v", ch.NewFunctions, wantFuncs)
	}

	raw, err := review.RenderEvidenceJSON(report2)
	if err != nil {
		t.Fatalf("RenderEvidenceJSON error: %v", err)
	}
	var pack review.EvidencePack
	if err := json.Unmarshal(raw, &pack); err != nil {
		t.Fatalf("Unmarshal evidence error: %v", err)
	}
	if len(pack.Added) != 1 {
		t.Fatalf("evidence added len = %d, want 1", len(pack.Added))
	}
	evAdded := pack.Added[0]
	if evAdded.Module == nil || evAdded.Module.Path != "example.com/extdep" ||
		evAdded.Module.BaseVersion != "v1.0.0" || evAdded.Module.HeadVersion != "v2.0.0" {
		t.Errorf("evidence module = %+v, want example.com/extdep v1.0.0 -> v2.0.0", evAdded.Module)
	}
	if !slices.Equal(evAdded.NewFunctions, wantFuncs) {
		t.Errorf("evidence new_functions = %v, want %v", evAdded.NewFunctions, wantFuncs)
	}
}

func TestRenderEvidenceJSONFixturesAndSchemaRules(t *testing.T) {
	t.Run("base to head fixtures", func(t *testing.T) {
		base := loadFixture(t, "base.json")
		head := loadFixture(t, "head.json")
		report := review.Analyze(base, head, config.Default())

		raw, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON error: %v", err)
		}
		if !bytes.HasSuffix(raw, []byte("\n")) {
			t.Fatal("evidence JSON must end with a newline")
		}

		// Re-running produces byte-identical deterministic JSON.
		raw2, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("second RenderEvidenceJSON error: %v", err)
		}
		if !bytes.Equal(raw, raw2) {
			t.Fatal("RenderEvidenceJSON output is not deterministic")
		}

		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("Unmarshal evidence JSON error: %v", err)
		}

		var pack review.EvidencePack
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatalf("Unmarshal EvidencePack error: %v", err)
		}
		if pack.Version != 1 {
			t.Errorf("version = %d, want 1", pack.Version)
		}
		if pack.Verdict != "new_capabilities" {
			t.Errorf("verdict = %q, want new_capabilities", pack.Verdict)
		}
		if pack.Counts != (review.EvidenceCounts{Added: 3, High: 2, Medium: 1}) {
			t.Errorf("counts = %+v", pack.Counts)
		}
		if len(pack.Modules) != 1 || pack.Modules[0] != (review.EvidenceModule{
			Path:        "example.com/extdep",
			Change:      review.ModuleUpdated,
			BaseVersion: "v1.0.0",
			HeadVersion: "v1.1.0",
		}) {
			t.Errorf("modules = %+v", pack.Modules)
		}
		if len(pack.Added) != 3 {
			t.Fatalf("added len = %d, want 3", len(pack.Added))
		}
		exec := pack.Added[0]
		if exec.Capability != "EXEC" || exec.Package != "example.com/sampleapp" || exec.PackageName != "main" {
			t.Errorf("added[0] = %+v", exec)
		}
		if exec.Module != nil {
			t.Errorf("expected nil module for main module package, got %+v", exec.Module)
		}
		if !slices.Equal(exec.NewFunctions, []string{"example.com/sampleapp.main"}) {
			t.Errorf("exec.NewFunctions = %v", exec.NewFunctions)
		}
		if !slices.Equal(exec.ViaPackages, []string{"example.com/extdep"}) {
			t.Errorf("exec.ViaPackages = %v", exec.ViaPackages)
		}
		if exec.CallPathCount != 1 || exec.CallPathsTruncated {
			t.Errorf("exec call_path_count=%d truncated=%v, want 1 false", exec.CallPathCount, exec.CallPathsTruncated)
		}
		if len(exec.CallPaths) != 1 || len(exec.CallPaths[0].Steps) != 3 {
			t.Fatalf("exec call_paths = %+v", exec.CallPaths)
		}
		if exec.CallPaths[0].Steps[0].Site != nil {
			t.Errorf("step[0] site should be nil, got %+v", exec.CallPaths[0].Steps[0].Site)
		}
		if exec.CallPaths[0].Steps[1].Site == nil || exec.CallPaths[0].Steps[1].Site.Line != 25 {
			t.Errorf("step[1] site = %+v, want line 25", exec.CallPaths[0].Steps[1].Site)
		}
		// Ensure site is omitted in raw JSON when nil.
		rawAdded := doc["added"].([]any)[0].(map[string]any)
		if rawAdded["module"] != nil {
			t.Errorf("expected JSON module: null, got %v", rawAdded["module"])
		}
		firstStep := rawAdded["call_paths"].([]any)[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
		if _, hasSite := firstStep["site"]; hasSite {
			t.Errorf("expected nil site to be omitted from step JSON, got %v", firstStep)
		}
	})

	t.Run("empty slices serialize as [] and removed grants have minimal fields", func(t *testing.T) {
		pure := loadFixture(t, "pure.json")
		pureReport := review.Analyze(pure, pure, config.Default())
		pureRaw, err := review.RenderEvidenceJSON(pureReport)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON(pure) error: %v", err)
		}
		if strings.Contains(string(pureRaw), ": null") {
			t.Errorf("pure evidence JSON unexpectedly contained null:\n%s", string(pureRaw))
		}

		base := loadFixture(t, "base.json")
		reduced := loadFixture(t, "reduced.json")
		remReport := review.Analyze(base, reduced, config.Default())
		remRaw, err := review.RenderEvidenceJSON(remReport)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON(reduced) error: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(remRaw, &doc); err != nil {
			t.Fatalf("Unmarshal error: %v", err)
		}
		if doc["verdict"] != "no_new_capabilities" {
			t.Errorf("verdict = %v, want no_new_capabilities", doc["verdict"])
		}
		removedList := doc["removed"].([]any)
		if len(removedList) != 2 {
			t.Fatalf("removed len = %d, want 2", len(removedList))
		}
		rem0 := removedList[0].(map[string]any)
		if _, ok := rem0["call_paths"]; ok {
			t.Errorf("removed grant must not contain call_paths: %v", rem0)
		}
		if rem0["package"] != "example.com/sampleapp" || rem0["capability"] != "NETWORK" || rem0["severity"] != "high" {
			t.Errorf("unexpected removed[0]: %v", rem0)
		}
	})

	t.Run("call path capping sets call_path_count and call_paths_truncated", func(t *testing.T) {
		report := buildLargePathReport(1, 15)
		raw, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON error: %v", err)
		}
		var pack review.EvidencePack
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatalf("Unmarshal error: %v", err)
		}
		g := pack.Added[0]
		if g.CallPathCount != 15 {
			t.Errorf("call_path_count = %d, want 15", g.CallPathCount)
		}
		if !g.CallPathsTruncated {
			t.Error("expected call_paths_truncated = true")
		}
		if len(g.CallPaths) != review.MaxEvidenceCallPathsPerGrant {
			t.Errorf("len(call_paths) = %d, want %d", len(g.CallPaths), review.MaxEvidenceCallPathsPerGrant)
		}

		// Cap 0 produces [] and call_paths_truncated=true.
		rawZero, err := review.RenderEvidenceJSONWithMaxPathsForTest(report, 0)
		if err != nil {
			t.Fatalf("RenderEvidenceJSONWithMaxPathsForTest(0) error: %v", err)
		}
		if strings.Contains(string(rawZero), `"call_paths": null`) {
			t.Errorf("expected call_paths: [] at cap 0, got null:\n%s", string(rawZero))
		}
		var packZero review.EvidencePack
		if err := json.Unmarshal(rawZero, &packZero); err != nil {
			t.Fatalf("Unmarshal cap 0 error: %v", err)
		}
		if len(packZero.Added[0].CallPaths) != 0 || packZero.Added[0].CallPathCount != 15 || !packZero.Added[0].CallPathsTruncated {
			t.Errorf("cap 0 grant = %+v", packZero.Added[0])
		}
	})
}

func TestRenderMarkdownWithEvidenceSmallAndDegradation(t *testing.T) {
	t.Run("small fixture report embeds collapsed evidence JSON", func(t *testing.T) {
		base := loadFixture(t, "base.json")
		head := loadFixture(t, "head.json")
		report := review.Analyze(base, head, config.Default())

		plain := review.RenderMarkdown(report)
		embedded, err := review.RenderMarkdownWithEvidence(report)
		if err != nil {
			t.Fatalf("RenderMarkdownWithEvidence error: %v", err)
		}
		if utf8.RuneCountInString(embedded) > review.MaxCommentRunes {
			t.Fatalf("embedded runes = %d, exceeds MaxCommentRunes", utf8.RuneCountInString(embedded))
		}
		if !strings.HasPrefix(embedded, strings.TrimRight(plain, "\n")+"\n\n<details>\n<summary>Evidence (JSON)</summary>\n\n```json\n") {
			t.Errorf("embedded output did not preserve plain body + blank line + evidence header:\n%s", embedded)
		}
		if !strings.HasSuffix(embedded, "\n```\n\n</details>\n") {
			t.Errorf("embedded output missing closing fence/details:\n%s", embedded)
		}
		if open, close := strings.Count(embedded, "<details>"), strings.Count(embedded, "</details>"); open != close {
			t.Errorf("unbalanced details tags: open=%d close=%d", open, close)
		}

		evJSON := extractEmbeddedEvidenceJSON(t, embedded)
		var pack review.EvidencePack
		if err := json.Unmarshal([]byte(evJSON), &pack); err != nil {
			t.Fatalf("embedded JSON parse error: %v\n%s", err, evJSON)
		}
		if pack.Version != 1 || pack.Verdict != "new_capabilities" || len(pack.Added) != 3 {
			t.Errorf("unexpected embedded evidence pack: %+v", pack)
		}
	})

	t.Run("staged degradation steps down caps before omitting JSON", func(t *testing.T) {
		report := buildLargePathReport(1, 15)
		plainBody := review.RenderMarkdown(report)

		for _, targetCap := range []int{5, 2, 1, 0} {
			evAtTarget, err := review.RenderEvidenceJSONWithMaxPathsForTest(report, targetCap)
			if err != nil {
				t.Fatalf("render evidence cap %d: %v", targetCap, err)
			}
			blockAtTarget := "<details>\n<summary>Evidence (JSON)</summary>\n\n```json\n" + string(evAtTarget) + "```\n\n</details>\n"
			limit := utf8.RuneCountInString(strings.TrimRight(plainBody, "\n")+"\n\n"+blockAtTarget) + 5

			out, err := review.RenderMarkdownWithEvidenceAndLimitForTest(report, limit)
			if err != nil {
				t.Fatalf("RenderMarkdownWithEvidenceAndLimitForTest(%d) error: %v", limit, err)
			}
			if got := utf8.RuneCountInString(out); got > limit {
				t.Fatalf("cap %d: got %d runes > limit %d", targetCap, got, limit)
			}
			if !strings.HasPrefix(out, strings.TrimRight(plainBody, "\n")+"\n\n") {
				t.Fatalf("cap %d: full plain body was not preserved", targetCap)
			}
			evJSON := extractEmbeddedEvidenceJSON(t, out)
			var pack review.EvidencePack
			if err := json.Unmarshal([]byte(evJSON), &pack); err != nil {
				t.Fatalf("cap %d: invalid embedded JSON: %v", targetCap, err)
			}
			if len(pack.Added[0].CallPaths) != targetCap {
				t.Errorf("cap %d: got %d embedded call_paths, want %d", targetCap, len(pack.Added[0].CallPaths), targetCap)
			}
			if pack.Added[0].CallPathCount != 15 || !pack.Added[0].CallPathsTruncated {
				t.Errorf("cap %d: metadata count=%d truncated=%v", targetCap, pack.Added[0].CallPathCount, pack.Added[0].CallPathsTruncated)
			}
		}

		// Stage 3: limit smaller than plainBody + cap-0 evidence triggers omission note with complete tags.
		evAtZero, err := review.RenderEvidenceJSONWithMaxPathsForTest(report, 0)
		if err != nil {
			t.Fatal(err)
		}
		blockAtZero := "<details>\n<summary>Evidence (JSON)</summary>\n\n```json\n" + string(evAtZero) + "```\n\n</details>\n"
		tooTightLimit := utf8.RuneCountInString(strings.TrimRight(plainBody, "\n")+"\n\n"+blockAtZero) - 10

		out, err := review.RenderMarkdownWithEvidenceAndLimitForTest(report, tooTightLimit)
		if err != nil {
			t.Fatalf("stage 3 error: %v", err)
		}
		if got := utf8.RuneCountInString(out); got > tooTightLimit {
			t.Fatalf("stage 3 runes %d > limit %d", got, tooTightLimit)
		}
		if !utf8.ValidString(out) {
			t.Fatal("stage 3 produced invalid UTF-8")
		}
		if open, close := strings.Count(out, "<details>"), strings.Count(out, "</details>"); open != close {
			t.Fatalf("stage 3 unbalanced details: open=%d close=%d", open, close)
		}
		if !strings.Contains(out, "Evidence JSON omitted because it would exceed the PR comment size limit") {
			t.Errorf("stage 3 missing omission note:\n%s", out)
		}
		if strings.Contains(out, "```json") {
			t.Errorf("stage 3 should omit JSON fence:\n%s", out)
		}
	})

	t.Run("real MaxCommentRunes oversized report stays valid and balanced", func(t *testing.T) {
		report := buildLargePathReport(400, 3)
		out, err := review.RenderMarkdownWithEvidence(report)
		if err != nil {
			t.Fatalf("RenderMarkdownWithEvidence oversized error: %v", err)
		}
		if got := utf8.RuneCountInString(out); got > review.MaxCommentRunes {
			t.Fatalf("oversized rune count %d > MaxCommentRunes (%d)", got, review.MaxCommentRunes)
		}
		if !utf8.ValidString(out) {
			t.Fatal("oversized output contains invalid UTF-8")
		}
		if open, close := strings.Count(out, "<details>"), strings.Count(out, "</details>"); open != close {
			t.Fatalf("unbalanced details tags: open=%d close=%d", open, close)
		}
		if !strings.Contains(out, "<summary>Evidence (JSON)</summary>") {
			t.Fatal("missing Evidence (JSON) summary")
		}
		if !strings.HasSuffix(out, "\n</details>\n") {
			t.Fatal("missing closing </details> at end of comment")
		}
		if strings.Contains(out, "```json") {
			evJSON := extractEmbeddedEvidenceJSON(t, out)
			var pack review.EvidencePack
			if err := json.Unmarshal([]byte(evJSON), &pack); err != nil {
				t.Fatalf("embedded JSON invalid: %v", err)
			}
		} else if !strings.Contains(out, "Evidence JSON omitted") {
			t.Fatal("expected either fenced JSON or omission note in Evidence block")
		}
	})

	t.Run("evidence pack includes new_paths and counts.new_paths", func(t *testing.T) {
		base := capslock.Snapshot{
			Modules: map[string]string{"example.com/extdep": "v1.0.0"},
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Transitive:  true,
					ViaPackages: []string{"example.com/depA"},
					Functions:   []string{"example.com/cmd/app.main"},
					CallPaths: []capslock.CallPath{{
						DepPath: "example.com/cmd/app.main example.com/depA.Run os/exec.Command",
						Steps:   []capslock.CallStep{{Name: "example.com/cmd/app.main", Package: "example.com/cmd/app"}},
					}},
				},
			},
		}
		head := capslock.Snapshot{
			Modules: map[string]string{"example.com/extdep": "v1.1.0"},
			Grants: map[capslock.GrantKey]capslock.Grant{
				{PackageDir: "example.com/cmd/app", Capability: "EXEC"}: {
					PackageName: "main",
					Direct:      true,
					Transitive:  true,
					ViaPackages: []string{"example.com/depA", "example.com/extdep"},
					Functions:   []string{"example.com/cmd/app.main", "example.com/cmd/app.run"},
					CallPaths: []capslock.CallPath{
						base.Grants[capslock.GrantKey{PackageDir: "example.com/cmd/app", Capability: "EXEC"}].CallPaths[0],
						{
							DepPath: "example.com/cmd/app.run example.com/extdep.Exec os/exec.Command",
							Steps:   []capslock.CallStep{{Name: "example.com/cmd/app.run", Package: "example.com/cmd/app"}},
						},
					},
				},
			},
		}

		report := review.Analyze(base, head, config.Default())
		raw, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON error: %v", err)
		}
		var pack review.EvidencePack
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatalf("Unmarshal error: %v", err)
		}
		if pack.Verdict != "no_new_capabilities" || pack.Counts.NewPaths != 1 || pack.Counts.High != 0 {
			t.Fatalf("unexpected verdict/counts: verdict=%q counts=%+v", pack.Verdict, pack.Counts)
		}
		if len(pack.NewPaths) != 1 {
			t.Fatalf("new_paths len = %d, want 1", len(pack.NewPaths))
		}
		np := pack.NewPaths[0]
		if !np.BecameDirect || !slices.Equal(np.NewViaPackages, []string{"example.com/extdep"}) ||
			!slices.Equal(np.NewFunctions, []string{"example.com/cmd/app.run"}) || np.CallPathCount != 1 {
			t.Errorf("unexpected evidence new_paths[0]: %+v", np)
		}
	})

	t.Run("evidence pack includes top-level module_replaces without altering modules enum", func(t *testing.T) {
		base := loadFixture(t, "base.json")
		head := loadFixture(t, "head.json")
		report := review.Analyze(base, head, config.Default())
		report.ModuleReplaces = review.DiffModuleReplaces(
			[]review.ModuleReplace{{OldPath: "example.com/extdep", NewPath: "./old"}},
			[]review.ModuleReplace{{OldPath: "example.com/extdep", NewPath: "./new"}},
		)

		raw, err := review.RenderEvidenceJSON(report)
		if err != nil {
			t.Fatalf("RenderEvidenceJSON error: %v", err)
		}
		var pack review.EvidencePack
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatalf("Unmarshal error: %v", err)
		}
		if len(pack.Modules) != 1 || pack.Modules[0].Change != review.ModuleUpdated {
			t.Errorf("modules altered: %+v", pack.Modules)
		}
		if len(pack.ModuleReplaces) != 1 {
			t.Fatalf("module_replaces len = %d, want 1", len(pack.ModuleReplaces))
		}
		mr := pack.ModuleReplaces[0]
		if mr.OldPath != "example.com/extdep" || mr.Change != review.ModuleReplaceChanged ||
			mr.BaseNewPath != "./old" || mr.HeadNewPath != "./new" {
			t.Errorf("unexpected module_replaces[0]: %+v", mr)
		}
	})
}

func buildLargePathReport(grantCount, pathsPerGrant int) review.Report {
	base := capslock.Snapshot{Grants: map[capslock.GrantKey]capslock.Grant{}}
	head := capslock.Snapshot{Grants: map[capslock.GrantKey]capslock.Grant{}}
	for i := 0; i < grantCount; i++ {
		pkgDir := fmt.Sprintf("example.com/megamodule/pkg%03d/日本語パッケージ", i)
		paths := make([]capslock.CallPath, 0, pathsPerGrant)
		funcs := make([]string, 0, pathsPerGrant)
		for j := 0; j < pathsPerGrant; j++ {
			fn := fmt.Sprintf("%s.Entry%02d", pkgDir, j)
			funcs = append(funcs, fn)
			paths = append(paths, capslock.CallPath{
				DepPath: fn + " example.com/vendor/runner.Run os/exec.Command",
				Steps: []capslock.CallStep{
					{Name: fn, Package: pkgDir},
					{
						Name:    "example.com/vendor/runner.RunWithDescriptiveNameForTesting",
						Package: "example.com/vendor/runner",
						Site:    &capslock.Site{Filename: "runner.go", Line: int64(j + 10), Column: 5},
					},
					{
						Name:    "os/exec.Command",
						Package: "os/exec",
						Site:    &capslock.Site{Filename: "exec.go", Line: 42, Column: 12},
					},
				},
			})
		}
		head.Grants[capslock.GrantKey{PackageDir: pkgDir, Capability: "EXEC"}] = capslock.Grant{
			PackageName: fmt.Sprintf("pkg%03d", i),
			Transitive:  true,
			ViaPackages: []string{"example.com/vendor/runner"},
			Functions:   funcs,
			CallPaths:   paths,
		}
	}
	return review.Analyze(base, head, config.Default())
}

func extractEmbeddedEvidenceJSON(t *testing.T, md string) string {
	t.Helper()
	const marker = "<summary>Evidence (JSON)</summary>\n\n```json\n"
	idx := strings.Index(md, marker)
	if idx < 0 {
		t.Fatalf("evidence JSON block marker not found in:\n%s", md)
	}
	rest := md[idx+len(marker):]
	end := strings.Index(rest, "\n```\n\n</details>")
	if end < 0 {
		t.Fatalf("evidence JSON closing fence not found in:\n%s", rest)
	}
	return rest[:end+1]
}
