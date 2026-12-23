package compare

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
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

// mutate parses a fixture, applies a change and re-encodes it.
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

func hasReason(c *Comparison, code string) bool {
	for _, r := range c.Reasons {
		if r.Code == code {
			return true
		}
	}
	return false
}

func reasonMentions(c *Comparison, text string) bool {
	for _, r := range c.Reasons {
		if strings.Contains(r.Message, text) {
			return true
		}
	}
	return false
}

func findMetric(c *Comparison, name string) *MetricComparison {
	for i := range c.Metrics {
		if c.Metrics[i].Metric == name {
			return &c.Metrics[i]
		}
	}
	return nil
}

// wantNotComparable asserts the verdict and that no metric was compared.
func wantNotComparable(t *testing.T, c *Comparison, code, mention string) {
	t.Helper()
	if c.Verdict != VerdictNotComparable {
		t.Fatalf("want %s, got %s (reasons %+v)", VerdictNotComparable, c.Verdict, c.Reasons)
	}
	if len(c.Metrics) != 0 {
		t.Fatalf("no metric may be compared for a non-comparable pair, got %d", len(c.Metrics))
	}
	if !hasReason(c, code) {
		t.Fatalf("want reason code %s, got %+v", code, c.Reasons)
	}
	if mention != "" && !reasonMentions(c, mention) {
		t.Fatalf("want a reason naming %q, got %+v", mention, c.Reasons)
	}
}

func TestExampleFixturesAreValid(t *testing.T) {
	for _, name := range []string{"one-worker.json", "three-workers.json", "three-workers-output-mismatch.json"} {
		b, err := bundle.Parse(example(t, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !b.Synthetic {
			t.Errorf("%s: fixtures must be marked synthetic", name)
		}
		findings := bundle.Validate(b)
		if bundle.HasErrors(findings) {
			t.Errorf("%s: %+v", name, findings)
		}
	}
}

func TestExampleArtifactVerifies(t *testing.T) {
	b, err := bundle.Parse(example(t, "one-worker.json"))
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join("..", "..", "examples", "people-index", "artifacts", "synthetic-marker.txt")
	checks, findings := bundle.VerifyArtifacts(b, map[string]string{"synthetic-marker": marker})
	if len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if len(checks) != 1 || checks[0].Status != bundle.ArtifactVerified {
		t.Fatalf("want the marker artifact verified, got %+v", checks)
	}
}

func TestDeclaredWorkerCountChangeIsComparable(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)
	if c.Verdict != VerdictComparable {
		t.Fatalf("want comparable, got %s (reasons %+v)", c.Verdict, c.Reasons)
	}

	if c.Varied == nil || c.Varied.Key != varyWorkers || c.Varied.Baseline != "1" || c.Varied.Candidate != "3" {
		t.Fatalf("the changed dimension must be named with both values, got %+v", c.Varied)
	}
	if len(c.Differences) != 1 || c.Differences[0].Key != varyWorkers || !c.Differences[0].Declared {
		t.Fatalf("worker_count must be the only difference, got %+v", c.Differences)
	}
	if c.Baseline.Fingerprint == c.Candidate.Fingerprint {
		t.Fatal("full fingerprints must differ when a dimension changed")
	}
	if c.Baseline.FixedFingerprint != c.Candidate.FixedFingerprint {
		t.Fatal("everything except the named dimension must be held fixed")
	}

	total := findMetric(c, "total")
	if total == nil {
		t.Fatalf("metric total missing: %+v", c.Metrics)
	}
	if total.Unit != "ms" {
		t.Fatalf("want unit ms, got %s", total.Unit)
	}
	if len(total.Baseline.Values) != 3 || total.Baseline.Known != 3 {
		t.Fatalf("baseline should list 3 measured values, got %+v", total.Baseline)
	}
	// Candidate has 4 planned repeats: 3 measured and 1 failed.
	if len(total.Candidate.Values) != 3 || total.Candidate.Known != 3 {
		t.Fatalf("candidate should list 3 measured values, got %+v", total.Candidate)
	}
	if *total.Baseline.Median != 30000 || *total.Candidate.Median != 14000 {
		t.Fatalf("unexpected medians: %v / %v", *total.Baseline.Median, *total.Candidate.Median)
	}
	if total.MedianRatio == nil || math.Abs(*total.MedianRatio-14000.0/30000.0) > 1e-12 {
		t.Fatalf("unexpected ratio: %v", total.MedianRatio)
	}
	if len(c.Metrics) != 4 {
		t.Fatalf("want all 4 declared metrics (3 phases + total), got %d", len(c.Metrics))
	}
}

func TestFailedRunAndProvenanceSurviveComparison(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), varyWorkers)

	if c.Candidate.RunCounts.Measured != 3 || c.Candidate.RunCounts.Failed != 1 {
		t.Fatalf("unexpected candidate run counts: %+v", c.Candidate.RunCounts)
	}
	if len(c.Candidate.Runs) != 4 {
		t.Fatalf("all 4 candidate runs must be retained, got %d", len(c.Candidate.Runs))
	}
	failed := c.Candidate.Runs[1]
	if failed.RunID != "r2" || failed.Status != bundle.StatusFailed || failed.Reason == "" {
		t.Fatalf("failed run not retained intact: %+v", failed)
	}
	// Its partial phase timing stays visible; its total stays unknown.
	if !failed.Values[0].Known || *failed.Values[0].Value != 4050 {
		t.Fatalf("partial metric of the failed run was lost: %+v", failed.Values[0])
	}
	if failed.Values[3].Metric != "total" || failed.Values[3].Known || failed.Values[3].Value != nil {
		t.Fatalf("failed run total must be unknown: %+v", failed.Values[3])
	}
	// The failed run must not leak into the summary.
	for _, v := range findMetric(c, "phase_read").Candidate.Values {
		if v.RunID == "r2" {
			t.Fatal("failed run entered a metric summary")
		}
	}

	if c.Baseline.Provenance.Collector == "" || c.Candidate.Provenance.Notes == "" {
		t.Fatalf("provenance was dropped: %+v / %+v", c.Baseline.Provenance, c.Candidate.Provenance)
	}
	if !bundle.ValidDigest(c.Baseline.InputSHA256) || !bundle.ValidDigest(c.Candidate.InputSHA256) {
		t.Fatal("input document digests must be recorded")
	}
	if !c.Baseline.Synthetic || !c.Candidate.Synthetic {
		t.Fatal("synthetic marker was dropped")
	}
}

