package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hyperfineFixture(name string) string {
	return filepath.Join("..", "..", "examples", "hyperfine", name)
}

// importTo imports one synthetic result into dir and returns the bundle path.
func importTo(t *testing.T, dir, metadata, bundleID string) string {
	t.Helper()
	code, _, stderr := invoke("import", "hyperfine",
		"--export", hyperfineFixture("export.json"),
		"--metadata", metadata,
		"--out-dir", dir,
	)
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	return filepath.Join(dir, bundleID+".json")
}

// editedMetadata writes a changed copy of a metadata fixture.
func editedMetadata(t *testing.T, name, old, updated string) string {
	t.Helper()
	data, err := os.ReadFile(hyperfineFixture(name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("test setup: %q not found in %s", old, name)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, updated, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportedBundlesGoThroughTheCompareGates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bundles")
	baseline := importTo(t, dir, hyperfineFixture("one-worker.metadata.json"), "widget-sort-synthetic-w1")
	candidate := importTo(t, dir, hyperfineFixture("three-workers.metadata.json"), "widget-sort-synthetic-w3")

	code, stdout, stderr := invoke("validate", "--artifact", "hyperfine-export="+hyperfineFixture("export.json"), baseline)
	if code != exitOK || !strings.Contains(stdout, "| hyperfine-export | verified |") {
		t.Fatalf("exit %d, stderr: %s\n%s", code, stderr, stdout)
	}

	code, stdout, _ = invoke("compare", "--baseline", baseline, "--candidate", candidate, "--vary", "dimensions.worker_count")
	if code != exitOK || !strings.Contains(stdout, "**comparable**") {
		t.Fatalf("want comparable, got exit %d\n%s", code, stdout)
	}

	// Sharing one export says nothing about comparability.
	code, stdout, _ = invoke("compare", "--baseline", baseline, "--candidate", candidate)
	if code != exitNegative || !strings.Contains(stdout, "**not_comparable**") {
		t.Fatalf("want not_comparable, got exit %d\n%s", code, stdout)
	}

	wrongOutput := editedMetadata(t, "three-workers.metadata.json", `{ "count": 100,`, `{ "count": 99,`)
	mismatch := importTo(t, filepath.Join(t.TempDir(), "bundles"), wrongOutput, "widget-sort-synthetic-w3")
	code, stdout, _ = invoke("compare", "--baseline", baseline, "--candidate", mismatch, "--vary", "dimensions.worker_count")
	if code != exitNegative || !strings.Contains(stdout, "**correctness_failure**") {
		t.Fatalf("want correctness_failure, got exit %d\n%s", code, stdout)
	}

	noOutput := editedMetadata(t, "three-workers.metadata.json",
		`{ "count": 100, "digest": "sha256:ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11ba5eba11" }`, `null`)
	unverified := importTo(t, filepath.Join(t.TempDir(), "bundles"), noOutput, "widget-sort-synthetic-w3")
	code, stdout, _ = invoke("compare", "--baseline", baseline, "--candidate", unverified, "--vary", "dimensions.worker_count")
	if code != exitNegative || !strings.Contains(stdout, "**correctness_unverified**") {
		t.Fatalf("want correctness_unverified, got exit %d\n%s", code, stdout)
	}
}

func TestImportPrintsOnlyTheBundle(t *testing.T) {
	code, stdout, stderr := invoke("import", "hyperfine",
		"--export", hyperfineFixture("export.json"),
		"--metadata", hyperfineFixture("one-worker.metadata.json"),
	)
	if code != exitOK || stderr != "" {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "{\n  \"schema_version\": \"benchpack/v0.1\"") || !strings.HasSuffix(stdout, "}\n") {
		t.Fatalf("unexpected output:\n%s", stdout)
	}
}

func TestRefusedImportWritesNothing(t *testing.T) {
	metadata := editedMetadata(t, "one-worker.metadata.json", `"synthetic": true,`, ``)
	outDir := filepath.Join(t.TempDir(), "bundles")
	code, stdout, stderr := invoke("import", "hyperfine",
		"--export", hyperfineFixture("export.json"), "--metadata", metadata, "--out-dir", outDir)
	if code != exitNegative || stdout != "" || !strings.Contains(stderr, "missing_field metadata.synthetic") {
		t.Fatalf("exit %d, stdout: %s, stderr: %s", code, stdout, stderr)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatalf("a refused import must not create %s (stat error: %v)", outDir, err)
	}
}

func TestImportNeverReplacesAFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bundles")
	metadata := hyperfineFixture("one-worker.metadata.json")
	path := importTo(t, dir, metadata, "widget-sort-synthetic-w1")
	if err := os.WriteFile(path, []byte("earlier evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := invoke("import", "hyperfine",
		"--export", hyperfineFixture("export.json"), "--metadata", metadata, "--out-dir", dir); code != exitUsage {
		t.Fatalf("an existing bundle must exit %d, got %d", exitUsage, code)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "earlier evidence" {
		t.Fatalf("the existing file was changed: %q, %v", data, err)
	}

	code, _, stderr := invoke("import", "hyperfine",
		"--export", hyperfineFixture("export.json"), "--metadata", metadata, "--out-dir", hyperfineFixture(""))
	if code != exitUsage || !strings.Contains(stderr, "stored separately") {
		t.Fatalf("the input directory must be refused, got exit %d: %s", code, stderr)
	}
}

func TestImportUsageErrors(t *testing.T) {
	export, metadata := hyperfineFixture("export.json"), hyperfineFixture("one-worker.metadata.json")
	absent := filepath.Join(t.TempDir(), "absent.json")
	for name, args := range map[string][]string{
		"no format":          {"import"},
		"unsupported format": {"import", "pyperf", "--export", export, "--metadata", metadata},
		"no metadata":        {"import", "hyperfine", "--export", export},
		"no export":          {"import", "hyperfine", "--metadata", metadata},
		"extra argument":     {"import", "hyperfine", "--export", export, "--metadata", metadata, "extra"},
		"absent export":      {"import", "hyperfine", "--export", absent, "--metadata", metadata},
		"absent metadata":    {"import", "hyperfine", "--export", export, "--metadata", absent},
	} {
		t.Run(name, func(t *testing.T) {
			if code, stdout, stderr := invoke(args...); code != exitUsage || stdout != "" || stderr == "" {
				t.Fatalf("want exit %d with an explanation, got %d: %s%s", exitUsage, code, stdout, stderr)
			}
		})
	}
}
