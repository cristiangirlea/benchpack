package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/compare"
)

// These tests use the synthetic People Index fixtures under examples/.
// Nothing in them was measured.

const varyWorkers = "dimensions.worker_count"

func example(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "people-index", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func mutate(t *testing.T, data []byte, change func(*bundle.Bundle)) []byte {
	t.Helper()
	b, err := bundle.Parse(data)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	change(b)
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return out
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	out, err := JSON(v)
	if err != nil {
		t.Fatalf("render json: %v", err)
	}
	return out
}

func wantContains(t *testing.T, doc []byte, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(string(doc), fragment) {
			t.Errorf("output does not contain %q\n---\n%s", fragment, doc)
		}
	}
}

func TestRepeatValuesVisible(t *testing.T) {
	c := compare.Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)
	md := ComparisonMarkdown(c)

	wantContains(t, md,
		"- Verdict: **comparable**",
		// Every repeat of the summarised metric, labelled by run.
		"r1=30000, r2=30500, r3=29500",
		"r1=14000, r3=14500, r4=13500",
		// Every run row, including the failed one with its partial timings.
		"| r1 | measured | match | 4000 | 6000 | 20000 | 30000 | - |",
		"| r2 | measured | match | 4100 | 6100 | 20300 | 30500 | - |",
		"| r3 | measured | match | 3900 | 5900 | 19700 | 29500 | - |",
		"| r2 | failed | not_recorded | 4050 | 2050 | unknown | unknown |",
		"| r4 | measured | match | 3900 | 2000 | 7600 | 13500 | - |",
		// The changed dimension is named with both values.
		"- Changed dimension: `dimensions.worker_count` from `1` to `3`",
		"| dimensions.worker_count | 1 | 3 | yes |",
		"| total | ms |",
		"| 30000 | 14000 | 0.4667 |",
	)

	js := mustJSON(t, c)
	var decoded struct {
		Verdict string `json:"verdict"`
		Metrics []struct {
			Metric   string `json:"metric"`
			Baseline struct {
				Values []struct {
					RunID string   `json:"run_id"`
					Value *float64 `json:"value"`
				} `json:"values"`
			} `json:"baseline"`
		} `json:"metrics"`
		Candidate struct {
			Runs []struct {
				RunID  string `json:"run_id"`
				Status string `json:"status"`
			} `json:"runs"`
		} `json:"candidate"`
	}
	if err := json.Unmarshal(js, &decoded); err != nil {
		t.Fatalf("result JSON does not parse: %v", err)
	}
	if decoded.Verdict != compare.VerdictComparable {
		t.Fatalf("verdict in JSON = %q", decoded.Verdict)
	}
	if len(decoded.Metrics) != 4 || len(decoded.Metrics[3].Baseline.Values) != 3 {
		t.Fatalf("every repeat value must be present in JSON: %+v", decoded.Metrics)
	}
	if got := *decoded.Metrics[3].Baseline.Values[1].Value; got != 30500 {
		t.Fatalf("second repeat of total = %v, want 30500", got)
	}
	if len(decoded.Candidate.Runs) != 4 || decoded.Candidate.Runs[1].Status != bundle.StatusFailed {
		t.Fatalf("failed run must be retained in JSON: %+v", decoded.Candidate.Runs)
	}
}

func TestCorrectnessFailureNeverRendersARatio(t *testing.T) {
	c := compare.Compare(example(t, "one-worker.json"), example(t, "three-workers-output-mismatch.json"), varyWorkers)
	md := ComparisonMarkdown(c)

	wantContains(t, md,
		"- Verdict: **correctness_failure**",
		"`output_mismatch`",
		"Not compared.",
		// The wrong run stays on record, marked as a mismatch.
		"| r2 | measured | mismatch | 3950 | 1900 | 6150 | 12000 | - |",
	)
	for _, forbidden := range []string{"Median ratio", "speedup", "faster"} {
		if strings.Contains(strings.ToLower(string(md)), strings.ToLower(forbidden)) {
			t.Errorf("a correctness failure must not mention %q\n---\n%s", forbidden, md)
		}
	}
	wantContains(t, mustJSON(t, c), `"verdict": "correctness_failure"`, `"metrics": []`)
}

