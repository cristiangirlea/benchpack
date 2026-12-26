package hyperfine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
)

// All data in these tests is fabricated; Hyperfine was never run.

func example(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "hyperfine", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// replace changes the first occurrence of old, which must exist. In the
// export that is always the one-worker result.
func replace(t *testing.T, doc, old, updated string) string {
	t.Helper()
	if !strings.Contains(doc, old) {
		t.Fatalf("test setup: %q not found", old)
	}
	return strings.Replace(doc, old, updated, 1)
}

func mustImport(t *testing.T, export, metadata string) (*bundle.Bundle, []bundle.Finding) {
	t.Helper()
	b, findings := Import([]byte(export), []byte(metadata))
	if b == nil {
		t.Fatalf("import refused: %+v", findings)
	}
	return b, findings
}

func hasFinding(findings []bundle.Finding, severity, code, path string) bool {
	for _, f := range findings {
		if f.Severity == severity && f.Code == code && f.Path == path {
			return true
		}
	}
	return false
}

func TestImportKeepsEveryRunValue(t *testing.T) {
	export := example(t, "export.json")
	b, findings := mustImport(t, export, example(t, "one-worker.metadata.json"))
	if len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}

	want := []float64{0.5, 0.75, 0.625}
	if len(b.Runs) != len(want) {
		t.Fatalf("want %d runs, got %d", len(want), len(b.Runs))
	}
	for i, r := range b.Runs {
		value := r.Metrics[MetricName]
		if r.Status != bundle.StatusMeasured || len(r.Metrics) != 1 || value == nil || *value != want[i] {
			t.Errorf("run %d not imported as recorded: %+v", i, r)
		}
	}
	if len(b.Measurement.Metrics) != 1 || b.Measurement.Metrics[0] != (bundle.MetricDecl{Name: "wall_time", Unit: "s"}) {
		t.Errorf("only wall_time in seconds may be declared, got %+v", b.Measurement.Metrics)
	}
	if !b.Synthetic || b.Provenance.Collector != "hand-written synthetic export; hyperfine was not run" {
		t.Errorf("synthetic flag or provenance lost: %v, %+v", b.Synthetic, b.Provenance)
	}

	sum := sha256.Sum256([]byte(export))
	if len(b.Artifacts) != 1 || b.Artifacts[0].Name != ArtifactName || b.Artifacts[0].SHA256 != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Errorf("the export digest must be recorded, got %+v", b.Artifacts)
	}
}

func TestImportSelectsTheNamedResult(t *testing.T) {
	b, _ := mustImport(t, example(t, "export.json"), example(t, "three-workers.metadata.json"))
	if got := *b.Runs[0].Metrics[MetricName]; got != 0.25 {
		t.Fatalf("want the three-worker result, first time 0.25, got %v", got)
	}
}

func TestImportedBundleRoundTripsDeterministically(t *testing.T) {
	export, metadata := example(t, "export.json"), example(t, "one-worker.metadata.json")
	var encoded [2][]byte
	for i := range encoded {
		b, _ := mustImport(t, export, metadata)
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		encoded[i] = data
	}
	if !bytes.Equal(encoded[0], encoded[1]) {
		t.Fatal("equal inputs gave different bundles")
	}
	parsed, err := bundle.Parse(encoded[0])
	if err != nil {
		t.Fatal(err)
	}
	if findings := bundle.Validate(parsed); bundle.HasErrors(findings) {
		t.Fatalf("imported bundle is not a valid document: %+v", findings)
	}
}

func TestFailedRunsAreRetained(t *testing.T) {
	export := replace(t, example(t, "export.json"), `"exit_codes": [0, 0, 0]`, `"exit_codes": [0, 3, null]`)
	b, _ := mustImport(t, export, example(t, "one-worker.metadata.json"))
	if len(b.Runs) != 3 || b.Runs[0].Status != bundle.StatusMeasured {
		t.Fatalf("unexpected runs: %+v", b.Runs)
	}
	if r := b.Runs[1]; r.Status != bundle.StatusFailed || !strings.Contains(r.Reason, "exit code 3") || *r.Metrics[MetricName] != 0.75 {
		t.Errorf("non-zero exit not retained as failed: %+v", r)
	}
	if r := b.Runs[2]; r.Status != bundle.StatusFailed || !strings.Contains(r.Reason, "no exit code") {
		t.Errorf("missing exit code not retained as failed: %+v", r)
	}
}

