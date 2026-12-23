package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	bundleW1 = "people-index-synthetic-w1="
	bundleW3 = "people-index-synthetic-w3="
)

func TestSummaryExitCodes(t *testing.T) {
	w1, w3 := bundleW1+fixture("one-worker.json"), bundleW3+fixture("three-workers.json")

	// The example manifest declares a third bundle that does not exist.
	code, stdout, stderr := invoke("summary", "--bundle", w1, "--bundle", w3, fixture("manifest.json"))
	if code != exitNegative || !strings.Contains(stdout, "- Verdict: **incomplete**") {
		t.Fatalf("missing evidence must exit %d, got %d, stderr: %s\n%s", exitNegative, code, stderr, stdout)
	}

	complete := filepath.Join(t.TempDir(), "manifest.json")
	const doc = `{"schema_version": "benchpack-manifest/v0.1", "manifest_id": "synthetic-pair",
		"bundles": [{"bundle_id": "people-index-synthetic-w1"}, {"bundle_id": "people-index-synthetic-w3"}]}`
	if err := os.WriteFile(complete, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = invoke("summary", "--format", "json", "--bundle", w3, "--bundle", w1, complete)
	if code != exitOK || !strings.Contains(stdout, `"verdict": "complete"`) {
		t.Fatalf("a complete set must exit %d, got %d, stderr: %s\n%s", exitOK, code, stderr, stdout)
	}
	if _, swapped, _ := invoke("summary", "--format", "json", "--bundle", w1, "--bundle", w3, complete); swapped != stdout {
		t.Fatal("the order of --bundle flags must not change the result")
	}
}

func TestSummaryResultsAreWrittenSeparatelyFromInputs(t *testing.T) {
	bundle := bundleW1 + fixture("one-worker.json")
	outDir := filepath.Join(t.TempDir(), "results")
	code, _, stderr := invoke("summary", "--out-dir", outDir, "--bundle", bundle, fixture("manifest.json"))
	if code != exitNegative {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	for _, ext := range []string{".json", ".md"} {
		data, err := os.ReadFile(filepath.Join(outDir, "people-index-synthetic.summary"+ext))
		if err != nil {
			t.Fatalf("result document missing: %v", err)
		}
		if strings.Contains(string(data), "one-worker.json") {
			t.Errorf("a local path leaked into the %s result", ext)
		}
	}

	// Neither the manifest nor a bundle may share the result directory.
	dir := t.TempDir()
	data, err := os.ReadFile(fixture("one-worker.json"))
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(dir, "one-worker.json")
	if err := os.WriteFile(copied, data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = invoke("summary", "--out-dir", dir, "--bundle", bundleW1+copied, fixture("manifest.json"))
	if code != exitUsage || !strings.Contains(stderr, "stored separately") {
		t.Fatalf("want exit %d and an explanation, got %d: %s", exitUsage, code, stderr)
	}
}

func TestSummaryUsageErrors(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent.json")
	w1 := bundleW1 + fixture("one-worker.json")
	for name, args := range map[string][]string{
		"no manifest":     {"summary"},
		"two manifests":   {"summary", fixture("manifest.json"), fixture("manifest.json")},
		"absent manifest": {"summary", absent},
		"absent bundle":   {"summary", "--bundle", bundleW1 + absent, fixture("manifest.json")},
		"no bundle name":  {"summary", "--bundle", "one-worker.json", fixture("manifest.json")},
		"repeated bundle": {"summary", "--bundle", w1, "--bundle", w1, fixture("manifest.json")},
		"unknown format":  {"summary", "--format", "xml", fixture("manifest.json")},
	} {
		t.Run(name, func(t *testing.T) {
			if code, stdout, stderr := invoke(args...); code != exitUsage || stdout != "" || stderr == "" {
				t.Fatalf("want exit %d with an explanation, got %d: %s%s", exitUsage, code, stdout, stderr)
			}
		})
	}
}