func TestNotComparableRendersNoMetrics(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Workload.Settings["es_number_of_replicas"] = "1"
	})
	c := compare.Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	md := ComparisonMarkdown(c)

	wantContains(t, md,
		"- Verdict: **not_comparable**",
		"| workload.settings.es_number_of_replicas | 0 | 1 | no |",
		"| dimensions.worker_count | 1 | 3 | yes |",
		"Not compared.",
	)
	if strings.Contains(string(md), "Median ratio") {
		t.Errorf("non-comparable bundles must not render a ratio\n---\n%s", md)
	}
	// Raw runs of both sides are still shown.
	wantContains(t, md, "| r1 | measured | match | 4000 | 6000 | 20000 | 30000 | - |")
}

func TestNamedDimensionWithOtherDifferencesDoesNotClaimIdentical(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Workload.Settings["es_number_of_replicas"] = "1"
	})
	c := compare.Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	if c.Varied == nil {
		t.Fatal("the named dimension differs on both sides and must be recorded")
	}
	md := ComparisonMarkdown(c)

	wantContains(t, md,
		"- Verdict: **not_comparable**",
		"- Changed dimension: `dimensions.worker_count` from `1` to `3`; 1 other component also differs and was not named (see Differing components)",
		"| workload.settings.es_number_of_replicas | 0 | 1 | no |",
		"Not compared.",
	)
	if strings.Contains(string(md), "every other component is identical") {
		t.Errorf("a pair with an unnamed difference must not be described as otherwise identical\n---\n%s", md)
	}

	// The JSON verdict and the withholding of metrics are unchanged.
	wantContains(t, mustJSON(t, c), `"verdict": "not_comparable"`, `"metrics": []`)

	// A clean one-dimension change still says so.
	clean := compare.Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)
	wantContains(t, ComparisonMarkdown(clean),
		"- Changed dimension: `dimensions.worker_count` from `1` to `3`; every other component is identical",
	)
}

func TestNamedDimensionWithDirtySourcesDoesNotClaimIdentical(t *testing.T) {
	// Both sides are dirty, so source.dirty itself does not differ and the
	// named dimension is the only recorded difference.
	dirty := func(b *bundle.Bundle) { b.Source.Dirty = true }
	c := compare.Compare(
		mutate(t, example(t, "one-worker.json"), dirty),
		mutate(t, example(t, "three-workers.json"), dirty),
		varyWorkers,
	)
	if c.Varied == nil || len(c.Differences) != 1 || !c.Differences[0].Declared {
		t.Fatalf("want only the named difference, got varied %+v, differences %+v", c.Varied, c.Differences)
	}
	md := ComparisonMarkdown(c)

	wantContains(t, md,
		"- Verdict: **not_comparable**",
		"- Changed dimension: `dimensions.worker_count` from `1` to `3`; no other recorded component differs, but comparability is not established (see Reasons)",
		"- `dirty_source`: ",
		"Not compared.",
	)
	if strings.Contains(string(md), "every other component is identical") {
		t.Errorf("dirty sources must not be described as otherwise identical\n---\n%s", md)
	}
}