func TestOutputsAreNeverAssumed(t *testing.T) {
	metadata := replace(t, example(t, "one-worker.metadata.json"), `"run_outputs": [
    { "count": 100, "digest": "sha256:ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11" },`, `"run_outputs": [
    null,`)
	b, findings := mustImport(t, example(t, "export.json"), metadata)
	if got := bundle.OutputStatus(b, &b.Runs[0]); got != bundle.OutputNotRecorded {
		t.Errorf("a null output must stay not_recorded, got %s", got)
	}
	if got := bundle.OutputStatus(b, &b.Runs[1]); got != bundle.OutputMatch {
		t.Errorf("a supplied output must be kept, got %s", got)
	}
	if !hasFinding(findings, bundle.SeverityWarning, "output_not_recorded", "runs[0].output") {
		t.Errorf("want an output_not_recorded warning, got %+v", findings)
	}
}

func TestMemoryUsageIsReportedAsNotImported(t *testing.T) {
	export := replace(t, example(t, "export.json"), `"exit_codes"`, `"memory_usage_byte": [1024, 1024, 1024], "exit_codes"`)
	b, findings := mustImport(t, export, example(t, "one-worker.metadata.json"))
	if !hasFinding(findings, bundle.SeverityWarning, "metric_not_imported", "export.results[0].memory_usage_byte") {
		t.Errorf("want a metric_not_imported warning, got %+v", findings)
	}
	if len(b.Runs[0].Metrics) != 1 {
		t.Errorf("memory usage must not become a metric: %+v", b.Runs[0].Metrics)
	}
}

