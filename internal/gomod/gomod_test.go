package gomod_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sunecosuri/capslock-review/internal/gomod"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func TestParseReplacesBytes(t *testing.T) {
	src := []byte(`module example.com/app

go 1.24.0

replace example.com/a => ./local-a

replace (
	example.com/b v1.0.0 => example.com/fork-b v1.0.1
	example.com/c v1.2.0 => ../local-c
	example.com/d => example.com/d v0.9.0
)
`)
	got, err := gomod.ParseReplacesBytes("go.mod", src)
	if err != nil {
		t.Fatalf("ParseReplacesBytes error: %v", err)
	}
	want := []review.ModuleReplace{
		{OldPath: "example.com/a", NewPath: "./local-a"},
		{OldPath: "example.com/b", OldVersion: "v1.0.0", NewPath: "example.com/fork-b", NewVersion: "v1.0.1"},
		{OldPath: "example.com/c", OldVersion: "v1.2.0", NewPath: "../local-c"},
		{OldPath: "example.com/d", NewPath: "example.com/d", NewVersion: "v0.9.0"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got = %+v, want %+v", got, want)
	}
}

func TestParseReplacesErrors(t *testing.T) {
	if _, err := gomod.ParseReplacesBytes("go.mod", []byte("module example.com/app\nreplace\n")); err == nil {
		t.Fatal("expected parse error for malformed replace directive")
	}

	missing := filepath.Join(t.TempDir(), "missing.mod")
	if _, err := gomod.ParseReplacesFile(missing); err == nil {
		t.Fatal("expected error for missing file")
	}

	badFile := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(badFile, []byte("not valid go.mod syntax {{{\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gomod.ParseReplacesFile(badFile); err == nil {
		t.Fatal("expected parse error for invalid go.mod file")
	}
}