func TestUndeclaredWorkerCountChangeIsNotComparable(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), "")
	wantNotComparable(t, c, "undeclared_difference", varyWorkers)
	if c.Varied != nil {
		t.Fatalf("no dimension was named, got %+v", c.Varied)
	}
}

func TestOutputMismatchIsCorrectnessFailureNotAResult(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "three-workers-output-mismatch.json"), varyWorkers)
	if c.Verdict != VerdictCorrectnessFailure {
		t.Fatalf("want correctness_failure, got %s (reasons %+v)", c.Verdict, c.Reasons)
	}
	if len(c.Metrics) != 0 {
		t.Fatalf("a correctness failure must not produce any metric comparison, got %+v", c.Metrics)
	}
	if !hasReason(c, "output_mismatch") || !reasonMentions(c, `"r2"`) {
		t.Fatalf("the mismatching run must be named, got %+v", c.Reasons)
	}
	// The wrong run is still on record.
	if c.Candidate.Runs[1].OutputStatus != bundle.OutputMismatch {
		t.Fatalf("mismatching run must be retained and marked: %+v", c.Candidate.Runs[1])
	}
}

func TestOutputCountMismatchAloneIsCorrectnessFailure(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		wrong := int64(49999)
		b.Runs[0].Output.Count = &wrong // digest left equal on purpose
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	if c.Verdict != VerdictCorrectnessFailure || len(c.Metrics) != 0 {
		t.Fatalf("want correctness_failure with no metrics, got %s / %d metrics", c.Verdict, len(c.Metrics))
	}
}

func TestMissingOutputIsUnverifiedNotAResult(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Runs[0].Output = nil
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	if c.Verdict != VerdictCorrectnessUnverified || len(c.Metrics) != 0 {
		t.Fatalf("want correctness_unverified with no metrics, got %s / %d metrics", c.Verdict, len(c.Metrics))
	}
}

func TestIncompatibleConfigsNotComparable(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Workload.ConfigDigest = "sha256:" + strings.Repeat("0badc0de", 8)
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	wantNotComparable(t, c, "undeclared_difference", "workload.config_digest")
}