func TestUnusableExportsAreRefused(t *testing.T) {
	const times = `"times": [0.5, 0.75, 0.625],`
	const exitCodes = `"exit_codes": [0, 0, 0],`
	cases := []struct {
		name, old, updated, code, path string
	}{
		{"unknown field", `"mean": 0.625`, `"surprise": 1, "mean": 0.625`, "invalid_export", "export"},
		{"duplicate key", `"mean": 0.625`, `"mean": 0.625, "mean": 0.625`, "invalid_export", "export"},
		{"case alias", `"mean": 0.625`, `"mean": 0.625, "Mean": 0.625`, "invalid_export", "export"},
		{"lone case alias", `"times": [0.5, 0.75, 0.625],`, `"Times": [0.5, 0.75, 0.625],`, "invalid_export", "export"},
		{"text as time", times, `"times": ["0.5", 0.75, 0.625],`, "invalid_export", "export"},
		{"no times", times, ``, "unsupported_export", "export.results[0].times"},
		{"empty times", times, `"times": [],`, "unsupported_export", "export.results[0].times"},
		{"no exit codes", exitCodes, ``, "unsupported_export", "export.results[0].exit_codes"},
		{"too few exit codes", exitCodes, `"exit_codes": [0, 0],`, "inconsistent_export", "export.results[0].exit_codes"},
		{"null time", times, `"times": [0.5, null, 0.625],`, "invalid_time", "export.results[0].times[1]"},
		{"negative time", times, `"times": [-0.5, 0.75, 0.625],`, "invalid_time", "export.results[0].times[0]"},
		{"edited minimum", `"min": 0.5`, `"min": 0.4`, "inconsistent_export", "export.results[0].min"},
		{"edited maximum", `"max": 0.75`, `"max": 0.8`, "inconsistent_export", "export.results[0].max"},
		{"edited time", times, `"times": [0.5, 0.75, 0.6],`, "inconsistent_export", "export.results[0].mean"},
		{"no mean", `"mean": 0.625,`, ``, "unsupported_export", "export.results[0].mean"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			export := replace(t, example(t, "export.json"), tc.old, tc.updated)
			b, findings := Import([]byte(export), []byte(example(t, "one-worker.metadata.json")))
			if b != nil || !hasFinding(findings, bundle.SeverityError, tc.code, tc.path) {
				t.Fatalf("want refusal with %s at %s, got %+v", tc.code, tc.path, findings)
			}
		})
	}

	for name, export := range map[string]string{
		"empty":         ``,
		"not json":      `Benchmark 1: widget-sort`,
		"trailing data": example(t, "export.json") + `{}`,
		"other shape":   `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			b, findings := Import([]byte(export), []byte(example(t, "one-worker.metadata.json")))
			if b != nil || !hasFinding(findings, bundle.SeverityError, "invalid_export", "export") {
				t.Fatalf("want invalid_export, got %+v", findings)
			}
		})
	}

	t.Run("no results", func(t *testing.T) {
		b, findings := Import([]byte(`{"results": []}`), []byte(example(t, "one-worker.metadata.json")))
		if b != nil || !hasFinding(findings, bundle.SeverityError, "unsupported_export", "export.results") {
			t.Fatalf("want unsupported_export, got %+v", findings)
		}
	})
}

func TestIncompleteMetadataIsRefused(t *testing.T) {
	cases := []struct {
		name, old, updated, code, path string
	}{
		{"other schema version", `metadata/v0.1`, `metadata/v9`, "unsupported_metadata_schema", "metadata.schema_version"},
		{"synthetic not stated", `"synthetic": true,`, ``, "missing_field", "metadata.synthetic"},
		{"synthetic case alias", `"synthetic": true,`, `"synthetic": true, "Synthetic": false,`, "invalid_metadata", "metadata"},
		{"dirty case alias", `"dirty": false`, `"dirty": false, "Dirty": true`, "invalid_metadata", "metadata"},
		{"dirty not stated", `01234567",
    "dirty": false`, `01234567"`, "missing_field", "metadata.source.dirty"},
		{"command not stated", `"command": "synthetic-widget-sort --workers 1 input.txt",`, ``, "missing_field", "metadata.hyperfine.command"},
		{"command not in export", `--workers 1 input.txt`, `--workers 9 input.txt`, "command_not_found", "metadata.hyperfine.command"},
		{"other parameters", `"parameters": { "workers": "1" }`, `"parameters": {}`, "parameters_mismatch", "metadata.hyperfine.parameters"},
		{"metric values supplied", `"repeat_count": 3`, `"repeat_count": 3, "metrics": []`, "invalid_metadata", "metadata"},
		{"no commit", `"0123456789abcdef0123456789abcdef01234567"`, `""`, "invalid_commit", "source.commit"},
		{"bad config digest", `sha256:c0ffee00`, `sha256:`, "invalid_digest", "workload.config_digest"},
		{"bad fixture digest", `sha256:feedface`, `sha256:`, "invalid_digest", "workload.fixture_digest"},
		{"no cpu", `"cpu": "synthetic x86_64, 4 vCPU",`, ``, "missing_field", "environment.cpu"},
		{"no boundary", `"boundary": "process start to process exit as timed by hyperfine without a shell; no warmup runs",`, ``, "missing_field", "measurement.boundary"},
		{"no repeat count", `runs",
    "repeat_count": 3`, `runs"`, "invalid_repeat_count", "measurement.repeat_count"},
		{"more repeats planned than exported", `"repeat_count": 3`, `"repeat_count": 4`, "repeat_count_mismatch", "runs"},
		{"too few run outputs", `"run_outputs": [
    { "count": 100, "digest": "sha256:ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11" },`, `"run_outputs": [`, "run_output_count_mismatch", "metadata.run_outputs"},
		{"no collector", `"collector": "hand-written synthetic export; hyperfine was not run",`, ``, "missing_field", "provenance.collector"},
		{"reserved artifact name", `"run_outputs"`, `"artifacts": [{ "name": "hyperfine-export", "sha256": "sha256:ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11" }], "run_outputs"`, "duplicate_artifact", "artifacts[1].name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metadata := replace(t, example(t, "one-worker.metadata.json"), tc.old, tc.updated)
			b, findings := Import([]byte(example(t, "export.json")), []byte(metadata))
			if b != nil || !hasFinding(findings, bundle.SeverityError, tc.code, tc.path) {
				t.Fatalf("want refusal with %s at %s, got %+v", tc.code, tc.path, findings)
			}
		})
	}
}

func TestAmbiguousResultIsRefused(t *testing.T) {
	export := example(t, "export.json")
	export = replace(t, export, `--workers 3 input.txt`, `--workers 1 input.txt`)
	export = replace(t, export, `"workers": "3"`, `"workers": "1"`)
	b, findings := Import([]byte(export), []byte(example(t, "one-worker.metadata.json")))
	if b != nil || !hasFinding(findings, bundle.SeverityError, "ambiguous_command", "metadata.hyperfine") {
		t.Fatalf("want ambiguous_command, got %+v", findings)
	}
}
