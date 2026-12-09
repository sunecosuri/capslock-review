package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sunecosuri/capslock-review/internal/review"
)

func TestCLIRunToStdoutAndFile(t *testing.T) {
	basePath := filepath.Join("..", "..", "testdata", "base.json")
	headPath := filepath.Join("..", "..", "testdata", "head.json")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--base", basePath, "--head", headPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "## ⚠️ New capabilities detected") {
		t.Errorf("unexpected stdout:\n%s", stdout.String())
	}

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "policy.yaml")
	if err := os.WriteFile(cfgPath, []byte("capabilities:\n  EXEC: ignore\n  UNSAFE_POINTER: ignore\n  MODIFY_SYSTEM_STATE/ENV: ignore\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(tmpDir, "report.md")

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--base", basePath, "--head", headPath, "--config", cfgPath, "--output", outPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() with --config/--output exit code = %d, stderr = %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("expected empty stdout when --output is set, got %q", stdout.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error: %v", outPath, err)
	}
	if !strings.Contains(string(data), "## ✅ No new capabilities") {
		t.Errorf("expected safe verdict in output file:\n%s", string(data))
	}
}

func TestCLIErrors(t *testing.T) {
	basePath := filepath.Join("..", "..", "testdata", "base.json")
	headPath := filepath.Join("..", "..", "testdata", "head.json")

	cases := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{name: "missing flags", args: nil, wantCode: 2},
		{name: "missing head", args: []string{"--base", basePath}, wantCode: 2},
		{name: "positional arg", args: []string{"--base", basePath, "--head", headPath, "extra"}, wantCode: 2},
		{name: "missing config file", args: []string{"--base", basePath, "--head", headPath, "--config", "/nonexistent/cfg.yaml"}, wantCode: 1},
		{name: "missing base file", args: []string{"--base", "/nonexistent/base.json", "--head", headPath}, wantCode: 1},
		{name: "unwritable verdict output", args: []string{"--base", basePath, "--head", headPath, "--verdict-output", "/nonexistent/dir/verdict.json"}, wantCode: 1},
		{name: "unwritable evidence output", args: []string{"--base", basePath, "--head", headPath, "--evidence-output", "/nonexistent/dir/evidence.json"}, wantCode: 1},
		{name: "only base-go-mod", args: []string{"--base", basePath, "--head", headPath, "--base-go-mod", "go.mod"}, wantCode: 2},
		{name: "only head-go-mod", args: []string{"--base", basePath, "--head", headPath, "--head-go-mod", "go.mod"}, wantCode: 2},
		{name: "missing base-go-mod file", args: []string{"--base", basePath, "--head", headPath, "--base-go-mod", "/nonexistent/go.mod", "--head-go-mod", filepath.Join("..", "..", "go.mod")}, wantCode: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tc.args, &stdout, &stderr); got != tc.wantCode {
				t.Errorf("exit code = %d, want %d (stderr=%q)", got, tc.wantCode, stderr.String())
			}
		})
	}
}

