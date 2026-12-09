package review

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/sunecosuri/capslock-review/internal/capslock"
)

// MaxCommentRunes leaves a safe margin under GitHub's 65,536-character PR comment limit.
const MaxCommentRunes = 64000

const (
	maxCellRunes         = 512
	maxCallPathRunes     = 1024
	truncationNotice     = "\n> ⚠️ **Report truncated** to stay within GitHub's PR comment size limit. Some rows or call path details were omitted.\n"
	evidenceOmissionNote = "Evidence JSON omitted because it would exceed the PR comment size limit. Use --evidence-output to write the evidence pack to a file."
)

var evidenceCallPathCaps = []int{MaxEvidenceCallPathsPerGrant, 5, 2, 1, 0}

// RenderMarkdown formats a Report as GitHub-flavored Markdown within MaxCommentRunes.
func RenderMarkdown(report Report) string {
	return renderMarkdownWithLimit(report, MaxCommentRunes)
}

// RenderMarkdownWithEvidence formats a Report with a collapsed JSON evidence block appended at the end,
// degrading embedded call paths or omitting the JSON if needed to stay within MaxCommentRunes.
func RenderMarkdownWithEvidence(report Report) (string, error) {
	return renderMarkdownWithEvidenceAndLimit(report, MaxCommentRunes)
}

func renderMarkdownWithEvidenceAndLimit(report Report, maxRunes int) (string, error) {
	body := renderMarkdownWithLimit(report, maxRunes)

	for _, capPaths := range evidenceCallPathCaps {
		evidenceJSON, err := renderEvidenceJSONWithMaxPaths(report, capPaths)
		if err != nil {
			return "", err
		}
		block := formatEvidenceDetailsBlock(string(evidenceJSON))
		combined := joinBodyAndEvidence(body, block)
		if utf8.RuneCountInString(combined) <= maxRunes {
			return combined, nil
		}
	}

	omissionBlock := formatEvidenceOmissionBlock()
	omissionRunes := utf8.RuneCountInString(omissionBlock)
	bodyBudget := maxRunes - omissionRunes - len("\n\n")
	if bodyBudget <= 0 {
		return omissionBlock, nil
	}
	reducedBody := renderMarkdownWithLimit(report, bodyBudget)
	return joinBodyAndEvidence(reducedBody, omissionBlock), nil
}

func formatEvidenceDetailsBlock(jsonText string) string {
	return "<details>\n<summary>Evidence (JSON)</summary>\n\n```json\n" + jsonText + "```\n\n</details>\n"
}

func formatEvidenceOmissionBlock() string {
	return "<details>\n<summary>Evidence (JSON)</summary>\n\n" + evidenceOmissionNote + "\n\n</details>\n"
}

func joinBodyAndEvidence(body, block string) string {
	trimmed := strings.TrimRight(body, "\n")
	if trimmed == "" {
		return block
	}
	return trimmed + "\n\n" + block
}

func renderMarkdownWithLimit(report Report, maxRunes int) string {
	summaryBlock := renderSummary(report)
	moduleHeader, moduleLines := renderModuleSection(report.ModuleDiffs, report.ModuleReplaces)
	addedHeader, addedRows := renderCapabilityTable("Added capabilities", "Via", report.Added)
	newPathsHeader, newPathsRows := renderCapabilityTable("New paths to existing capabilities", "New via", report.NewPaths)
	typeArgHeader, typeArgRows := renderCapabilityTable(typeArgOnlyTitle, "Via", report.TypeArgOnlyPaths)
	removedHeader, removedRows := renderCapabilityTable("Removed capabilities", "Via", report.Removed)
	detailsHeader, detailBlocks := renderDetailsBlocks(report.Added, report.NewPaths, report.TypeArgOnlyPaths)

	full := joinAll(
		summaryBlock,
		moduleHeader, moduleLines,
		addedHeader, addedRows,
		newPathsHeader, newPathsRows,
		typeArgHeader, typeArgRows,
		removedHeader, removedRows,
		detailsHeader, detailBlocks,
	)
	if utf8.RuneCountInString(full) <= maxRunes {
		return full
	}

	noticeRunes := utf8.RuneCountInString(truncationNotice)
	budget := maxRunes - noticeRunes
	if budget < 0 {
		return truncateRunes(truncationNotice, maxRunes)
	}

	var b strings.Builder
	used := 0
	appendChunk := func(s string) bool {
		n := utf8.RuneCountInString(s)
		if used+n > budget {
			return false
		}
		b.WriteString(s)
		used += n
		return true
	}

	if !appendChunk(summaryBlock) {
		b.WriteString(truncateRunes(summaryBlock, budget))
		b.WriteString(truncationNotice)
		return b.String()
	}

	appendListSection(&b, &used, budget, moduleHeader, moduleLines, "\n")
	appendTableSection(&b, &used, budget, addedHeader, addedRows)
	appendTableSection(&b, &used, budget, newPathsHeader, newPathsRows)
	appendTableSection(&b, &used, budget, typeArgHeader, typeArgRows)
	appendTableSection(&b, &used, budget, removedHeader, removedRows)
	appendDetailsSection(&b, &used, budget, detailsHeader, detailBlocks)

	b.WriteString(truncationNotice)
	return b.String()
}

