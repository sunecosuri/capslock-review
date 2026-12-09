package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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
	for _, key := range []string{"verdict", "added", "removed", "ignored", "high", "medium", "low"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("verdict JSON missing expected key %q: %s", key, string(raw))
		}
	}
	var summary review.VerdictSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("Unmarshal VerdictSummary error: %v", err)
	}
	return summary
}
