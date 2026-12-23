package report

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/compare"
)

var cellEscaper = strings.NewReplacer("|", "\\|", "\r\n", " ", "\n", " ", "\r", " ")

func cell(s string) string {
	if s == "" {
		return "-"
	}
	return cellEscaper.Replace(s)
}

func code(s string) string {
	if s == "" {
		return "-"
	}
	return "`" + strings.ReplaceAll(s, "`", "'") + "`"
}

func row(w *strings.Builder, cells []string) {
	w.WriteString("|")
	for _, c := range cells {
		w.WriteString(" ")
		w.WriteString(cell(c))
		w.WriteString(" |")
	}
	w.WriteString("\n")
}

func separator(w *strings.Builder, columns int) {
	w.WriteString("|")
	for i := 0; i < columns; i++ {
		w.WriteString(" --- |")
	}
	w.WriteString("\n")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func valueCell(status string, mv bundle.MetricValue) string {
	if mv.Known && mv.Value != nil {
		return bundle.FormatNumber(*mv.Value)
	}
	if status == bundle.StatusNotRun {
		return "not run"
	}
	return "unknown"
}

func numberOrUnknown(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return bundle.FormatNumber(*v)
}

func runCountsLine(c bundle.RunCounts) string {
	line := fmt.Sprintf("%d measured, %d failed, %d not run", c.Measured, c.Failed, c.NotRun)
	if c.Other > 0 {
		line += fmt.Sprintf(", %d with an invalid status", c.Other)
	}
	return line
}

func runsTable(w *strings.Builder, runs []bundle.RunView) {
	if len(runs) == 0 {
		w.WriteString("No runs recorded.\n")
		return
	}
	header := []string{"Run", "Status", "Output"}
	for _, mv := range runs[0].Values {
		header = append(header, mv.Metric+" ("+mv.Unit+")")
	}
	header = append(header, "Reason")
	row(w, header)
	separator(w, len(header))
	for _, r := range runs {
		cells := []string{r.RunID, r.Status, r.OutputStatus}
		for _, mv := range r.Values {
			cells = append(cells, valueCell(r.Status, mv))
		}
		cells = append(cells, r.Reason)
		row(w, cells)
	}
}

func findingsTable(w *strings.Builder, findings []bundle.Finding) {
	if len(findings) == 0 {
		w.WriteString("None.\n")
		return
	}
	row(w, []string{"Severity", "Code", "Path", "Message"})
	separator(w, 4)
	for _, f := range findings {
		row(w, []string{f.Severity, f.Code, f.Path, f.Message})
	}
}

func provenanceLines(w *strings.Builder, p bundle.Provenance) {
	fmt.Fprintf(w, "- Collector: %s\n", cell(p.Collector))
	fmt.Fprintf(w, "- Collected at: %s\n", cell(p.CollectedAt))
	fmt.Fprintf(w, "- Notes: %s\n", cell(p.Notes))
}

// ValidationMarkdown renders a validation result document.
func ValidationMarkdown(v *Validation) []byte {
	w := &strings.Builder{}
	fmt.Fprintf(w, "# BenchPack validation: %s\n\n", code(v.BundleID))
	if v.Valid {
		w.WriteString("- Result: **valid**\n")
	} else {
		w.WriteString("- Result: **invalid**\n")
	}
	fmt.Fprintf(w, "- Synthetic: %s\n", yesNo(v.Synthetic))
	fmt.Fprintf(w, "- Input sha256: %s\n", code(v.InputSHA256))
	fmt.Fprintf(w, "- Comparison fingerprint: %s\n", code(v.Fingerprint))
	fmt.Fprintf(w, "- Runs: %s\n", runCountsLine(v.RunCounts))

	w.WriteString("\n## Findings\n\n")
	findingsTable(w, v.Findings)

	w.WriteString("\n## Artifacts\n\n")
	if len(v.Artifacts) == 0 {
		w.WriteString("None declared.\n")
	} else {
		row(w, []string{"Name", "Status", "Declared", "Actual"})
		separator(w, 4)
		for _, a := range v.Artifacts {
			row(w, []string{a.Name, a.Status, code(a.Declared), code(a.Actual)})
		}
	}

	w.WriteString("\n## Runs\n\n")
	runsTable(w, v.Runs)

	w.WriteString("\n## Provenance\n\n")
	provenanceLines(w, v.Provenance)

	w.WriteString("\n## Fingerprint components\n\n")
	if len(v.Components) == 0 {
		w.WriteString("None.\n")
	} else {
		row(w, []string{"Component", "Value"})
		separator(w, 2)
		for _, c := range v.Components {
			row(w, []string{c.Key, c.Value})
		}
	}
	return []byte(w.String())
}

func verdictExplanation(verdict string) string {
	switch verdict {
	case compare.VerdictComparable:
		return "Both bundles describe the same experiment apart from any named dimension, and every measured run produced the expected output."
	case compare.VerdictNotComparable:
		return "The bundles cannot be treated as the same experiment apart from one named dimension; the reasons are listed below. No metric is compared."
	case compare.VerdictCorrectnessFailure:
		return "At least one measured run produced the wrong output. This is a correctness failure: no metric is compared and no performance conclusion can be drawn."
	case compare.VerdictInsufficientData:
		return "At least one side has no measured run, or no known value for a declared metric. No metric is compared."
	case compare.VerdictCorrectnessUnverified:
		return "At least one measured run records no output, so correctness is unverified. No metric is compared."
	case compare.VerdictInvalidInput:
		return "At least one input document failed validation. No metric is compared."
	default:
		return ""
	}
}

func sampleValues(s compare.Sample) string {
	if len(s.Values) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(s.Values))
	for _, v := range s.Values {
		parts = append(parts, v.RunID+"="+numberOrUnknown(v.Value))
	}
	return strings.Join(parts, ", ")
}