func joinAll(
	summary string,
	modHeader string, modLines []string,
	addedHeader string, addedRows []string,
	newPathsHeader string, newPathsRows []string,
	typeArgHeader string, typeArgRows []string,
	removedHeader string, removedRows []string,
	detailsHeader string, detailBlocks []detailBlock,
) string {
	var b strings.Builder
	b.WriteString(summary)
	if len(modLines) > 0 {
		b.WriteString(modHeader)
		for _, line := range modLines {
			b.WriteString(line)
		}
		b.WriteByte('\n')
	}
	if len(addedRows) > 0 {
		b.WriteString(addedHeader)
		for _, row := range addedRows {
			b.WriteString(row)
		}
		b.WriteByte('\n')
	}
	if len(newPathsRows) > 0 {
		b.WriteString(newPathsHeader)
		for _, row := range newPathsRows {
			b.WriteString(row)
		}
		b.WriteByte('\n')
	}
	if len(typeArgRows) > 0 {
		b.WriteString(typeArgHeader)
		for _, row := range typeArgRows {
			b.WriteString(row)
		}
		b.WriteByte('\n')
	}
	if len(removedRows) > 0 {
		b.WriteString(removedHeader)
		for _, row := range removedRows {
			b.WriteString(row)
		}
		b.WriteByte('\n')
	}
	if len(detailBlocks) > 0 {
		b.WriteString(detailsHeader)
		for _, blk := range detailBlocks {
			b.WriteString(blk.full())
		}
	}
	return b.String()
}

func appendListSection(b *strings.Builder, used *int, budget int, header string, items []string, suffix string) {
	if len(items) == 0 {
		return
	}
	headerRunes := utf8.RuneCountInString(header)
	firstRunes := utf8.RuneCountInString(items[0])
	suffixRunes := utf8.RuneCountInString(suffix)
	if *used+headerRunes+firstRunes+suffixRunes > budget {
		return
	}
	b.WriteString(header)
	*used += headerRunes
	for _, item := range items {
		n := utf8.RuneCountInString(item)
		if *used+n+suffixRunes > budget {
			break
		}
		b.WriteString(item)
		*used += n
	}
	b.WriteString(suffix)
	*used += suffixRunes
}

func appendTableSection(b *strings.Builder, used *int, budget int, header string, rows []string) {
	appendListSection(b, used, budget, header, rows, "\n")
}

func appendDetailsSection(b *strings.Builder, used *int, budget int, header string, blocks []detailBlock) {
	if len(blocks) == 0 {
		return
	}
	headerRunes := utf8.RuneCountInString(header)
	if *used+headerRunes > budget {
		return
	}

	wroteHeader := false
	for _, blk := range blocks {
		full := blk.full()
		fullRunes := utf8.RuneCountInString(full)
		needed := fullRunes
		if !wroteHeader {
			needed += headerRunes
		}
		if *used+needed <= budget {
			if !wroteHeader {
				b.WriteString(header)
				*used += headerRunes
				wroteHeader = true
			}
			b.WriteString(full)
			*used += fullRunes
			continue
		}

		// Try fitting a partial <details> block with as many complete call-path lines as fit.
		partial, ok := blk.fitWithin(budget - *used - condHeaderRunes(wroteHeader, headerRunes))
		if ok {
			if !wroteHeader {
				b.WriteString(header)
				*used += headerRunes
				wroteHeader = true
			}
			b.WriteString(partial)
			*used += utf8.RuneCountInString(partial)
		}
		break
	}
}

