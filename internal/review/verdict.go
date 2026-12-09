package review

import (
	"encoding/json"
	"fmt"
)

// VerdictSummary is the machine-readable JSON summary written by --verdict-output.
type VerdictSummary struct {
	Verdict string `json:"verdict"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Ignored int    `json:"ignored"`
	High    int    `json:"high"`
	Medium  int    `json:"medium"`
	Low     int    `json:"low"`
}

// RenderVerdictJSON encodes report's verdict and counts as a single-line JSON object ending in a newline.
func RenderVerdictJSON(report Report) ([]byte, error) {
	var verdictStr string
	switch report.Verdict {
	case VerdictSafe:
		verdictStr = "no_new_capabilities"
	case VerdictReviewRequired:
		verdictStr = "new_capabilities"
	default:
		return nil, fmt.Errorf("unknown verdict %d", report.Verdict)
	}

	summary := VerdictSummary{
		Verdict: verdictStr,
		Added:   len(report.Added),
		Removed: len(report.Removed),
		Ignored: report.IgnoredAdded + report.IgnoredRemoved,
		High:    report.CountsBySeverity[SeverityHigh],
		Medium:  report.CountsBySeverity[SeverityMedium],
		Low:     report.CountsBySeverity[SeverityLow],
	}

	data, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("marshal verdict summary: %w", err)
	}
	return append(data, '\n'), nil
}