func TestCLIVerdictOutput(t *testing.T) {
	basePath := filepath.Join("..", "..", "testdata", "base.json")
	headPath := filepath.Join("..", "..", "testdata", "head.json")
	reducedPath := filepath.Join("..", "..", "testdata", "reduced.json")

	t.Run("no capability diff writes no_new_capabilities", func(t *testing.T) {
		tmpDir := t.TempDir()
		verdictPath := filepath.Join(tmpDir, "verdict.json")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--base", basePath, "--head", basePath, "--verdict-output", verdictPath}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "## ✅ No new capabilities") {
			t.Errorf("expected Markdown on stdout when --output is omitted, got:\n%s", stdout.String())
		}

		got := readVerdictJSON(t, verdictPath)
		want := review.VerdictSummary{
			Verdict: "no_new_capabilities",
		}
		if got != want {
			t.Errorf("verdict summary = %+v, want %+v", got, want)
		}
	})

	t.Run("new capabilities with --output writes both files", func(t *testing.T) {
		tmpDir := t.TempDir()
		outPath := filepath.Join(tmpDir, "report.md")
		verdictPath := filepath.Join(tmpDir, "verdict.json")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--base", basePath, "--head", headPath, "--output", outPath, "--verdict-output", verdictPath}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("expected empty stdout when --output is set, got %q", stdout.String())
		}

		mdBytes, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("ReadFile(%s) error: %v", outPath, err)
		}
		if !strings.Contains(string(mdBytes), "## ⚠️ New capabilities detected") {
			t.Errorf("unexpected report markdown:\n%s", string(mdBytes))
		}

		got := readVerdictJSON(t, verdictPath)
		want := review.VerdictSummary{
			Verdict: "new_capabilities",
			Added:   3,
			Removed: 0,
			Ignored: 0,
			High:    2,
			Medium:  1,
			Low:     0,
		}
		if got != want {
			t.Errorf("verdict summary = %+v, want %+v", got, want)
		}
	})

	t.Run("removals and ignored overrides reflected in counts", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "policy.yaml")
		if err := os.WriteFile(cfgPath, []byte("capabilities:\n  EXEC: ignore\n  UNSAFE_POINTER: ignore\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		verdictPath := filepath.Join(tmpDir, "verdict.json")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--base", basePath, "--head", headPath, "--config", cfgPath, "--verdict-output", verdictPath}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
		}
		got := readVerdictJSON(t, verdictPath)
		want := review.VerdictSummary{
			Verdict: "new_capabilities",
			Added:   1,
			Removed: 0,
			Ignored: 2,
			High:    0,
			Medium:  1,
			Low:     0,
		}
		if got != want {
			t.Errorf("verdict summary with overrides = %+v, want %+v", got, want)
		}

		removedVerdictPath := filepath.Join(tmpDir, "removed-verdict.json")
		stdout.Reset()
		stderr.Reset()
		code = run([]string{"--base", basePath, "--head", reducedPath, "--verdict-output", removedVerdictPath}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() removals exit code = %d, stderr = %s", code, stderr.String())
		}
		gotRemoved := readVerdictJSON(t, removedVerdictPath)
		wantRemoved := review.VerdictSummary{
			Verdict: "no_new_capabilities",
			Removed: 2,
		}
		if gotRemoved != wantRemoved {
			t.Errorf("verdict summary for removals = %+v, want %+v", gotRemoved, wantRemoved)
		}
	})
}

func readVerdictJSON(t *testing.T, path string) review.VerdictSummary {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error: %v", path, err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("Unmarshal raw verdict JSON %q error: %v", string(raw), err)
	}
	for _, key := range []string{"verdict", "added", "removed", "new_paths", "ignored", "high", "medium", "low"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("verdict JSON missing expected key %q: %s", key, string(raw))
		}
	}
	for key := range fields {
		if key != "verdict" && strings.Contains(key, "verdict") {
			t.Fatalf("verdict JSON key %q must not contain substring 'verdict' (breaks action.yml sed): %s", key, string(raw))
		}
	}
	var summary review.VerdictSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("Unmarshal VerdictSummary error: %v", err)
	}
	return summary
}