func TestChangedInputNotComparable(t *testing.T) {
	cases := map[string]func(*bundle.Bundle){
		"workload.fixture_digest": func(b *bundle.Bundle) {
			b.Workload.FixtureDigest = "sha256:" + strings.Repeat("0badc0de", 8)
		},
		"workload.settings.dataset_seed": func(b *bundle.Bundle) {
			b.Workload.Settings["dataset_seed"] = "20260102"
		},
		"workload.settings.dataset_shape": func(b *bundle.Bundle) {
			b.Workload.Settings["dataset_shape"] = "100000 synthetic person documents, 14 fields each"
		},
		"expected_output.count": func(b *bundle.Bundle) {
			more := int64(50001)
			b.ExpectedOutput.Count = &more
		},
		"source.commit": func(b *bundle.Bundle) {
			b.Source.Commit = strings.Repeat("f", 40)
		},
	}
	for key, change := range cases {
		t.Run(key, func(t *testing.T) {
			candidate := mutate(t, example(t, "three-workers.json"), change)
			c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
			wantNotComparable(t, c, "undeclared_difference", key)
		})
	}
}

func TestChangedElasticsearchSettingsNotComparable(t *testing.T) {
	for _, key := range []string{"es_number_of_replicas", "es_number_of_shards", "es_refresh_interval"} {
		t.Run(key, func(t *testing.T) {
			candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
				b.Workload.Settings[key] = "5"
			})
			c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
			wantNotComparable(t, c, "undeclared_difference", "workload.settings."+key)
		})
	}
}

func TestUnitsMismatchRejected(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		for i := range b.Measurement.Metrics {
			if b.Measurement.Metrics[i].Name == "total" {
				b.Measurement.Metrics[i].Unit = "s"
			}
		}
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	wantNotComparable(t, c, "unit_mismatch", "measurement.metrics.total.unit")
}

func TestMeasurementBoundaryChangeNotComparable(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Measurement.Boundary = "starts at process launch; includes cluster start-up"
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	wantNotComparable(t, c, "undeclared_difference", "measurement.boundary")
}

func TestUndeclaredDimensionNotComparable(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Dimensions["bulk_concurrency"] = "2"
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	wantNotComparable(t, c, "undeclared_dimension", "dimensions.bulk_concurrency")
}

func TestSecondChangedDimensionNotComparable(t *testing.T) {
	// Both sides declare the extra dimension, but with different values:
	// two things changed while only one was named.
	baseline := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		b.Dimensions["bulk_concurrency"] = "1"
	})
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Dimensions["bulk_concurrency"] = "2"
	})
	c := Compare(baseline, candidate, varyWorkers)
	wantNotComparable(t, c, "undeclared_difference", "dimensions.bulk_concurrency")
}

func TestChangedResourceCapNotComparable(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		limit := 32.0
		b.ResourceCaps[1].Limit = &limit
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	wantNotComparable(t, c, "undeclared_difference", "resource_caps.memory")
}

func TestOnlyDimensionsOrEnvironmentMayBeVaried(t *testing.T) {
	candidate := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		b.BundleID = "people-index-synthetic-w1-replicas"
		b.Workload.Settings["es_number_of_replicas"] = "1"
	})
	c := Compare(example(t, "one-worker.json"), candidate, "workload.settings.es_number_of_replicas")
	wantNotComparable(t, c, "vary_not_permitted", "")
	if c.Varied != nil {
		t.Fatalf("a non-variable component must not be accepted as the changed dimension: %+v", c.Varied)
	}
}

func TestNamedDimensionMustActuallyDiffer(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "one-worker.json"), varyWorkers)
	wantNotComparable(t, c, "varied_dimension_unchanged", "")
}

func TestNamedDimensionMustExistOnBothSides(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "three-workers.json"), "dimensions.shard_count")
	wantNotComparable(t, c, "varied_dimension_missing", "")
}

func TestDeclaredHostClassChangeIsComparable(t *testing.T) {
	candidate := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		b.BundleID = "people-index-synthetic-w1-otherhost"
		b.Environment.HostClass = "synthetic-16vcpu-64gib"
	})
	c := Compare(example(t, "one-worker.json"), candidate, "environment.host_class")
	if c.Verdict != VerdictComparable {
		t.Fatalf("want comparable, got %s (reasons %+v)", c.Verdict, c.Reasons)
	}
	if c.Varied == nil || c.Varied.Key != "environment.host_class" {
		t.Fatalf("host class change must be named, got %+v", c.Varied)
	}

	// The same change without naming it is refused.
	c = Compare(example(t, "one-worker.json"), candidate, "")
	wantNotComparable(t, c, "undeclared_difference", "environment.host_class")
}

