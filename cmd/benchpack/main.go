// Command benchpack imports, validates, summarises and compares benchmark
// evidence bundles.
//
// It reads only the files named on the command line, writes only into the
// directory given by --out-dir, and never opens a network connection.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/compare"
	"github.com/cristiangirlea/benchpack/internal/hyperfine"
	"github.com/cristiangirlea/benchpack/internal/manifest"
	"github.com/cristiangirlea/benchpack/internal/report"
)

const version = "0.1.0"

// Exit codes.
const (
	exitOK       = 0 // bundle valid / bundles comparable / summary complete / bundle imported
	exitNegative = 1 // bundle invalid / any other verdict / import refused
	exitUsage    = 2 // bad invocation or local I/O error
)

const usageText = `benchpack ` + version + ` - benchmark evidence bundle validator

Usage:
  benchpack validate [--artifact name=path]... [--out-dir DIR] [--format markdown|json] BUNDLE.json
  benchpack compare --baseline A.json --candidate B.json [--vary KEY] [--out-dir DIR] [--format markdown|json]
  benchpack summary [--bundle bundle_id=path]... [--out-dir DIR] [--format markdown|json] MANIFEST.json
  benchpack import hyperfine --export EXPORT.json --metadata META.json [--out-dir DIR]
  benchpack digest FILE...
  benchpack version

Flags must come before positional arguments.

import turns one result of an existing Hyperfine JSON export into a bundle.
It never runs Hyperfine. The metadata document must state everything the
export does not record. The bundle goes to standard output, or to
DIR/<bundle_id>.json, which must not exist yet; findings go to standard error.

summary checks every bundle a manifest declares and summarises each one on its
own. A declared bundle without a --bundle file is reported as unknown.

For validate, compare and summary, without --out-dir the result is printed to
standard output in --format; with it both the JSON and the Markdown result are
written there. For every command that directory must not hold an input document.

--vary names the single component that was deliberately changed, for
example dimensions.worker_count or environment.host_class. Every other
component must be identical.

Exit codes: 0 valid/comparable/complete/imported, 1 invalid, not imported or
any other verdict, 2 usage or I/O error.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
	switch args[0] {
	case "validate":
		return cmdValidate(args[1:], stdout, stderr)
	case "compare":
		return cmdCompare(args[1:], stdout, stderr)
	case "summary":
		return cmdSummary(args[1:], stdout, stderr)
	case "import":
		return cmdImport(args[1:], stdout, stderr)
	case "digest":
		return cmdDigest(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, version)
		return exitOK
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return exitOK
	default:
		fmt.Fprintf(stderr, "benchpack: unknown command %q\n\n", args[0])
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
}

// namedPaths collects repeated name=path flag values, for --artifact and
// --bundle.
type namedPaths map[string]string

func (p namedPaths) String() string { return "" }

func (p namedPaths) Set(value string) error {
	name, path, ok := strings.Cut(value, "=")
	if !ok || name == "" || path == "" {
		return errors.New("expected name=path")
	}
	if _, duplicate := p[name]; duplicate {
		return fmt.Errorf("%q supplied more than once", name)
	}
	p[name] = path
	return nil
}

func cmdValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	artifacts := namedPaths{}
	fs.Var(artifacts, "artifact", "name=path of a declared artifact to verify (repeatable)")
	outDir := fs.String("out-dir", "", "directory for result documents (must not hold the input)")
	format := fs.String("format", "markdown", "stdout format when --out-dir is not set: markdown or json")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "benchpack validate: exactly one bundle path is required (flags go before it)")
		return exitUsage
	}
	input := fs.Arg(0)

	data, err := os.ReadFile(input)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack validate: %v\n", err)
		return exitUsage
	}

	result := report.BuildValidation(data, artifacts)
	jsonBytes, err := report.JSON(result)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack validate: %v\n", err)
		return exitUsage
	}
	markdown := report.ValidationMarkdown(result)

	base := safeName(result.BundleID) + ".validation"
	if err := emit(stdout, *outDir, *format, []string{input}, base, jsonBytes, markdown); err != nil {
		fmt.Fprintf(stderr, "benchpack validate: %v\n", err)
		return exitUsage
	}
	if !result.Valid {
		return exitNegative
	}
	return exitOK
}

func cmdCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	baselinePath := fs.String("baseline", "", "baseline bundle document")
	candidatePath := fs.String("candidate", "", "candidate bundle document")
	vary := fs.String("vary", "", "the one deliberately changed component, e.g. dimensions.worker_count")
	outDir := fs.String("out-dir", "", "directory for result documents (must not hold an input)")
	format := fs.String("format", "markdown", "stdout format when --out-dir is not set: markdown or json")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 || *baselinePath == "" || *candidatePath == "" {
		fmt.Fprintln(stderr, "benchpack compare: --baseline and --candidate are required and no positional arguments are accepted")
		return exitUsage
	}

	baselineData, err := os.ReadFile(*baselinePath)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack compare: %v\n", err)
		return exitUsage
	}
	candidateData, err := os.ReadFile(*candidatePath)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack compare: %v\n", err)
		return exitUsage
	}

	result := compare.Compare(baselineData, candidateData, *vary)
	jsonBytes, err := report.JSON(result)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack compare: %v\n", err)
		return exitUsage
	}
	markdown := report.ComparisonMarkdown(result)

	base := safeName(result.Baseline.BundleID) + "__vs__" + safeName(result.Candidate.BundleID) + ".comparison"
	if err := emit(stdout, *outDir, *format, []string{*baselinePath, *candidatePath}, base, jsonBytes, markdown); err != nil {
		fmt.Fprintf(stderr, "benchpack compare: %v\n", err)
		return exitUsage
	}
	if result.Verdict != compare.VerdictComparable {
		return exitNegative
	}
	return exitOK
}

// cmdSummary reads only the manifest and the files named with --bundle. A named
// file that cannot be read is an I/O error, not missing evidence.
func cmdSummary(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("summary", flag.ContinueOnError)
	fs.SetOutput(stderr)
	paths := namedPaths{}
	fs.Var(paths, "bundle", "bundle_id=path of a declared bundle document (repeatable)")
	outDir := fs.String("out-dir", "", "directory for result documents (must not hold an input)")
	format := fs.String("format", "markdown", "stdout format when --out-dir is not set: markdown or json")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "benchpack summary: exactly one manifest path is required (flags go before it)")
		return exitUsage
	}
	inputs := []string{fs.Arg(0)}

	manifestData, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "benchpack summary: %v\n", err)
		return exitUsage
	}
	names := make([]string, 0, len(paths))
	for name := range paths {
		names = append(names, name)
	}
	sort.Strings(names)
	supplied := map[string][]byte{}
	for _, name := range names {
		data, err := os.ReadFile(paths[name])
		if err != nil {
			fmt.Fprintf(stderr, "benchpack summary: %v\n", err)
			return exitUsage
		}
		supplied[name] = data
		inputs = append(inputs, paths[name])
	}

	result := manifest.Summarize(manifestData, supplied)
	jsonBytes, err := report.JSON(result)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack summary: %v\n", err)
		return exitUsage
	}
	markdown := report.SummaryMarkdown(result)

	base := safeName(result.ManifestID) + ".summary"
	if err := emit(stdout, *outDir, *format, inputs, base, jsonBytes, markdown); err != nil {
		fmt.Fprintf(stderr, "benchpack summary: %v\n", err)
		return exitUsage
	}
	if result.Verdict != manifest.VerdictComplete {
		return exitNegative
	}
	return exitOK
}

// cmdImport prints or writes a bundle document. Findings go to stderr, so
// stdout holds either a complete bundle or nothing.
func cmdImport(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "hyperfine" {
		fmt.Fprintln(stderr, "benchpack import: the source format is required; only \"hyperfine\" is supported")
		return exitUsage
	}
	fs := flag.NewFlagSet("import hyperfine", flag.ContinueOnError)
	fs.SetOutput(stderr)
	exportPath := fs.String("export", "", "local file written by hyperfine --export-json")
	metadataPath := fs.String("metadata", "", "import metadata document you wrote")
	outDir := fs.String("out-dir", "", "directory for the bundle document (must not hold an input)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 || *exportPath == "" || *metadataPath == "" {
		fmt.Fprintln(stderr, "benchpack import hyperfine: --export and --metadata are required and no positional arguments are accepted")
		return exitUsage
	}

	exportData, err := os.ReadFile(*exportPath)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack import hyperfine: %v\n", err)
		return exitUsage
	}
	metadataData, err := os.ReadFile(*metadataPath)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack import hyperfine: %v\n", err)
		return exitUsage
	}

	b, findings := hyperfine.Import(exportData, metadataData)
	for _, f := range findings {
		fmt.Fprintf(stderr, "%s %s %s: %s\n", f.Severity, f.Code, f.Path, f.Message)
	}
	if b == nil {
		fmt.Fprintln(stderr, "benchpack import hyperfine: nothing was imported")
		return exitNegative
	}

	data, err := report.JSON(b)
	if err != nil {
		fmt.Fprintf(stderr, "benchpack import hyperfine: %v\n", err)
		return exitUsage
	}
	if *outDir == "" {
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "benchpack import hyperfine: %v\n", err)
			return exitUsage
		}
		return exitOK
	}
	absOut, err := prepareOutDir(*outDir, []string{*exportPath, *metadataPath})
	if err == nil {
		err = writeNew(filepath.Join(absOut, b.BundleID+".json"), data)
	}
	if err != nil {
		fmt.Fprintf(stderr, "benchpack import hyperfine: %v\n", err)
		return exitUsage
	}
	fmt.Fprintf(stdout, "wrote %s\n", filepath.Join(*outDir, b.BundleID+".json"))
	return exitOK
}

func cmdDigest(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "benchpack digest: at least one file path is required")
		return exitUsage
	}
	for _, path := range args {
		digest, err := bundle.HashFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "benchpack digest: %v\n", err)
			return exitUsage
		}
		fmt.Fprintf(stdout, "%s  %s\n", digest, path)
	}
	return exitOK
}

// safeName returns a bundle or manifest id usable in a file name, or a fixed fallback
// when the id did not pass validation.
func safeName(id string) string {
	if bundle.ValidID(id) {
		return id
	}
	return "unidentified"
}

// emit prints one format to stdout, or writes both result documents into
// outDir after checking that outDir does not hold an input document.
func emit(stdout io.Writer, outDir, format string, inputs []string, base string, jsonBytes, markdown []byte) error {
	if format != "markdown" && format != "json" {
		return fmt.Errorf("unknown --format %q (want markdown or json)", format)
	}
	if outDir == "" {
		payload := markdown
		if format == "json" {
			payload = jsonBytes
		}
		_, err := stdout.Write(payload)
		return err
	}

	absOut, err := prepareOutDir(outDir, inputs)
	if err != nil {
		return err
	}
	jsonPath := filepath.Join(absOut, base+".json")
	markdownPath := filepath.Join(absOut, base+".md")
	if err := os.WriteFile(jsonPath, jsonBytes, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(markdownPath, markdown, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s\n", filepath.Join(outDir, base+".json"))
	fmt.Fprintf(stdout, "wrote %s\n", filepath.Join(outDir, base+".md"))
	return nil
}

// prepareOutDir creates outDir and returns its absolute path, unless it holds
// one of the input documents.
func prepareOutDir(outDir string, inputs []string) (string, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	for _, input := range inputs {
		absInput, err := filepath.Abs(input)
		if err != nil {
			return "", err
		}
		if samePath(absOut, filepath.Dir(absInput)) {
			return "", fmt.Errorf("result directory %s also holds the input %s; results must be stored separately from inputs", outDir, input)
		}
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return "", err
	}
	return absOut, nil
}

// writeNew writes a file that must not exist yet. An imported bundle is
// evidence, so an earlier one is never replaced.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
