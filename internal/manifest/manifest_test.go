package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
)

// These tests use the synthetic People Index fixtures under examples/.
// Nothing in them was measured.

const (
	idW1 = "people-index-synthetic-w1"
	idW3 = "people-index-synthetic-w3"
	idW5 = "people-index-synthetic-w5"
)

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

func digest(data []byte) *string {
	sum := sha256.Sum256(data)
	s := "sha256:" + hex.EncodeToString(sum[:])
	return &s
}

// declare builds a manifest document from declarations.
func declare(t *testing.T, declarations ...Declaration) []byte {
	t.Helper()
	out, err := json.Marshal(Manifest{SchemaVersion: SchemaVersion, ManifestID: "synthetic-set", Bundles: declarations})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return out
}

func has(findings []bundle.Finding, severity, code string) bool {
	for _, f := range findings {
		if f.Severity == severity && f.Code == code {
			return true
		}
	}
	return false
}

// summarizeOne checks a manifest that declares only the w1 bundle.
func summarizeOne(t *testing.T, data []byte) (*Summary, Entry) {
	t.Helper()
	s := Summarize(declare(t, Declaration{BundleID: idW1}), map[string][]byte{idW1: data})
	if len(s.Bundles) != 1 {
		t.Fatalf("want one bundle, got %+v", s)
	}
	return s, s.Bundles[0]
}

func TestCompleteSetIsSummarised(t *testing.T) {
	w1, w3 := example(t, "one-worker.json"), example(t, "three-workers.json")
	s := Summarize(
		declare(t, Declaration{BundleID: idW3, SHA256: digest(w3)}, Declaration{BundleID: idW1, SHA256: digest(w1)}),
		map[string][]byte{idW1: w1, idW3: w3},
	)
	if s.Verdict != VerdictComplete || len(s.Findings) != 0 {
		t.Fatalf("want complete without manifest findings, got %s %+v", s.Verdict, s.Findings)
	}
	if want := (Totals{Declared: 2, Complete: 2}); s.Totals == nil || *s.Totals != want {
		t.Fatalf("totals = %+v, want %+v", s.Totals, want)
	}
	if s.Bundles[0].BundleID != idW3 || s.Bundles[1].BundleID != idW1 {
		t.Fatalf("bundles must stay in manifest order: %+v", s.Bundles)
	}

	e := s.Bundles[0]
	if e.DigestStatus != DigestVerified || e.Evidence == nil {
		t.Fatalf("unexpected entry %+v", e)
	}
	// The failed run is counted but does not enter the metric summary.
	if want := (bundle.RunCounts{Measured: 3, Failed: 1}); e.Evidence.RunCounts != want {
		t.Fatalf("run counts = %+v, want %+v", e.Evidence.RunCounts, want)
	}
	if want := (OutputCounts{Match: 3}); e.Evidence.OutputCounts != want {
		t.Fatalf("output counts = %+v, want %+v", e.Evidence.OutputCounts, want)
	}
	if len(e.Evidence.Metrics) != 4 {
		t.Fatalf("want every declared metric, got %+v", e.Evidence.Metrics)
	}
	total := e.Evidence.Metrics[3]
	if total.Metric != "total" || total.Unit != "ms" || total.Sample.Known != 3 ||
		*total.Sample.Min != 13500 || *total.Sample.Median != 14000 || *total.Sample.Max != 14500 {
		t.Fatalf("unexpected summary of total: %+v", total)
	}
}

func TestMissingBundleIsUnknown(t *testing.T) {
	s := Summarize(example(t, "manifest.json"), map[string][]byte{
		idW1: example(t, "one-worker.json"),
		idW3: example(t, "three-workers.json"),
	})
	if s.Verdict != VerdictIncomplete {
		t.Fatalf("want %s, got %s %+v", VerdictIncomplete, s.Verdict, s.Findings)
	}
	if want := (Totals{Declared: 3, Complete: 2, Unknown: 1}); *s.Totals != want {
		t.Fatalf("totals = %+v, want %+v", *s.Totals, want)
	}
	e := s.Bundles[2]
	if e.BundleID != idW5 || e.Status != StatusUnknown || e.DigestStatus != DigestUnknown ||
		e.InputSHA256 != nil || e.Evidence != nil {
		t.Fatalf("a missing bundle must be unknown throughout, got %+v", e)
	}
	if !has(e.Findings, bundle.SeverityWarning, "bundle_not_supplied") {
		t.Fatalf("want bundle_not_supplied, got %+v", e.Findings)
	}
}

