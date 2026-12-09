package gomod

import (
	"fmt"
	"os"

	"golang.org/x/mod/modfile"

	"github.com/sunecosuri/capslock-review/internal/review"
)

// ParseReplacesFile reads a go.mod file and extracts its replace directives.
func ParseReplacesFile(path string) ([]review.ModuleReplace, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read go.mod %s: %w", path, err)
	}
	replaces, err := ParseReplacesBytes(path, data)
	if err != nil {
		return nil, fmt.Errorf("parse go.mod %s: %w", path, err)
	}
	return replaces, nil
}

// ParseReplacesBytes parses go.mod bytes using golang.org/x/mod/modfile and returns replace directives.
func ParseReplacesBytes(filename string, data []byte) ([]review.ModuleReplace, error) {
	file, err := modfile.Parse(filename, data, nil)
	if err != nil {
		return nil, err
	}
	out := make([]review.ModuleReplace, 0, len(file.Replace))
	for _, r := range file.Replace {
		out = append(out, review.ModuleReplace{
			OldPath:    r.Old.Path,
			OldVersion: r.Old.Version,
			NewPath:    r.New.Path,
			NewVersion: r.New.Version,
		})
	}
	return out, nil
}