func TestMissingMeasurementRendersUnknownNotZero(t *testing.T) {
	data := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		delete(b.Runs[1].Metrics, "phase_transform")
	})
	v := BuildValidation(data, nil)
	if !v.Valid {
		t.Fatalf("a missing value must not invalidate the bundle: %+v", v.Findings)
	}

	md := ValidationMarkdown(v)
	wantContains(t, md,
		"- Result: **valid**",
		"| r2 | measured | match | 4100 | unknown | 20300 | 30500 | - |",
		"unknown_measurement",
	)
	if strings.Contains(string(md), "| 4100 | 0 |") {
		t.Errorf("missing value rendered as zero\n---\n%s", md)
	}

	var decoded struct {
		Runs []struct {
			Values []struct {
				Metric string   `json:"metric"`
				Known  bool     `json:"known"`
				Value  *float64 `json:"value"`
			} `json:"values"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(mustJSON(t, v), &decoded); err != nil {
		t.Fatal(err)
	}
	missing := decoded.Runs[1].Values[1]
	if missing.Metric != "phase_transform" || missing.Known || missing.Value != nil {
		t.Fatalf("missing value must be null/unknown in JSON, got %+v", missing)
	}
}

func TestValidationReportsInvalidDocuments(t *testing.T) {
	data := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		b.Workload.FixtureDigest = "sha256:short"
		b.Runs[2].RunID = "r1"
	})
	v := BuildValidation(data, nil)
	if v.Valid {
		t.Fatal("bundle with a bad digest and a duplicate run was reported valid")
	}
	if v.Fingerprint != "" {
		t.Fatalf("an invalid bundle must not get a comparison fingerprint, got %s", v.Fingerprint)
	}
	md := ValidationMarkdown(v)
	wantContains(t, md, "- Result: **invalid**", "| error | invalid_digest |", "| error | duplicate_run |")
	// Runs are still listed for an invalid document.
	wantContains(t, md, "| r1 | measured | match | 4000 | 6000 | 20000 | 30000 | - |")

	garbage := BuildValidation([]byte("{"), nil)
	if garbage.Valid || len(garbage.Findings) != 1 || garbage.Findings[0].Code != "invalid_document" {
		t.Fatalf("unparseable input must yield one invalid_document finding, got %+v", garbage.Findings)
	}
	wantContains(t, mustJSON(t, garbage), `"valid": false`, `"runs": []`)
}

func TestValidationArtifactStatus(t *testing.T) {
	marker := filepath.Join("..", "..", "examples", "people-index", "artifacts", "synthetic-marker.txt")

	verified := BuildValidation(example(t, "one-worker.json"), map[string]string{"synthetic-marker": marker})
	if !verified.Valid {
		t.Fatalf("unexpected findings: %+v", verified.Findings)
	}
	wantContains(t, ValidationMarkdown(verified), "| synthetic-marker | verified |")

	unchecked := BuildValidation(example(t, "one-worker.json"), nil)
	wantContains(t, ValidationMarkdown(unchecked), "| synthetic-marker | not_verified |")

	wrong := filepath.Join(t.TempDir(), "wrong.txt")
	if err := os.WriteFile(wrong, []byte("not the declared content"), 0o600); err != nil {
		t.Fatal(err)
	}
	rejected := BuildValidation(example(t, "one-worker.json"), map[string]string{"synthetic-marker": wrong})
	if rejected.Valid {
		t.Fatal("artifact with the wrong digest was accepted")
	}
	md := ValidationMarkdown(rejected)
	wantContains(t, md, "- Result: **invalid**", "| synthetic-marker | mismatch |", "artifact_digest_mismatch")
	// Local paths must not leak into result documents.
	if strings.Contains(string(md), "wrong.txt") || strings.Contains(string(mustJSON(t, rejected)), "wrong.txt") {
		t.Error("a local artifact path leaked into a result document")
	}
}

func TestOutputsAreDeterministic(t *testing.T) {
	render := func() (cj, cm, vj, vm []byte) {
		c := compare.Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)
		v := BuildValidation(example(t, "three-workers.json"), nil)
		return mustJSON(t, c), ComparisonMarkdown(c), mustJSON(t, v), ValidationMarkdown(v)
	}
	cj1, cm1, vj1, vm1 := render()
	for i := 0; i < 20; i++ {
		cj2, cm2, vj2, vm2 := render()
		if !bytes.Equal(cj1, cj2) || !bytes.Equal(cm1, cm2) || !bytes.Equal(vj1, vj2) || !bytes.Equal(vm1, vm2) {
			t.Fatalf("render %d differs from the first render", i+2)
		}
	}
	for name, doc := range map[string][]byte{"comparison json": cj1, "comparison markdown": cm1, "validation json": vj1, "validation markdown": vm1} {
		if len(doc) == 0 || doc[len(doc)-1] != '\n' {
			t.Errorf("%s must end with a newline", name)
		}
	}
}

func TestComparisonStatesItsScope(t *testing.T) {
	c := compare.Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)
	wantContains(t, ComparisonMarkdown(c), "- Scope: "+compare.ScopeStatement)
	wantContains(t, mustJSON(t, c), `"scope": "Describes only the runs listed in these two documents.`)
}

func TestMarkdownEscapesTableCells(t *testing.T) {
	data := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Runs[1].Reason = "pipe | and\nnewline"
	})
	md := ValidationMarkdown(BuildValidation(data, nil))
	wantContains(t, md, `pipe \| and newline |`)
}