func TestUndeclaredDigestIsUnknownNotVerified(t *testing.T) {
	s, e := summarizeOne(t, example(t, "one-worker.json"))
	if s.Verdict != VerdictComplete || e.DigestStatus != DigestUnknown || e.DeclaredSHA256 != nil {
		t.Fatalf("got verdict %s, entry %+v", s.Verdict, e)
	}
	if !has(s.Findings, bundle.SeverityWarning, "bundle_digest_not_declared") {
		t.Fatalf("want bundle_digest_not_declared, got %+v", s.Findings)
	}
}

func TestUnknownEvidenceMakesABundleIncomplete(t *testing.T) {
	t.Run("missing metric value", func(t *testing.T) {
		s, e := summarizeOne(t, mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
			delete(b.Runs[1].Metrics, "total")
		}))
		if s.Verdict != VerdictIncomplete || e.Status != StatusIncomplete {
			t.Fatalf("got verdict %s, status %s", s.Verdict, e.Status)
		}
		sample := e.Evidence.Metrics[3].Sample
		if sample.Known != 2 || sample.Unknown != 1 || sample.Values[1].Value != nil || *sample.Min != 29500 {
			t.Fatalf("a missing value must stay unknown and out of the summary: %+v", sample)
		}
	})
	t.Run("output not recorded", func(t *testing.T) {
		s, e := summarizeOne(t, mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
			b.Runs[0].Output = nil
		}))
		if s.Verdict != VerdictIncomplete || e.Status != StatusIncomplete || e.Evidence.OutputCounts.NotRecorded != 1 {
			t.Fatalf("got verdict %s, entry %+v", s.Verdict, e)
		}
		if len(e.Evidence.Metrics) != 0 || e.Evidence.MetricsNote == "" {
			t.Fatalf("metrics of unverified runs must be withheld with a note: %+v", e.Evidence)
		}
	})
	t.Run("no measured run", func(t *testing.T) {
		s, e := summarizeOne(t, mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
			for i := range b.Runs {
				b.Runs[i] = bundle.Run{RunID: b.Runs[i].RunID, Status: bundle.StatusNotRun, Reason: "synthetic"}
			}
		}))
		if s.Verdict != VerdictIncomplete || e.Status != StatusIncomplete {
			t.Fatalf("got verdict %s, status %s", s.Verdict, e.Status)
		}
		if sample := e.Evidence.Metrics[0].Sample; sample.Median != nil || sample.Min != nil || sample.Max != nil {
			t.Fatalf("statistics without values must be unknown: %+v", sample)
		}
	})
}

func TestWrongOutputWithholdsMetrics(t *testing.T) {
	const id = "people-index-synthetic-w3-mismatch"
	// The missing w1 bundle must not hide the correctness failure.
	s := Summarize(declare(t, Declaration{BundleID: idW1}, Declaration{BundleID: id}),
		map[string][]byte{id: example(t, "three-workers-output-mismatch.json")})
	if s.Verdict != VerdictCorrectnessFailure {
		t.Fatalf("want %s, got %s", VerdictCorrectnessFailure, s.Verdict)
	}
	e := s.Bundles[1]
	if e.Status != StatusCorrectnessFailure || e.Evidence.OutputCounts.Mismatch != 1 ||
		len(e.Evidence.Metrics) != 0 || e.Evidence.MetricsNote == "" {
		t.Fatalf("unexpected entry %+v", e)
	}
}