func condHeaderRunes(wrote bool, headerRunes int) int {
	if wrote {
		return 0
	}
	return headerRunes
}

func renderSummary(report Report) string {
	var b strings.Builder
	if report.Verdict == VerdictSafe {
		b.WriteString("## ✅ No new capabilities\n\n")
		switch {
		case len(report.NewPaths) > 0 && len(report.Removed) == 0:
			fmt.Fprintf(&b, "No new capabilities were added, but **%d** new path(s) to existing capability grant(s) were detected (review recommended).\n", len(report.NewPaths))
		case len(report.NewPaths) > 0 && len(report.Removed) > 0:
			fmt.Fprintf(&b, "No new capabilities were added and **%d** capability grant(s) were removed, while **%d** new path(s) to existing capability grant(s) were detected (review recommended).\n", len(report.Removed), len(report.NewPaths))
		case len(report.Removed) == 0:
			b.WriteString("No new capabilities were added in this change (safe from a capability perspective / LGTM).\n")
		default:
			fmt.Fprintf(&b, "No new capabilities were added and **%d** capability grant(s) were removed (safe from a capability perspective / LGTM).\n", len(report.Removed))
		}
	} else {
		b.WriteString("## ⚠️ New capabilities detected\n\n")
		fmt.Fprintf(
			&b,
			"Detected **%d** new capability grant(s) (%d high, %d medium, %d low)",
			len(report.Added),
			report.CountsBySeverity[SeverityHigh],
			report.CountsBySeverity[SeverityMedium],
			report.CountsBySeverity[SeverityLow],
		)
		if len(report.NewPaths) > 0 {
			fmt.Fprintf(&b, ", **%d** new path(s) to existing capability grant(s)", len(report.NewPaths))
		}
		if len(report.Removed) > 0 {
			fmt.Fprintf(&b, " and **%d** removed capability grant(s)", len(report.Removed))
		}
		b.WriteString(".\n")
	}

	if len(report.TypeArgOnlyPaths) > 0 {
		fmt.Fprintf(&b, "\n**%d** existing capability grant(s) have path(s) that differ from base only in generic type argument spelling (for example a type alias such as `os.DirEntry` versus `io/fs.DirEntry`). They are listed separately and not counted as new paths.\n", len(report.TypeArgOnlyPaths))
	}

	if report.IgnoredAdded > 0 || report.IgnoredRemoved > 0 || report.IgnoredNewPaths > 0 {
		if report.IgnoredNewPaths > 0 {
			fmt.Fprintf(&b, "\nIgnored by configuration: %d added, %d removed, %d new path(s).\n", report.IgnoredAdded, report.IgnoredRemoved, report.IgnoredNewPaths)
		} else {
			fmt.Fprintf(&b, "\nIgnored by configuration: %d added, %d removed.\n", report.IgnoredAdded, report.IgnoredRemoved)
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func renderModuleSection(diffs []ModuleDiff, replaces []ModuleReplaceDiff) (string, []string) {
	if len(diffs) == 0 && len(replaces) == 0 {
		return "", nil
	}
	header := "### Module changes\n\n"
	lines := make([]string, 0, len(diffs)+len(replaces))
	for _, d := range diffs {
		path := escapeInlineCode(truncateRunes(d.Path, maxCellRunes))
		switch d.Kind {
		case ModuleUpdated:
			lines = append(lines, fmt.Sprintf("- %s: `%s` -> `%s`\n", path, escapeCodeText(d.BaseVersion), escapeCodeText(d.HeadVersion)))
		case ModuleAdded:
			lines = append(lines, fmt.Sprintf("- %s: added `%s`\n", path, escapeCodeText(d.HeadVersion)))
		case ModuleRemoved:
			lines = append(lines, fmt.Sprintf("- %s: removed `%s`\n", path, escapeCodeText(d.BaseVersion)))
		}
	}
	for _, r := range replaces {
		oldSpec := escapeInlineCode(truncateRunes(formatReplaceSpec(r.OldPath, r.OldVersion), maxCellRunes))
		switch r.Kind {
		case ModuleReplaceAdded:
			headTarget := escapeCodeText(truncateRunes(formatReplaceSpec(r.HeadNewPath, r.HeadNewVersion), maxCellRunes))
			lines = append(lines, fmt.Sprintf("- %s (replace added): `=> %s`\n", oldSpec, headTarget))
		case ModuleReplaceRemoved:
			baseTarget := escapeCodeText(truncateRunes(formatReplaceSpec(r.BaseNewPath, r.BaseNewVersion), maxCellRunes))
			lines = append(lines, fmt.Sprintf("- %s (replace removed): `=> %s`\n", oldSpec, baseTarget))
		case ModuleReplaceChanged:
			baseTarget := escapeInlineCode(truncateRunes(formatReplaceSpec(r.BaseNewPath, r.BaseNewVersion), maxCellRunes))
			headTarget := escapeInlineCode(truncateRunes(formatReplaceSpec(r.HeadNewPath, r.HeadNewVersion), maxCellRunes))
			lines = append(lines, fmt.Sprintf("- %s (replace changed): %s -> %s\n", oldSpec, baseTarget, headTarget))
		}
	}
	return header, lines
}

func formatReplaceSpec(path, version string) string {
	if version == "" {
		return path
	}
	return path + " " + version
}

const typeArgOnlyTitle = "Paths differing only in type argument spelling"

func renderCapabilityTable(title, viaHeader string, changes []CapabilityChange) (string, []string) {
	if len(changes) == 0 {
		return "", nil
	}
	header := fmt.Sprintf(
		"### %s\n\n| Severity | Capability | Package | Relation | %s |\n| :--- | :--- | :--- | :--- | :--- |\n",
		title, viaHeader,
	)
	rows := make([]string, 0, len(changes))
	for _, ch := range changes {
		sevLabel := formatSeverityBadge(ch.Severity)
		capCell := formatCapabilityCell(ch.Capability, ch.Severity)
		pkgCell := escapeTableCell(escapeInlineCode(truncateRunes(ch.PackageDir, maxCellRunes)))
		relCell := formatRelation(ch.Direct, ch.Transitive, ch.BecameDirect)
		viaCell := formatViaPackages(ch.ViaPackages)
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s |\n", sevLabel, capCell, pkgCell, relCell, viaCell))
	}
	return header, rows
}

func formatSeverityBadge(sev Severity) string {
	switch sev {
	case SeverityHigh:
		return "🔴 **HIGH**"
	case SeverityMedium:
		return "🟡 MEDIUM"
	case SeverityLow:
		return "🔵 LOW"
	default:
		return strings.ToUpper(sev.String())
	}
}

func formatCapabilityCell(cap capslock.CapabilityName, sev Severity) string {
	code := escapeTableCell(escapeInlineCode(truncateRunes(string(cap), maxCellRunes)))
	if sev == SeverityHigh {
		return "**" + code + "**"
	}
	return code
}

func formatRelation(direct, transitive, becameDirect bool) string {
	var base string
	switch {
	case direct && transitive:
		base = "direct, transitive"
	case direct:
		base = "direct"
	case transitive:
		base = "transitive"
	default:
		return "-"
	}
	if becameDirect {
		return base + " (was transitive)"
	}
	return base
}

func formatViaPackages(pkgs []string) string {
	if len(pkgs) == 0 {
		return "-"
	}
	var b strings.Builder
	used := 0
	for i, p := range pkgs {
		token := escapeTableCell(escapeInlineCode(truncateRunes(p, 128)))
		sep := ""
		if i > 0 {
			sep = ", "
		}
		n := utf8.RuneCountInString(sep) + utf8.RuneCountInString(token)
		if i > 0 && used+n+len(", ...") > maxCellRunes {
			b.WriteString(", ...")
			break
		}
		b.WriteString(sep)
		b.WriteString(token)
		used += n
	}
	return b.String()
}

type detailBlock struct {
	openTag  string
	lines    []string
	closeTag string
}

func (d detailBlock) full() string {
	var b strings.Builder
	b.WriteString(d.openTag)
	for _, line := range d.lines {
		b.WriteString(line)
	}
	b.WriteString(d.closeTag)
	return b.String()
}

func (d detailBlock) fitWithin(budget int) (string, bool) {
	if len(d.lines) == 0 {
		return "", false
	}
	overhead := utf8.RuneCountInString(d.openTag) + utf8.RuneCountInString(d.closeTag)
	firstLine := utf8.RuneCountInString(d.lines[0])
	if overhead+firstLine > budget {
		return "", false
	}
	var b strings.Builder
	b.WriteString(d.openTag)
	used := overhead
	for _, line := range d.lines {
		n := utf8.RuneCountInString(line)
		if used+n > budget {
			break
		}
		b.WriteString(line)
		used += n
	}
	b.WriteString(d.closeTag)
	return b.String(), true
}

func renderDetailsBlocks(added, newPaths, typeArgOnly []CapabilityChange) (string, []detailBlock) {
	var blocks []detailBlock
	blocks = appendGrantDetailBlocks(blocks, added, "")
	blocks = appendGrantDetailBlocks(blocks, newPaths, "new path")
	blocks = appendGrantDetailBlocks(blocks, typeArgOnly, "type argument spelling only")
	if len(blocks) == 0 {
		return "", nil
	}
	return "### Call path details\n\n", blocks
}

func appendGrantDetailBlocks(blocks []detailBlock, changes []CapabilityChange, kind string) []detailBlock {
	for _, ch := range changes {
		if len(ch.CallPaths) == 0 {
			continue
		}
		tagPrefix := strings.ToUpper(ch.Severity.String())
		if kind != "" {
			tagPrefix += ", " + kind
		}
		summary := fmt.Sprintf(
			"<details>\n<summary><code>%s</code> — <code>%s</code> (%s, %d call path(s))</summary>\n\n",
			html.EscapeString(truncateRunes(ch.PackageDir, maxCellRunes)),
			html.EscapeString(truncateRunes(string(ch.Capability), maxCellRunes)),
			tagPrefix,
			len(ch.CallPaths),
		)
		lines := make([]string, 0, len(ch.CallPaths))
		for i, cp := range ch.CallPaths {
			lines = append(lines, fmt.Sprintf("%d. %s\n", i+1, formatCallPath(cp)))
		}
		blocks = append(blocks, detailBlock{
			openTag:  summary,
			lines:    lines,
			closeTag: "\n</details>\n\n",
		})
	}
	return blocks
}

func formatCallPath(cp capslock.CallPath) string {
	if len(cp.Steps) == 0 {
		return escapeInlineCode(truncateRunes(cp.DepPath, maxCallPathRunes))
	}
	var b strings.Builder
	used := 0
	for i, step := range cp.Steps {
		entry := escapeInlineCode(truncateRunes(step.Name, 256))
		if step.Site != nil && step.Site.Filename != "" {
			entry += fmt.Sprintf(" (`%s:%d:%d`)", escapeCodeText(truncateRunes(step.Site.Filename, 128)), step.Site.Line, step.Site.Column)
		}
		sep := ""
		if i > 0 {
			sep = " -> "
		}
		n := utf8.RuneCountInString(sep) + utf8.RuneCountInString(entry)
		if i > 0 && used+n+len(" -> ...") > maxCallPathRunes {
			b.WriteString(" -> ...")
			break
		}
		b.WriteString(sep)
		b.WriteString(entry)
		used += n
	}
	return b.String()
}

func escapeInlineCode(s string) string {
	if !strings.ContainsRune(s, '`') {
		return "`" + s + "`"
	}
	return "`` " + strings.ReplaceAll(s, "``", "` `") + " ``"
}

func escapeCodeText(s string) string {
	return strings.ReplaceAll(s, "`", "'")
}

func escapeTableCell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	const ellipsis = "..."
	if max <= len(ellipsis) {
		return string([]rune(s)[:max])
	}
	runes := []rune(s)
	return string(runes[:max-len(ellipsis)]) + ellipsis
}
