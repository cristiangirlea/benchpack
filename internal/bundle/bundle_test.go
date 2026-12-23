package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All data in these tests is fabricated.

func digestOf(block string) string { return "sha256:" + strings.Repeat(block, 8) }

func num(v float64) *float64 { return &v }

func count(v int64) *int64 { return &v }

func sample() *Bundle {
	return &Bundle{
		SchemaVersion: SchemaVersion,
		BundleID:      "synthetic-sample",
		Synthetic:     true,
		Source: Source{
			Repository: "example.invalid/widget",
			Commit:     strings.Repeat("ab", 20),
		},
		Workload: Workload{
			Name:          "widget-sort",
			ConfigDigest:  digestOf("c0ffee00"),
			FixtureDigest: digestOf("feedface"),
			Settings:      map[string]string{"dataset_seed": "7"},
		},
		Environment: Environment{
			HostClass: "synthetic-4vcpu",
			CPU:       "synthetic cpu",
			Memory:    "8 GiB",
			Storage:   "synthetic ssd",
			OS:        "linux",
			Arch:      "amd64",
			Runtime:   "synthetic-runtime 1.0",
		},
		ResourceCaps: []ResourceCap{
			{Name: "cpu", Unit: "cores", Limit: num(4)},
			{Name: "memory", Unbounded: true},
		},
		Dimensions: map[string]string{"worker_count": "1"},
		Measurement: Measurement{
			Boundary:    "process start to process exit",
			RepeatCount: 3,
			Metrics: []MetricDecl{
				{Name: "total", Unit: "ms"},
				{Name: "phase_sort", Unit: "ms"},
			},
		},
		ExpectedOutput: &Output{Count: count(100), Digest: digestOf("ba5eba11")},
		Runs: []Run{
			{
				RunID:   "r1",
				Status:  StatusMeasured,
				Metrics: map[string]*float64{"total": num(120), "phase_sort": num(80)},
				Output:  &Output{Count: count(100), Digest: digestOf("ba5eba11")},
			},
			{
				RunID:   "r2",
				Status:  StatusFailed,
				Reason:  "synthetic crash",
				Metrics: map[string]*float64{"phase_sort": num(75)},
			},
			{
				RunID:  "r3",
				Status: StatusNotRun,
				Reason: "synthetic: time budget exhausted",
			},
		},
		Provenance: Provenance{Collector: "synthetic test fixture"},
	}
}