func TestCLIEvidenceOutputAndEmbedEvidence(t *testing.T) {
	basePath := filepath.Join("..", "..", "testdata", "base.json")
	headPath := filepath.Join("..", "..", "testdata", "head.json")

	t.Run("without --embed-evidence omits evidence block while --evidence-output writes JSON", func(t *testing.T) {
		tmpDir := t.TempDir()
		evidencePath := filepath.Join(tmpDir, "evidence.json")

		var stdout, stderr bytes.Buffer
		code := run([]string{"--base", basePath, "--head", headPath, "--evidence-output", evidencePath}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
		}
		if strings.Contains(stdout.String(), "<summary>Evidence (JSON)</summary>") {
			t.Errorf("plain stdout unexpectedly contained evidence block:\n%s", stdout.String())
		}

		raw, err := os.ReadFile(evidencePath)
		if err != nil {
			t.Fatalf("ReadFile(%s) error: %v", evidencePath, err)
		}
		var pack review.EvidencePack
		if err := json.Unmarshal(raw, &pack); err != nil {
			t.Fatalf("Unmarshal evidence JSON error: %v\n%s", err, string(raw))
		}
		if pack.Version != 1 || pack.Verdict != "new_capabilities" {
			t.Errorf("unexpected version/verdict: %+v", pack)
		}
		if len(pack.Modules) != 1 || pack.Modules[0].Path != "example.com/extdep" ||
			pack.Modules[0].Change != review.ModuleUpdated ||
			pack.Modules[0].BaseVersion != "v1.0.0" || pack.Modules[0].HeadVersion != "v1.1.0" {
			t.Errorf("modules = %+v", pack.Modules)
		}
		if len(pack.Added) != 3 || pack.Added[0].Capability != "EXEC" {
			t.Fatalf("added = %+v", pack.Added)
		}
		if !slices.Equal(pack.Added[0].NewFunctions, []string{"example.com/sampleapp.main"}) {
			t.Errorf("added[0].NewFunctions = %v, want [example.com/sampleapp.main]", pack.Added[0].NewFunctions)
		}
	})

	t.Run("--embed-evidence appends collapsed block to stdout and --output", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--base", basePath, "--head", headPath, "--embed-evidence"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run(--embed-evidence stdout) exit code = %d, stderr = %s", code, stderr.String())
		}
		md := stdout.String()
		for _, want := range []string{
			"<details>",
			"<summary>Evidence (JSON)</summary>",
			"```json",
			`"verdict": "new_capabilities"`,
			`"new_functions": [`,
			"</details>",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("stdout markdown missing %q:\n%s", want, md)
			}
		}

		tmpDir := t.TempDir()
		outPath := filepath.Join(tmpDir, "report-with-evidence.md")
		evidencePath := filepath.Join(tmpDir, "evidence.json")
		stdout.Reset()
		stderr.Reset()
		code = run([]string{
			"--base", basePath,
			"--head", headPath,
			"--embed-evidence",
			"--output", outPath,
			"--evidence-output", evidencePath,
		}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run(--embed-evidence --output) exit code = %d, stderr = %s", code, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("expected empty stdout when --output is set, got %q", stdout.String())
		}
		fileBytes, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("ReadFile(%s) error: %v", outPath, err)
		}
		if string(fileBytes) != md {
			t.Errorf("--output content differs from stdout content")
		}
	})
}

func TestCLIGoModReplaceDiff(t *testing.T) {
	purePath := filepath.Join("..", "..", "testdata", "pure.json")
	tmpDir := t.TempDir()
	baseMod := filepath.Join(tmpDir, "base.mod")
	headMod := filepath.Join(tmpDir, "head.mod")
	evidencePath := filepath.Join(tmpDir, "evidence.json")

	if err := os.WriteFile(baseMod, []byte("module example.com/app\n\ngo 1.24.0\n\nreplace example.com/dep => ./old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(headMod, []byte("module example.com/app\n\ngo 1.24.0\n\nreplace example.com/dep => ./new\nreplace example.com/added => ../local\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--base", purePath,
		"--head", purePath,
		"--base-go-mod", baseMod,
		"--head-go-mod", headMod,
		"--evidence-output", evidencePath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() exit code = %d, stderr = %s", code, stderr.String())
	}

	md := stdout.String()
	for _, want := range []string{
		"### Module changes",
		"`example.com/added` (replace added): `=> ../local`",
		"`example.com/dep` (replace changed): `./old` -> `./new`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("stdout missing %q:\n%s", want, md)
		}
	}

	raw, err := os.ReadFile(evidencePath)
	if err != nil {
		t.Fatal(err)
	}
	var pack review.EvidencePack
	if err := json.Unmarshal(raw, &pack); err != nil {
		t.Fatal(err)
	}
	if len(pack.ModuleReplaces) != 2 {
		t.Fatalf("module_replaces len = %d, want 2", len(pack.ModuleReplaces))
	}

	// Parse error on malformed go.mod returns exit 1.
	badMod := filepath.Join(tmpDir, "bad.mod")
	if err := os.WriteFile(badMod, []byte("module example.com/app\nreplace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--base", purePath, "--head", purePath, "--base-go-mod", badMod, "--head-go-mod", headMod}, &stdout, &stderr); code != 1 {
		t.Errorf("malformed go.mod exit code = %d, want 1 (stderr=%q)", code, stderr.String())
	}
}