func TestIdenticalExperimentIsComparableWithoutVary(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), example(t, "one-worker.json"), "")
	if c.Verdict != VerdictComparable {
		t.Fatalf("want comparable, got %s (reasons %+v)", c.Verdict, c.Reasons)
	}
	if len(c.Differences) != 0 || c.Varied != nil {
		t.Fatalf("identical experiments have no differences: %+v", c.Differences)
	}
	if ratio := findMetric(c, "total").MedianRatio; ratio == nil || *ratio != 1 {
		t.Fatalf("want ratio 1, got %v", ratio)
	}
}

func TestDirtySourceNotComparable(t *testing.T) {
	dirty := func(b *bundle.Bundle) { b.Source.Dirty = true }
	baseline := mutate(t, example(t, "one-worker.json"), dirty)
	candidate := mutate(t, example(t, "three-workers.json"), dirty)
	c := Compare(baseline, candidate, varyWorkers)
	wantNotComparable(t, c, "dirty_source", "")
}

func TestInvalidInputIsNeverCompared(t *testing.T) {
	c := Compare(example(t, "one-worker.json"), []byte("not json"), varyWorkers)
	if c.Verdict != VerdictInvalidInput || len(c.Metrics) != 0 {
		t.Fatalf("want invalid_input with no metrics, got %s", c.Verdict)
	}
	if !hasReason(c, "invalid_candidate") || c.Candidate.Valid {
		t.Fatalf("candidate must be reported invalid: %+v", c.Reasons)
	}

	duplicate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		b.Runs[2].RunID = b.Runs[0].RunID
	})
	c = Compare(example(t, "one-worker.json"), duplicate, varyWorkers)
	if c.Verdict != VerdictInvalidInput || len(c.Metrics) != 0 {
		t.Fatalf("a bundle with a duplicate run must not be compared, got %s", c.Verdict)
	}
}

func TestNoMeasuredRunsIsInsufficientData(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		for i := range b.Runs {
			b.Runs[i].Status = bundle.StatusFailed
			b.Runs[i].Reason = "synthetic failure"
		}
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	if c.Verdict != VerdictInsufficientData || len(c.Metrics) != 0 {
		t.Fatalf("want insufficient_data with no metrics, got %s", c.Verdict)
	}
	if len(c.Candidate.Runs) != 4 || c.Candidate.RunCounts.Failed != 4 {
		t.Fatalf("failed runs must still be retained: %+v", c.Candidate.RunCounts)
	}
}

// dropMetric removes one metric from every run, so no measured run has it.
func dropMetric(name string) func(*bundle.Bundle) {
	return func(b *bundle.Bundle) {
		for i := range b.Runs {
			delete(b.Runs[i].Metrics, name)
		}
	}
}

func reasonMessages(c *Comparison, code string) []string {
	messages := []string{}
	for _, r := range c.Reasons {
		if r.Code == code {
			messages = append(messages, r.Message)
		}
	}
	return messages
}