func encode(t *testing.T, b *Bundle) []byte {
	t.Helper()
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

func roundTrip(t *testing.T, b *Bundle) *Bundle {
	t.Helper()
	parsed, err := Parse(encode(t, b))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return parsed
}

func has(findings []Finding, severity, code string) bool {
	for _, f := range findings {
		if f.Severity == severity && f.Code == code {
			return true
		}
	}
	return false
}

func TestSampleBundleIsValid(t *testing.T) {
	findings := Validate(roundTrip(t, sample()))
	if HasErrors(findings) {
		t.Fatalf("sample bundle should be valid, got findings: %+v", findings)
	}
}

func hasAt(findings []Finding, severity, code, path string) bool {
	for _, f := range findings {
		if f.Severity == severity && f.Code == code && f.Path == path {
			return true
		}
	}
	return false
}

func TestSyntheticAndDirtyMustBeStated(t *testing.T) {
	raw := string(encode(t, sample()))

	rejected := []struct {
		name, old, updated, path string
	}{
		{"synthetic absent", `"synthetic":true,`, ``, "synthetic"},
		{"synthetic null", `"synthetic":true`, `"synthetic":null`, "synthetic"},
		{"dirty absent", `,"dirty":false`, ``, "source.dirty"},
		{"dirty null", `"dirty":false`, `"dirty":null`, "source.dirty"},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			doc := strings.Replace(raw, tc.old, tc.updated, 1)
			if doc == raw {
				t.Fatal("test setup: replacement did not apply")
			}
			b, err := Parse([]byte(doc))
			if err != nil {
				t.Fatalf("the document must still parse so the finding can name the field: %v", err)
			}
			findings := Validate(b)
			if !hasAt(findings, SeverityError, "missing_field", tc.path) {
				t.Fatalf("want missing_field at %s, got %+v", tc.path, findings)
			}
			// Only the unstated boolean is reported.
			for _, other := range []string{"synthetic", "source.dirty"} {
				if other != tc.path && hasAt(findings, SeverityError, "missing_field", other) {
					t.Fatalf("%s was stated but reported missing: %+v", other, findings)
				}
			}
		})
	}

	t.Run("explicit false is accepted", func(t *testing.T) {
		doc := strings.Replace(raw, `"synthetic":true`, `"synthetic":false`, 1)
		if doc == raw {
			t.Fatal("test setup: replacement did not apply")
		}
		b, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		findings := Validate(b)
		if HasErrors(findings) || has(findings, SeverityWarning, "dirty_source") {
			t.Fatalf("explicit false values must be accepted as stated: %+v", findings)
		}
		if b.Synthetic || b.Source.Dirty {
			t.Fatalf("explicit false was not kept: synthetic=%v dirty=%v", b.Synthetic, b.Source.Dirty)
		}
	})

	t.Run("explicit dirty true is a warning, not a missing field", func(t *testing.T) {
		doc := strings.Replace(raw, `"dirty":false`, `"dirty":true`, 1)
		if doc == raw {
			t.Fatal("test setup: replacement did not apply")
		}
		b, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		findings := Validate(b)
		if HasErrors(findings) || !hasAt(findings, SeverityWarning, "dirty_source", "source.dirty") {
			t.Fatalf("want only the dirty_source warning, got %+v", findings)
		}
	})

	t.Run("bundle built in code states both", func(t *testing.T) {
		if findings := Validate(sample()); has(findings, SeverityError, "missing_field") {
			t.Fatalf("a Go bool is always stated: %+v", findings)
		}
	})
}

func TestInvalidDigestRejected(t *testing.T) {
	bad := []string{
		"",
		"sha256:xyz",
		strings.Repeat("c0ffee00", 8), // missing prefix
		"sha256:" + strings.Repeat("C0FFEE00", 8), // upper case
		"sha256:" + strings.Repeat("c0ffee00", 7), // too short
		"md5:" + strings.Repeat("c0ffee00", 4),
	}
	for _, digest := range bad {
		b := sample()
		b.Workload.ConfigDigest = digest
		findings := Validate(roundTrip(t, b))
		if !has(findings, SeverityError, "invalid_digest") {
			t.Errorf("config_digest %q: want invalid_digest error, got %+v", digest, findings)
		}
	}

	b := sample()
	b.Workload.FixtureDigest = "sha256:not-a-digest"
	if !has(Validate(b), SeverityError, "invalid_digest") {
		t.Error("malformed fixture_digest was accepted")
	}

	b = sample()
	b.ExpectedOutput.Digest = "sha256:1234"
	if !has(Validate(b), SeverityError, "invalid_digest") {
		t.Error("malformed expected_output digest was accepted")
	}
}

