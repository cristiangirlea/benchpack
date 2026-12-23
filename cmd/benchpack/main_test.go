package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests drive the CLI entry point against the synthetic fixtures.

func fixture(name string) string {
	return filepath.Join("..", "..", "examples", "people-index", name)
}

func invoke(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestValidatePrintsMarkdownByDefault(t *testing.T) {
	code, stdout, stderr := invoke("validate", fixture("one-worker.json"))
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, "- Result: **valid**") || !strings.Contains(stdout, "people-index-synthetic-w1") {
		t.Fatalf("unexpected output:\n%s", stdout)
	}
}

func TestValidateJSONFormat(t *testing.T) {
	code, stdout, stderr := invoke("validate", "--format", "json", fixture("one-worker.json"))
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "{") || !strings.Contains(stdout, `"report_version": "benchpack-validation/v0.1"`) {
		t.Fatalf("unexpected output:\n%s", stdout)
	}
}

func TestValidateWithArtifact(t *testing.T) {
	marker := fixture(filepath.Join("artifacts", "synthetic-marker.txt"))

	code, stdout, stderr := invoke("validate", "--artifact", "synthetic-marker="+marker, fixture("one-worker.json"))
	if code != exitOK || !strings.Contains(stdout, "| synthetic-marker | verified |") {
		t.Fatalf("exit %d, stderr: %s\n%s", code, stderr, stdout)
	}

	wrong := filepath.Join(t.TempDir(), "wrong.txt")
	if err := os.WriteFile(wrong, []byte("different bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = invoke("validate", "--artifact", "synthetic-marker="+wrong, fixture("one-worker.json"))
	if code != exitNegative || !strings.Contains(stdout, "artifact_digest_mismatch") {
		t.Fatalf("a wrong artifact digest must exit %d, got %d\n%s", exitNegative, code, stdout)
	}
}

func TestResultsAreWrittenSeparatelyFromInputs(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "results")
	code, _, stderr := invoke("compare",
		"--baseline", fixture("one-worker.json"),
		"--candidate", fixture("three-workers.json"),
		"--vary", "dimensions.worker_count",
		"--out-dir", outDir,
	)
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	base := "people-index-synthetic-w1__vs__people-index-synthetic-w3.comparison"
	for _, ext := range []string{".json", ".md"} {
		data, err := os.ReadFile(filepath.Join(outDir, base+ext))
		if err != nil {
			t.Fatalf("result document missing: %v", err)
		}
		if !strings.Contains(string(data), "comparable") {
			t.Fatalf("unexpected content in %s", base+ext)
		}
	}

	code, _, stderr = invoke("validate", "--out-dir", outDir, fixture("three-workers.json"))
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(outDir, "people-index-synthetic-w3.validation.json")); err != nil {
		t.Fatalf("validation result missing: %v", err)
	}
}

func TestResultDirectoryMustNotHoldTheInput(t *testing.T) {
	// Copy a fixture into a scratch directory, then ask for results there.
	dir := t.TempDir()
	data, err := os.ReadFile(fixture("one-worker.json"))
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "one-worker.json")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := invoke("validate", "--out-dir", dir, input)
	if code != exitUsage || !strings.Contains(stderr, "stored separately") {
		t.Fatalf("want exit %d and an explanation, got %d: %s", exitUsage, code, stderr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("nothing may be written next to the input, found %d entries", len(entries))
	}
}

func TestCompareExitCodes(t *testing.T) {
	code, stdout, _ := invoke("compare",
		"--baseline", fixture("one-worker.json"),
		"--candidate", fixture("three-workers-output-mismatch.json"),
		"--vary", "dimensions.worker_count",
	)
	if code != exitNegative || !strings.Contains(stdout, "**correctness_failure**") {
		t.Fatalf("a correctness failure must exit %d, got %d\n%s", exitNegative, code, stdout)
	}

	code, stdout, _ = invoke("compare",
		"--baseline", fixture("one-worker.json"),
		"--candidate", fixture("three-workers.json"),
	)
	if code != exitNegative || !strings.Contains(stdout, "**not_comparable**") {
		t.Fatalf("an unnamed change must exit %d, got %d\n%s", exitNegative, code, stdout)
	}

	code, _, _ = invoke("compare", "--baseline", fixture("one-worker.json"))
	if code != exitUsage {
		t.Fatalf("a missing --candidate must exit %d, got %d", exitUsage, code)
	}
}

func TestDigestCommand(t *testing.T) {
	code, stdout, stderr := invoke("digest", fixture(filepath.Join("artifacts", "synthetic-marker.txt")))
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	const want = "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  "
	if !strings.HasPrefix(stdout, want) {
		t.Fatalf("unexpected digest line: %s", stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	if code, _, _ := invoke(); code != exitUsage {
		t.Fatalf("no arguments must exit %d, got %d", exitUsage, code)
	}
	if code, _, _ := invoke("frobnicate"); code != exitUsage {
		t.Fatalf("unknown command must exit %d, got %d", exitUsage, code)
	}
	if code, _, _ := invoke("validate"); code != exitUsage {
		t.Fatalf("validate without a path must exit %d, got %d", exitUsage, code)
	}
	if code, _, _ := invoke("validate", "--format", "xml", fixture("one-worker.json")); code != exitUsage {
		t.Fatalf("unknown format must exit %d, got %d", exitUsage, code)
	}
	if code, _, _ := invoke("validate", filepath.Join(t.TempDir(), "absent.json")); code != exitUsage {
		t.Fatalf("missing input must exit %d, got %d", exitUsage, code)
	}
	if code, _, _ := invoke("validate", "--artifact", "no-equals-sign", fixture("one-worker.json")); code != exitUsage {
		t.Fatalf("malformed --artifact must exit %d, got %d", exitUsage, code)
	}
}
