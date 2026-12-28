package report

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/compare"
)

func TestEvenMedianAndRatioReporting(t *testing.T) {
	// Use two measured runs and vary only the observed total.
	evidence := func(a, b float64) []byte {
		return mutate(t, example(t, "one-worker.json"), func(doc *bundle.Bundle) {
			doc.Measurement.RepeatCount = 2
			doc.Runs = doc.Runs[:2]
			doc.Runs[0].Metrics["total"] = &a
			doc.Runs[1].Metrics["total"] = &b
		})
	}
	const large = math.MaxFloat64
	const tiny = math.SmallestNonzeroFloat64
	for _, tc := range []struct {
		name                   string
		a, b, median, baseline float64
		unknownReason          string
	}{
		{"large", large, large, large, large, ""},
		{"negative", -large, -large / 2, -large/2 - large/4, -large, ""},
		{"opposite signs", -large, large, 0, 1, ""},
		{"subnormal", tiny, tiny, tiny, tiny, ""},
		{"positive overflow", large, large, large, tiny, "finite float64 range"},
		{"negative overflow", -large, -large, -large, tiny, "finite float64 range"},
		{"zero baseline", 1, 3, 2, 0, "baseline median is zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := compare.Compare(evidence(tc.baseline, tc.baseline), evidence(tc.a, tc.b), "")
			if c.Verdict != compare.VerdictComparable {
				t.Fatalf("verdict %s: %+v", c.Verdict, c.Reasons)
			}
			data, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range c.Metrics {
				if m.Metric != "total" {
					continue
				}
				if m.Baseline.Median == nil || *m.Baseline.Median != tc.baseline ||
					m.Candidate.Median == nil || *m.Candidate.Median != tc.median ||
					m.Candidate.Known != 2 || m.Candidate.Unknown != 0 {
					t.Fatalf("unexpected samples: %+v", m)
				}
				if tc.unknownReason == "" {
					if m.MedianRatio == nil || *m.MedianRatio != tc.median/tc.baseline {
						t.Fatalf("unexpected ratio: %+v", m)
					}
				} else if m.MedianRatio != nil || !bytes.Contains(data, []byte(`"median_ratio_candidate_over_baseline":null`)) ||
					!bytes.Contains(ComparisonMarkdown(c), []byte("| unknown | ratio unknown:")) ||
					!bytes.Contains(ComparisonMarkdown(c), []byte(tc.unknownReason)) {
					t.Fatalf("unexpected unknown ratio report: %+v", m)
				}
				return
			}
			t.Fatal("missing total metric")
		})
	}
}

// Partial samples must retain their caveat even when the ratio overflows.
// An unrelated metric in the same report must still have its ordinary ratio.
func TestPartialSampleRatioNotes(t *testing.T) {
	four := 4.0
	const partial = "some measured runs have no value for this metric; medians cover the known values only"
	for _, tc := range []struct {
		name      string
		base, end float64
		ratio     *float64
		note      string
	}{
		{"overflow", .125, 1e308, nil, "ratio unknown: the median ratio exceeds the finite float64 range; " + partial},
		{"ordinary", .125, .5, &four, partial},
		{"zero baseline", 0, .5, nil, "ratio unknown: the baseline median is zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := func(v float64) []byte {
				return mutate(t, example(t, "one-worker.json"), func(doc *bundle.Bundle) {
					doc.Runs[0].Metrics["total"] = &v
					doc.Runs[1].Metrics["total"] = nil
					doc.Runs[2].Metrics["total"] = &v
				})
			}
			c := compare.Compare(evidence(tc.base), evidence(tc.end), "")
			if c.Verdict != compare.VerdictComparable {
				t.Fatalf("verdict %q: %+v", c.Verdict, c.Reasons)
			}
			var decoded compare.Comparison
			data := mustJSON(t, c)
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatal(err)
			}
			total, read := false, false
			for _, m := range decoded.Metrics {
				switch m.Metric {
				case "total":
					total = true
					for i, s := range []compare.Sample{m.Baseline, m.Candidate} {
						want := []float64{tc.base, tc.end}[i]
						if s.Known != 2 || s.Unknown != 1 || s.Min == nil || *s.Min != want ||
							s.Median == nil || *s.Median != want || s.Max == nil || *s.Max != want ||
							len(s.Values) != 3 || s.Values[1].RunID != "r2" ||
							s.Values[1].Known || s.Values[1].Value != nil {
							t.Fatalf("partial sample %d: %+v", i, s)
						}
					}
					if (m.MedianRatio == nil) != (tc.ratio == nil) ||
						(tc.ratio != nil && *m.MedianRatio != *tc.ratio) || m.Note != tc.note {
						t.Fatalf("total ratio/note: %+v", m)
					}
				case "phase_read":
					read = true
					if m.MedianRatio == nil || *m.MedianRatio != 1 || m.Note != "" {
						t.Fatalf("unaffected metric: %+v", m)
					}
				}
			}
			if !total || !read {
				t.Fatal("missing metric")
			}
			ratioText := "unknown"
			if tc.ratio != nil {
				ratioText = "4.0000"
			}
			var totalRow, readRow string
			for _, line := range strings.Split(string(ComparisonMarkdown(c)), "\n") {
				if strings.HasPrefix(line, "| total |") {
					totalRow = line
				}
				if strings.HasPrefix(line, "| phase_read |") {
					readRow = line
				}
			}
			if !strings.Contains(totalRow, "r2=unknown") ||
				!strings.Contains(totalRow, "| "+ratioText+" | "+tc.note+" |") ||
				!strings.Contains(readRow, "| 1.0000 |") {
				t.Fatalf("unexpected markdown: %q, %q", totalRow, readRow)
			}
		})
	}
}