func TestArtifactDigestChecks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "artifact.bin")
	content := []byte("synthetic artifact bytes\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	good := "sha256:" + hex.EncodeToString(sum[:])

	t.Run("matching digest is verified", func(t *testing.T) {
		b := sample()
		b.Artifacts = []Artifact{{Name: "fixture", SHA256: good}}
		checks, findings := VerifyArtifacts(b, map[string]string{"fixture": path})
		if len(findings) != 0 {
			t.Fatalf("unexpected findings: %+v", findings)
		}
		if len(checks) != 1 || checks[0].Status != ArtifactVerified || checks[0].Actual != good {
			t.Fatalf("want verified, got %+v", checks)
		}
	})

	t.Run("wrong digest is rejected", func(t *testing.T) {
		b := sample()
		b.Artifacts = []Artifact{{Name: "fixture", SHA256: digestOf("deadbeef")}}
		checks, findings := VerifyArtifacts(b, map[string]string{"fixture": path})
		if !has(findings, SeverityError, "artifact_digest_mismatch") {
			t.Fatalf("want artifact_digest_mismatch, got %+v", findings)
		}
		if checks[0].Status != ArtifactMismatch || checks[0].Actual != good {
			t.Fatalf("want mismatch with actual digest, got %+v", checks[0])
		}
	})

	t.Run("artifact without a supplied path is not verified and not a failure", func(t *testing.T) {
		b := sample()
		b.Artifacts = []Artifact{{Name: "fixture", SHA256: good}}
		checks, findings := VerifyArtifacts(b, nil)
		if len(findings) != 0 {
			t.Fatalf("unexpected findings: %+v", findings)
		}
		if checks[0].Status != ArtifactNotVerified || checks[0].Actual != "" {
			t.Fatalf("want not_verified with no actual digest, got %+v", checks[0])
		}
	})

	t.Run("supplied file for an undeclared artifact is rejected", func(t *testing.T) {
		b := sample()
		_, findings := VerifyArtifacts(b, map[string]string{"surprise": path})
		if !has(findings, SeverityError, "undeclared_artifact") {
			t.Fatalf("want undeclared_artifact, got %+v", findings)
		}
	})

	t.Run("missing file is rejected", func(t *testing.T) {
		b := sample()
		b.Artifacts = []Artifact{{Name: "fixture", SHA256: good}}
		checks, findings := VerifyArtifacts(b, map[string]string{"fixture": filepath.Join(dir, "absent.bin")})
		if !has(findings, SeverityError, "artifact_unreadable") || checks[0].Status != ArtifactUnreadable {
			t.Fatalf("want artifact_unreadable, got %+v / %+v", findings, checks)
		}
	})
}