func TestMetricWithNoKnownValuesIsInsufficientData(t *testing.T) {
	wantInsufficient := func(t *testing.T, c *Comparison, want ...string) {
		t.Helper()
		if c.Verdict != VerdictInsufficientData || len(c.Metrics) != 0 {
			t.Fatalf("want insufficient_data with no metrics, got %s / %d metrics (reasons %+v)", c.Verdict, len(c.Metrics), c.Reasons)
		}
		got := reasonMessages(c, "no_known_values")
		if len(got) != len(want) {
			t.Fatalf("want %d no_known_values reasons, got %+v", len(want), c.Reasons)
		}
		for i, fragments := range want {
			for _, fragment := range strings.Split(fragments, "|") {
				if !strings.Contains(got[i], fragment) {
					t.Fatalf("reason %d should mention %q, got %q", i, fragment, got[i])
				}
			}
		}
	}

	t.Run("absent on the candidate", func(t *testing.T) {
		candidate := mutate(t, example(t, "three-workers.json"), dropMetric("total"))
		c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
		wantInsufficient(t, c, `candidate|"total"`)
		// The runs and their other values stay on record.
		if len(c.Candidate.Runs) != 4 || c.Candidate.RunCounts.Measured != 3 {
			t.Fatalf("runs must be retained: %+v", c.Candidate.RunCounts)
		}
	})

	t.Run("explicit null on the baseline", func(t *testing.T) {
		baseline := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
			for i := range b.Runs {
				b.Runs[i].Metrics["total"] = nil
			}
		})
		c := Compare(baseline, example(t, "three-workers.json"), varyWorkers)
		wantInsufficient(t, c, `baseline|"total"`)
	})

	t.Run("unknown on both sides, reasons in a fixed order", func(t *testing.T) {
		baseline := mutate(t, example(t, "one-worker.json"), dropMetric("total"))
		candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
			dropMetric("total")(b)
			dropMetric("phase_read")(b)
		})
		c := Compare(baseline, candidate, varyWorkers)
		// Baseline first, then the candidate's metrics in declaration order.
		wantInsufficient(t, c, `baseline|"total"`, `candidate|"phase_read"`, `candidate|"total"`)
		again := Compare(baseline, candidate, varyWorkers)
		if strings.Join(reasonMessages(c, "no_known_values"), "\n") != strings.Join(reasonMessages(again, "no_known_values"), "\n") {
			t.Fatal("reasons are not deterministic")
		}
	})

	t.Run("a side without measured runs is reported once", func(t *testing.T) {
		candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
			for i := range b.Runs {
				b.Runs[i] = bundle.Run{RunID: b.Runs[i].RunID, Status: bundle.StatusNotRun, Reason: "synthetic"}
			}
		})
		c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
		if c.Verdict != VerdictInsufficientData || !hasReason(c, "no_measured_runs") || hasReason(c, "no_known_values") {
			t.Fatalf("want only no_measured_runs, got %s / %+v", c.Verdict, c.Reasons)
		}
	})
}

func TestNoKnownValuesKeepsVerdictPrecedence(t *testing.T) {
	baseline := example(t, "one-worker.json")

	t.Run("not_comparable wins", func(t *testing.T) {
		candidate := mutate(t, example(t, "three-workers.json"), dropMetric("total"))
		c := Compare(baseline, candidate, "")
		wantNotComparable(t, c, "undeclared_difference", varyWorkers)
	})

	t.Run("correctness_failure wins", func(t *testing.T) {
		candidate := mutate(t, example(t, "three-workers-output-mismatch.json"), dropMetric("total"))
		c := Compare(baseline, candidate, varyWorkers)
		if c.Verdict != VerdictCorrectnessFailure || len(c.Metrics) != 0 {
			t.Fatalf("want correctness_failure with no metrics, got %s (reasons %+v)", c.Verdict, c.Reasons)
		}
	})

	t.Run("insufficient_data wins over correctness_unverified", func(t *testing.T) {
		candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
			dropMetric("total")(b)
			b.Runs[0].Output = nil
		})
		c := Compare(baseline, candidate, varyWorkers)
		if c.Verdict != VerdictInsufficientData || len(c.Metrics) != 0 {
			t.Fatalf("want insufficient_data with no metrics, got %s (reasons %+v)", c.Verdict, c.Reasons)
		}
		if !hasReason(c, "no_known_values") || !hasReason(c, "output_not_recorded") {
			t.Fatalf("both reasons must be listed, got %+v", c.Reasons)
		}
	})
}

func TestUnknownValueStaysUnknownInSummary(t *testing.T) {
	candidate := mutate(t, example(t, "three-workers.json"), func(b *bundle.Bundle) {
		delete(b.Runs[0].Metrics, "total") // r1 loses its total
	})
	c := Compare(example(t, "one-worker.json"), candidate, varyWorkers)
	if c.Verdict != VerdictComparable {
		t.Fatalf("want comparable, got %s (reasons %+v)", c.Verdict, c.Reasons)
	}
	total := findMetric(c, "total")
	if total.Candidate.Known != 2 || total.Candidate.Unknown != 1 {
		t.Fatalf("want 2 known and 1 unknown, got %+v", total.Candidate)
	}
	first := total.Candidate.Values[0]
	if first.RunID != "r1" || first.Known || first.Value != nil {
		t.Fatalf("missing value must stay unknown, got %+v", first)
	}
	// Median of the two known values 14500 and 13500, not of {0, 13500, 14500}.
	if *total.Candidate.Median != 14000 || *total.Candidate.Min != 13500 {
		t.Fatalf("unknown value was treated as a number: median %v min %v", *total.Candidate.Median, *total.Candidate.Min)
	}
	if total.Note == "" {
		t.Fatal("a summary over partial values must say so")
	}
}