func sideSection(w *strings.Builder, title string, s compare.Side) {
	fmt.Fprintf(w, "\n## %s: %s\n\n", title, code(s.BundleID))
	fmt.Fprintf(w, "- Valid: %s\n", yesNo(s.Valid))
	fmt.Fprintf(w, "- Synthetic: %s\n", yesNo(s.Synthetic))
	fmt.Fprintf(w, "- Input sha256: %s\n", code(s.InputSHA256))
	fmt.Fprintf(w, "- Comparison fingerprint: %s\n", code(s.Fingerprint))
	fmt.Fprintf(w, "- Fixed fingerprint: %s\n", code(s.FixedFingerprint))
	fmt.Fprintf(w, "- Runs: %s\n", runCountsLine(s.RunCounts))
	provenanceLines(w, s.Provenance)
	w.WriteString("\n### Runs\n\n")
	runsTable(w, s.Runs)
	w.WriteString("\n### Findings\n\n")
	findingsTable(w, s.Findings)
}

// otherComponents describes the components besides the named dimension. It
// claims they are identical only when no difference outside the named
// dimension was recorded and the pair was not rejected for another reason: two
// dirty working trees record equal components without identifying the code.
func otherComponents(verdict string, differences []compare.Difference) string {
	other := 0
	for _, d := range differences {
		if !d.Declared {
			other++
		}
	}
	switch {
	case other == 0 && verdict == compare.VerdictNotComparable:
		return "no other recorded component differs, but comparability is not established (see Reasons)"
	case other == 0:
		return "every other component is identical"
	case other == 1:
		return "1 other component also differs and was not named (see Differing components)"
	default:
		return fmt.Sprintf("%d other components also differ and were not named (see Differing components)", other)
	}
}

// ComparisonMarkdown renders a comparison result document.
func ComparisonMarkdown(c *compare.Comparison) []byte {
	w := &strings.Builder{}
	w.WriteString("# BenchPack comparison\n\n")
	fmt.Fprintf(w, "- Verdict: **%s**\n", c.Verdict)
	fmt.Fprintf(w, "- Meaning: %s\n", verdictExplanation(c.Verdict))
	fmt.Fprintf(w, "- Baseline: %s\n", code(c.Baseline.BundleID))
	fmt.Fprintf(w, "- Candidate: %s\n", code(c.Candidate.BundleID))
	if c.Varied != nil {
		fmt.Fprintf(w, "- Changed dimension: %s from %s to %s; %s\n", code(c.Varied.Key), code(c.Varied.Baseline), code(c.Varied.Candidate), otherComponents(c.Verdict, c.Differences))
	} else {
		w.WriteString("- Changed dimension: none accepted\n")
	}
	fmt.Fprintf(w, "- Scope: %s\n", c.Scope)

	w.WriteString("\n## Reasons\n\n")
	if len(c.Reasons) == 0 {
		w.WriteString("None.\n")
	} else {
		for _, r := range c.Reasons {
			fmt.Fprintf(w, "- %s: %s\n", code(r.Code), r.Message)
		}
	}

	w.WriteString("\n## Differing components\n\n")
	if len(c.Differences) == 0 {
		w.WriteString("None.\n")
	} else {
		row(w, []string{"Component", "Baseline", "Candidate", "Named as changed"})
		separator(w, 4)
		for _, d := range c.Differences {
			row(w, []string{d.Key, d.Baseline, d.Candidate, yesNo(d.Declared)})
		}
	}

	w.WriteString("\n## Metrics\n\n")
	if len(c.Metrics) == 0 {
		w.WriteString("Not compared.\n")
	} else {
		w.WriteString("Values come from measured runs only. Medians describe the listed values and nothing else.\n\n")
		row(w, []string{"Metric", "Unit", "Baseline values", "Candidate values", "Baseline median", "Candidate median", "Median ratio (candidate/baseline)", "Note"})
		separator(w, 8)
		for _, m := range c.Metrics {
			ratio := "unknown"
			if m.MedianRatio != nil {
				ratio = strconv.FormatFloat(*m.MedianRatio, 'f', 4, 64)
			}
			row(w, []string{
				m.Metric,
				m.Unit,
				sampleValues(m.Baseline),
				sampleValues(m.Candidate),
				numberOrUnknown(m.Baseline.Median),
				numberOrUnknown(m.Candidate.Median),
				ratio,
				m.Note,
			})
		}
	}

	sideSection(w, "Baseline", c.Baseline)
	sideSection(w, "Candidate", c.Candidate)
	return []byte(w.String())
}
