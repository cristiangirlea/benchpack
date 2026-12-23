package report

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/cristiangirlea/benchpack/internal/manifest"
)

const unknown = "unknown"

func summaryExplanation(verdict string) string {
	switch verdict {
	case manifest.VerdictComplete:
		return "Every declared bundle was supplied and is valid, and every measured run has the expected output and a value for every metric."
	case manifest.VerdictIncomplete:
		return "Nothing supplied is invalid or wrong, but some declared evidence is unknown."
	case manifest.VerdictCorrectnessFailure:
		return "At least one measured run produced the wrong output. No metric of that bundle is summarised."
	case manifest.VerdictInvalidInput:
		return "The manifest or a supplied document was rejected; see the findings."
	default:
		return ""
	}
}

func codeOrUnknown(s *string) string {
	if s == nil {
		return unknown
	}
	return code(*s)
}

func dimensionsCell(dimensions map[string]string) string {
	parts := make([]string, 0, len(dimensions))
	for k, v := range dimensions {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// SummaryMarkdown renders a manifest summary document.
func SummaryMarkdown(s *manifest.Summary) []byte {
	w := &strings.Builder{}
	fmt.Fprintf(w, "# BenchPack summary: %s\n\n", code(s.ManifestID))
	fmt.Fprintf(w, "- Verdict: **%s**\n", s.Verdict)
	fmt.Fprintf(w, "- Meaning: %s\n", summaryExplanation(s.Verdict))
	fmt.Fprintf(w, "- Description: %s\n", cell(s.Description))
	fmt.Fprintf(w, "- Manifest sha256: %s\n", code(s.ManifestSHA256))
	if t := s.Totals; t != nil {
		fmt.Fprintf(w, "- Bundles: %d declared; %d complete, %d incomplete, %d correctness failure, %d invalid, %d unknown\n",
			t.Declared, t.Complete, t.Incomplete, t.CorrectnessFailure, t.Invalid, t.Unknown)
	} else {
		w.WriteString("- Bundles: unknown\n")
	}
	fmt.Fprintf(w, "- Scope: %s\n", s.Scope)

	w.WriteString("\n## Manifest findings\n\n")
	findingsTable(w, s.Findings)

	w.WriteString("\n## Bundles\n\n")
	if len(s.Bundles) == 0 {
		w.WriteString("Not checked.\n")
		return []byte(w.String())
	}
	row(w, []string{"Bundle", "Status", "Digest", "Synthetic", "Workload", "Dimensions", "Runs", "Measured outputs"})
	separator(w, 8)
	for _, e := range s.Bundles {
		cells := []string{e.BundleID, e.Status, e.DigestStatus, unknown, unknown, unknown, unknown, unknown}
		if ev := e.Evidence; ev != nil {
			o := ev.OutputCounts
			cells = append(cells[:3],
				yesNo(ev.Synthetic),
				ev.Workload,
				dimensionsCell(ev.Dimensions),
				runCountsLine(ev.RunCounts),
				fmt.Sprintf("%d match, %d mismatch, %d not recorded", o.Match, o.Mismatch, o.NotRecorded),
			)
		}
		row(w, cells)
	}

	w.WriteString("\n## Identity\n\n")
	row(w, []string{"Bundle", "Declared sha256", "Supplied sha256", "Comparison fingerprint"})
	separator(w, 4)
	for _, e := range s.Bundles {
		fingerprint := unknown
		if e.Evidence != nil {
			fingerprint = code(e.Evidence.Fingerprint)
		}
		row(w, []string{e.BundleID, codeOrUnknown(e.DeclaredSHA256), codeOrUnknown(e.InputSHA256), fingerprint})
	}

	w.WriteString("\n## Metrics\n\n")
	w.WriteString("Values come from measured runs only. Each row describes one bundle and nothing else.\n\n")
	row(w, []string{"Bundle", "Metric", "Unit", "Values", "Unknown values", "Min", "Median", "Max", "Note"})
	separator(w, 9)
	for _, e := range s.Bundles {
		if e.Evidence == nil {
			row(w, []string{e.BundleID, unknown, unknown, unknown, unknown, unknown, unknown, unknown, "no accepted document"})
			continue
		}
		if e.Evidence.MetricsNote != "" {
			row(w, []string{e.BundleID, "", "", "", "", "", "", "", e.Evidence.MetricsNote})
			continue
		}
		for _, m := range e.Evidence.Metrics {
			row(w, []string{
				e.BundleID,
				m.Metric,
				m.Unit,
				sampleValues(m.Sample),
				strconv.Itoa(m.Sample.Unknown),
				numberOrUnknown(m.Sample.Min),
				numberOrUnknown(m.Sample.Median),
				numberOrUnknown(m.Sample.Max),
				"",
			})
		}
	}

	w.WriteString("\n## Bundle findings\n\n")
	total := 0
	for _, e := range s.Bundles {
		total += len(e.Findings)
	}
	if total == 0 {
		w.WriteString("None.\n")
		return []byte(w.String())
	}
	row(w, []string{"Bundle", "Severity", "Code", "Path", "Message"})
	separator(w, 5)
	for _, e := range s.Bundles {
		for _, f := range e.Findings {
			row(w, []string{e.BundleID, f.Severity, f.Code, f.Path, f.Message})
		}
	}
	return []byte(w.String())
}
