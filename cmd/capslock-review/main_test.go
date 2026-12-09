package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
