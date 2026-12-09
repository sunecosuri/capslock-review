package review

import (
	"encoding/json"
	"fmt"
)

// VerdictSummary is the machine-readable JSON summary written by --verdict-output.
type VerdictSummary struct {
	Verdict  string `json:"verdict"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	NewPaths int    `json:"new_paths"`
	// TypeArgOnlyPaths counts existing grants whose new paths differ only in generic type argument spelling.
	TypeArgOnlyPaths int `json:"type_arg_only_paths"`
	Ignored          int `json:"ignored"`
	High             int `json:"high"`
	Medium           int `json:"medium"`
	Low              int `json:"low"`
}

// RenderVerdictJSON encodes report's verdict and counts as a single-line JSON object ending in a newline.
func RenderVerdictJSON(report Report) ([]byte, error) {
	verdictStr, err := verdictString(report.Verdict)
	if err != nil {
		return nil, err
	}

	summary := VerdictSummary{
		Verdict:          verdictStr,
		Added:            len(report.Added),
		Removed:          len(report.Removed),
		NewPaths:         len(report.NewPaths),
		TypeArgOnlyPaths: len(report.TypeArgOnlyPaths),
		Ignored:          report.IgnoredAdded + report.IgnoredRemoved + report.IgnoredNewPaths,
		High:             report.CountsBySeverity[SeverityHigh],
		Medium:           report.CountsBySeverity[SeverityMedium],
		Low:              report.CountsBySeverity[SeverityLow],
	}

	data, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("marshal verdict summary: %w", err)
	}
	return append(data, '\n'), nil
}

func verdictString(v Verdict) (string, error) {
	switch v {
	case VerdictSafe:
		return "no_new_capabilities", nil
	case VerdictReviewRequired:
		return "new_capabilities", nil
	default:
		return "", fmt.Errorf("unknown verdict %d", v)
	}
}