func TestHashFileKnownVector(t *testing.T) {
	// SHA-256 of the three ASCII bytes "abc" is a published test vector.
	path := filepath.Join(t.TempDir(), "abc.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const want = "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got != want {
		t.Fatalf("HashFile = %s, want %s", got, want)
	}
}

func TestMissingMeasurementIsUnknownNotZero(t *testing.T) {
	check := func(t *testing.T, b *Bundle) {
		t.Helper()
		findings := Validate(b)
		if HasErrors(findings) {
			t.Fatalf("a missing value must not invalidate the bundle: %+v", findings)
		}
		if !has(findings, SeverityWarning, "unknown_measurement") {
			t.Fatalf("want unknown_measurement warning, got %+v", findings)
		}
		views := Views(b)
		var total, phase *MetricValue
		for i := range views[0].Values {
			switch views[0].Values[i].Metric {
			case "total":
				total = &views[0].Values[i]
			case "phase_sort":
				phase = &views[0].Values[i]
			}
		}
		if total == nil || phase == nil {
			t.Fatalf("every declared metric needs a slot, got %+v", views[0].Values)
		}
		if total.Known || total.Value != nil {
			t.Fatalf("missing metric must be unknown with a nil value, got known=%v value=%v", total.Known, total.Value)
		}
		if !phase.Known || phase.Value == nil || *phase.Value != 80 {
			t.Fatalf("recorded metric must be kept, got %+v", phase)
		}
	}

	t.Run("key absent", func(t *testing.T) {
		b := sample()
		delete(b.Runs[0].Metrics, "total")
		check(t, roundTrip(t, b))
	})

	t.Run("explicit null", func(t *testing.T) {
		raw := string(encode(t, sample()))
		const recorded = `"total":120`
		if !strings.Contains(raw, recorded) {
			t.Fatalf("test setup: %s not found in %s", recorded, raw)
		}
		b, err := Parse([]byte(strings.Replace(raw, recorded, `"total":null`, 1)))
		if err != nil {
			t.Fatal(err)
		}
		check(t, b)
	})
}

func TestFailedAndNotRunRunsAreRetained(t *testing.T) {
	b := roundTrip(t, sample())
	views := Views(b)
	if len(views) != 3 {
		t.Fatalf("want all 3 runs retained, got %d", len(views))
	}

	failed := views[1]
	if failed.RunID != "r2" || failed.Status != StatusFailed || failed.Reason != "synthetic crash" {
		t.Fatalf("failed run not retained intact: %+v", failed)
	}
	// Values follow declaration order: total, phase_sort.
	if failed.Values[0].Known {
		t.Fatalf("failed run has no total; it must be unknown: %+v", failed.Values[0])
	}
	if !failed.Values[1].Known || *failed.Values[1].Value != 75 {
		t.Fatalf("partial metric of the failed run must be kept: %+v", failed.Values[1])
	}

	notRun := views[2]
	if notRun.Status != StatusNotRun || notRun.OutputStatus != OutputNotApplicable {
		t.Fatalf("not_run run not retained intact: %+v", notRun)
	}

	counts := CountRuns(b)
	if counts.Measured != 1 || counts.Failed != 1 || counts.NotRun != 1 || counts.Other != 0 {
		t.Fatalf("unexpected run counts: %+v", counts)
	}
}

func TestDuplicateRunRejected(t *testing.T) {
	b := sample()
	b.Runs[1].RunID = "r1"
	findings := Validate(roundTrip(t, b))
	if !has(findings, SeverityError, "duplicate_run") {
		t.Fatalf("want duplicate_run error, got %+v", findings)
	}
}

func TestEveryRepeatNeedsAnExplicitStatus(t *testing.T) {
	t.Run("fewer runs than repeat_count", func(t *testing.T) {
		b := sample()
		b.Runs = b.Runs[:2]
		if !has(Validate(b), SeverityError, "repeat_count_mismatch") {
			t.Fatal("silently dropped repeat was accepted")
		}
	})
	t.Run("unknown status", func(t *testing.T) {
		b := sample()
		b.Runs[0].Status = "ok"
		if !has(Validate(b), SeverityError, "invalid_status") {
			t.Fatal("unknown status was accepted")
		}
	})
	t.Run("empty status", func(t *testing.T) {
		b := sample()
		b.Runs[0].Status = ""
		if !has(Validate(b), SeverityError, "invalid_status") {
			t.Fatal("empty status was accepted")
		}
	})
	t.Run("failed without reason", func(t *testing.T) {
		b := sample()
		b.Runs[1].Reason = ""
		if !has(Validate(b), SeverityError, "missing_reason") {
			t.Fatal("failed run without a reason was accepted")
		}
	})
	t.Run("not_run with metrics", func(t *testing.T) {
		b := sample()
		b.Runs[2].Metrics = map[string]*float64{"total": num(0)}
		if !has(Validate(b), SeverityError, "not_run_has_metrics") {
			t.Fatal("not_run run carrying metrics was accepted")
		}
	})
}

func TestUndeclaredMetricRejected(t *testing.T) {
	b := sample()
	b.Runs[0].Metrics["mystery"] = num(1)
	if !has(Validate(b), SeverityError, "undeclared_metric") {
		t.Fatal("metric without a declared unit was accepted")
	}
}

func TestOutputStatus(t *testing.T) {
	b := sample()
	if got := OutputStatus(b, &b.Runs[0]); got != OutputMatch {
		t.Fatalf("want match, got %s", got)
	}

	b.Runs[0].Output.Count = count(99)
	if got := OutputStatus(b, &b.Runs[0]); got != OutputMismatch {
		t.Fatalf("count differs: want mismatch, got %s", got)
	}

	b = sample()
	b.Runs[0].Output.Digest = digestOf("deadbeef")
	if got := OutputStatus(b, &b.Runs[0]); got != OutputMismatch {
		t.Fatalf("digest differs: want mismatch, got %s", got)
	}

	b = sample()
	b.Runs[0].Output = nil
	if got := OutputStatus(b, &b.Runs[0]); got != OutputNotRecorded {
		t.Fatalf("want not_recorded, got %s", got)
	}
	if !has(Validate(b), SeverityWarning, "output_not_recorded") {
		t.Fatal("want output_not_recorded warning")
	}
}

func TestResourceCapsMustBeDeclared(t *testing.T) {
	b := sample()
	b.ResourceCaps = nil
	if !has(Validate(b), SeverityError, "missing_resource_caps") {
		t.Fatal("bundle without resource caps was accepted")
	}

	b = sample()
	b.ResourceCaps = []ResourceCap{{Name: "cpu", Unit: "cores"}}
	if !has(Validate(b), SeverityError, "invalid_resource_cap") {
		t.Fatal("cap with neither limit nor unbounded was accepted")
	}

	b = sample()
	b.ResourceCaps = []ResourceCap{{Name: "cpu", Limit: num(4)}}
	if !has(Validate(b), SeverityError, "missing_field") {
		t.Fatal("cap limit without a unit was accepted")
	}
}

func TestStrictParsing(t *testing.T) {
	raw := string(encode(t, sample()))

	t.Run("unknown field", func(t *testing.T) {
		doc := strings.Replace(raw, `{"schema_version"`, `{"surprise":1,"schema_version"`, 1)
		if doc == raw {
			t.Fatal("test setup: replacement did not apply")
		}
		if _, err := Parse([]byte(doc)); err == nil {
			t.Fatal("unknown field was accepted")
		}
	})

	t.Run("duplicate key", func(t *testing.T) {
		doc := strings.Replace(raw, `"total":120`, `"total":120,"total":1`, 1)
		if doc == raw {
			t.Fatal("test setup: replacement did not apply")
		}
		_, err := Parse([]byte(doc))
		if err == nil || !strings.Contains(err.Error(), "duplicate object key") {
			t.Fatalf("want duplicate object key error, got %v", err)
		}
	})

	t.Run("trailing data", func(t *testing.T) {
		if _, err := Parse([]byte(raw + " {}")); err == nil {
			t.Fatal("trailing data was accepted")
		}
	})

	t.Run("not json", func(t *testing.T) {
		if _, err := Parse([]byte("not json")); err == nil {
			t.Fatal("garbage was accepted")
		}
	})
}

func TestFingerprint(t *testing.T) {
	a := Components(sample())
	b := Components(sample())
	if Fingerprint(a) != Fingerprint(b) {
		t.Fatal("fingerprint is not deterministic")
	}
	if !ValidDigest(Fingerprint(a)) {
		t.Fatalf("fingerprint is not a sha256 digest: %s", Fingerprint(a))
	}

	changed := sample()
	changed.Workload.Settings["dataset_seed"] = "8"
	if Fingerprint(Components(changed)) == Fingerprint(a) {
		t.Fatal("changing a workload setting did not change the fingerprint")
	}

	workers := sample()
	workers.Dimensions["worker_count"] = "3"
	wc := Components(workers)
	if Fingerprint(wc) == Fingerprint(a) {
		t.Fatal("changing a dimension did not change the fingerprint")
	}
	if Fingerprint(wc, "dimensions.worker_count") != Fingerprint(a, "dimensions.worker_count") {
		t.Fatal("excluding the changed dimension should give equal fixed fingerprints")
	}

	// Evidence-only fields must not affect the fingerprint.
	evidence := sample()
	evidence.BundleID = "another-id"
	evidence.Provenance.Notes = "different notes"
	evidence.Runs[0].Metrics["total"] = num(999)
	if Fingerprint(Components(evidence)) != Fingerprint(a) {
		t.Fatal("bundle id, provenance or run values leaked into the fingerprint")
	}
}