func TestRejectedDocumentsAreNotSummarised(t *testing.T) {
	w1 := example(t, "one-worker.json")
	for name, tc := range map[string]struct {
		declared *string
		data     []byte
		code     string
	}{
		"changed document": {digest([]byte("other")), w1, "bundle_digest_mismatch"},
		"other bundle":     {nil, example(t, "three-workers.json"), "bundle_id_mismatch"},
		"not a bundle":     {nil, []byte("{"), "invalid_document"},
		"invalid bundle": {nil, mutate(t, w1, func(b *bundle.Bundle) {
			b.Runs[2].RunID = "r1"
		}), "duplicate_run"},
	} {
		t.Run(name, func(t *testing.T) {
			s := Summarize(declare(t, Declaration{BundleID: idW1, SHA256: tc.declared}, Declaration{BundleID: idW3}),
				map[string][]byte{idW1: tc.data, idW3: example(t, "three-workers.json")})
			e := s.Bundles[0]
			if s.Verdict != VerdictInvalidInput || e.Status != StatusInvalid || !has(e.Findings, bundle.SeverityError, tc.code) {
				t.Fatalf("want an invalid bundle with %s, got %s %+v", tc.code, s.Verdict, e)
			}
			if e.Evidence != nil || e.InputSHA256 == nil {
				t.Fatalf("a rejected document keeps its digest and states nothing else: %+v", e)
			}
			// The other bundle is still reported.
			if s.Bundles[1].Status != StatusComplete {
				t.Fatalf("unexpected second entry %+v", s.Bundles[1])
			}
		})
	}
}

func TestUndeclaredBundleRejected(t *testing.T) {
	w1 := example(t, "one-worker.json")
	s := Summarize(declare(t, Declaration{BundleID: idW1}),
		map[string][]byte{idW1: w1, idW3: example(t, "three-workers.json")})
	if s.Verdict != VerdictInvalidInput || !has(s.Findings, bundle.SeverityError, "undeclared_bundle") {
		t.Fatalf("got %s %+v", s.Verdict, s.Findings)
	}
}

func TestInvalidManifestRejected(t *testing.T) {
	valid := string(example(t, "manifest.json"))
	for name, tc := range map[string]struct{ old, updated, code string }{
		"unknown field":    {`"manifest_id"`, `"manifest_name"`, "invalid_document"},
		"root case alias":  {`"manifest_id"`, `"Manifest_ID"`, "invalid_document"},
		"child case alias": {`"bundle_id"`, `"Bundle_ID"`, "invalid_document"},
		"wrong schema":     {SchemaVersion, "benchpack-manifest/v9", "unsupported_manifest_schema"},
		"bad manifest id":  {`"people-index-synthetic"`, `"../escape"`, "invalid_manifest_id"},
		"bad bundle id":    {`"` + idW5 + `"`, `"W5"`, "invalid_bundle_id"},
		"duplicate bundle": {idW5, idW1, "duplicate_bundle"},
		"empty digest":     {`"` + idW5 + `"`, `"` + idW5 + `", "sha256": ""`, "invalid_digest"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(valid, tc.old) {
				t.Fatalf("test setup: %q not found", tc.old)
			}
			s := Summarize([]byte(strings.Replace(valid, tc.old, tc.updated, 1)), nil)
			if s.Verdict != VerdictInvalidInput || !has(s.Findings, bundle.SeverityError, tc.code) {
				t.Fatalf("want %s, got %s %+v", tc.code, s.Verdict, s.Findings)
			}
			if s.Totals != nil || len(s.Bundles) != 0 {
				t.Fatalf("an unusable manifest must not produce totals: %+v", s)
			}
		})
	}

	if s := Summarize(declare(t), nil); !has(s.Findings, bundle.SeverityError, "missing_bundles") {
		t.Fatalf("an empty manifest must be rejected, got %+v", s.Findings)
	}
}

func TestSummaryIsDeterministic(t *testing.T) {
	build := func() *Summary {
		return Summarize(example(t, "manifest.json"), map[string][]byte{
			idW1:      example(t, "one-worker.json"),
			"extra-b": []byte("{}"),
			"extra-a": []byte("{}"),
			"extra-c": []byte("{}"),
		})
	}
	first := build()
	for i := 0; i < 20; i++ {
		if !reflect.DeepEqual(first, build()) {
			t.Fatalf("summary %d differs from the first", i+2)
		}
	}
}
