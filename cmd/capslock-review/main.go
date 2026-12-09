package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/sunecosuri/capslock-review/internal/capslock"
	"github.com/sunecosuri/capslock-review/internal/config"
	"github.com/sunecosuri/capslock-review/internal/review"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("capslock-review", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		basePath           string
		headPath           string
		configPath         string
		outputPath         string
		verdictOutputPath  string
		evidenceOutputPath string
		embedEvidence      bool
	)
	fs.StringVar(&basePath, "base", "", "path to base capslock -output=json file (required)")
	fs.StringVar(&headPath, "head", "", "path to head capslock -output=json file (required)")
	fs.StringVar(&configPath, "config", "", "path to .capslock-review.yaml config file (optional)")
	fs.StringVar(&outputPath, "output", "", "path to write Markdown output instead of stdout (optional)")
	fs.StringVar(&verdictOutputPath, "verdict-output", "", "path to write verdict summary JSON (optional)")
	fs.StringVar(&evidenceOutputPath, "evidence-output", "", "path to write machine-readable evidence JSON (optional)")
	fs.BoolVar(&embedEvidence, "embed-evidence", false, "append collapsed evidence JSON block to Markdown output")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected positional arguments: %v\n", fs.Args())
		fs.Usage()
		return 2
	}
	if basePath == "" || headPath == "" {
		fmt.Fprintln(stderr, "both --base and --head flags are required")
		fs.Usage()
		return 2
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 1
	}

	baseSnap, err := capslock.ParseFile(basePath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading base report: %v\n", err)
		return 1
	}
	headSnap, err := capslock.ParseFile(headPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading head report: %v\n", err)
		return 1
	}

	report := review.Analyze(baseSnap, headSnap, cfg)
	var markdown string
	if embedEvidence {
		markdown, err = review.RenderMarkdownWithEvidence(report)
		if err != nil {
			fmt.Fprintf(stderr, "error rendering markdown with evidence: %v\n", err)
			return 1
		}
	} else {
		markdown = review.RenderMarkdown(report)
	}

	if outputPath != "" {
		if err := os.WriteFile(outputPath, []byte(markdown), 0o644); err != nil {
			fmt.Fprintf(stderr, "error writing output %s: %v\n", outputPath, err)
			return 1
		}
	} else if _, err := io.WriteString(stdout, markdown); err != nil {
		fmt.Fprintf(stderr, "error writing stdout: %v\n", err)
		return 1
	}

	if verdictOutputPath != "" {
		verdictJSON, err := review.RenderVerdictJSON(report)
		if err != nil {
			fmt.Fprintf(stderr, "error rendering verdict JSON: %v\n", err)
			return 1
		}
		if err := os.WriteFile(verdictOutputPath, verdictJSON, 0o644); err != nil {
			fmt.Fprintf(stderr, "error writing verdict output %s: %v\n", verdictOutputPath, err)
			return 1
		}
	}

	if evidenceOutputPath != "" {
		evidenceJSON, err := review.RenderEvidenceJSON(report)
		if err != nil {
			fmt.Fprintf(stderr, "error rendering evidence JSON: %v\n", err)
			return 1
		}
		if err := os.WriteFile(evidenceOutputPath, evidenceJSON, 0o644); err != nil {
			fmt.Fprintf(stderr, "error writing evidence output %s: %v\n", evidenceOutputPath, err)
			return 1
		}
	}
	return 0
}
