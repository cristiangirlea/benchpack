// Package hyperfine turns one result of a Hyperfine JSON export, plus metadata
// the user wrote, into a BenchPack evidence bundle.
//
// It works on bytes only: it runs nothing and opens no file. Only what the
// export states per run is imported. Everything else a bundle needs has to be
// in the metadata; a missing value is an error, never a guess.
package hyperfine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/cristiangirlea/benchpack/internal/bundle"
)

// MetadataVersion is the only metadata document schema this version accepts.
const MetadataVersion = "benchpack-hyperfine-metadata/v0.1"

// Names the importer gives to what it takes from the export.
const (
	MetricName   = "wall_time"
	MetricUnit   = "s"
	ArtifactName = "hyperfine-export"
)

// export is Hyperfine's --export-json document.
type export struct {
	Results []result `json:"results"`
}

// result lists every field Hyperfine is known to write, so that strict
// decoding rejects anything else. Hyperfine reports user, system and the
// statistics per command, not per run, so they never become run metrics.
type result struct {
	Command         string            `json:"command"`
	Mean            *float64          `json:"mean"`
	Stddev          *float64          `json:"stddev"`
	Median          *float64          `json:"median"`
	User            *float64          `json:"user"`
	System          *float64          `json:"system"`
	Min             *float64          `json:"min"`
	Max             *float64          `json:"max"`
	Times           []*float64        `json:"times"`
	MemoryUsageByte json.RawMessage   `json:"memory_usage_byte"`
	ExitCodes       []*int64          `json:"exit_codes"`
	Parameters      map[string]string `json:"parameters"`
}

// metadata mirrors the bundle document, so findings from bundle.Validate point
// at the field to fix. It has no place for runs or metrics.
type metadata struct {
	SchemaVersion  string               `json:"schema_version"`
	BundleID       string               `json:"bundle_id"`
	Synthetic      *bool                `json:"synthetic"`
	Hyperfine      selector             `json:"hyperfine"`
	Source         source               `json:"source"`
	Workload       bundle.Workload      `json:"workload"`
	Environment    bundle.Environment   `json:"environment"`
	ResourceCaps   []bundle.ResourceCap `json:"resource_caps"`
	Dimensions     map[string]string    `json:"dimensions"`
	Measurement    measurement          `json:"measurement"`
	ExpectedOutput *bundle.Output       `json:"expected_output"`
	RunOutputs     []*bundle.Output     `json:"run_outputs"`
	Artifacts      []bundle.Artifact    `json:"artifacts"`
	Provenance     bundle.Provenance    `json:"provenance"`
}

// selector names the one export result to import, by exact match.
type selector struct {
	Command    string            `json:"command"`
	Parameters map[string]string `json:"parameters"`
}

// source is bundle.Source with a dirty flag whose absence can be noticed.
type source struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Dirty      *bool  `json:"dirty"`
}

type measurement struct {
	Boundary    string `json:"boundary"`
	RepeatCount int    `json:"repeat_count"`
}

type importer struct {
	findings []bundle.Finding
}

func (im *importer) add(severity, code, path, format string, args ...any) {
	im.findings = append(im.findings, bundle.Finding{
		Severity: severity,
		Code:     code,
		Path:     path,
		Message:  fmt.Sprintf(format, args...),
	})
}

func (im *importer) errorf(code, path, format string, args ...any) {
	im.add(bundle.SeverityError, code, path, format, args...)
}

// Import builds a validated bundle from raw export and metadata documents. The
// bundle is nil when any finding has error severity.
func Import(exportData, metadataData []byte) (*bundle.Bundle, []bundle.Finding) {
	im := &importer{findings: []bundle.Finding{}}

	var exp export
	if err := bundle.DecodeStrict(exportData, &exp); err != nil {
		im.errorf("invalid_export", "export", "not a supported Hyperfine JSON export: %v", err)
	}
	var meta metadata
	if err := bundle.DecodeStrict(metadataData, &meta); err != nil {
		im.errorf("invalid_metadata", "metadata", "not a valid import metadata document: %v", err)
	}
	if bundle.HasErrors(im.findings) {
		return nil, im.findings
	}

	im.checkMetadata(&meta)
	index := im.selectResult(exp.Results, meta.Hyperfine)
	if index < 0 {
		return nil, im.findings
	}
	selected := &exp.Results[index]
	im.checkResult(fmt.Sprintf("export.results[%d]", index), selected)
	if meta.RunOutputs != nil && len(meta.RunOutputs) != len(selected.Times) {
		im.errorf("run_output_count_mismatch", "metadata.run_outputs", "run_outputs has %d entries but the export has %d runs; give one entry per run in export order, null where the output was not recorded", len(meta.RunOutputs), len(selected.Times))
	}
	if bundle.HasErrors(im.findings) {
		return nil, im.findings
	}

	b := build(&meta, selected, index, exportData)
	im.findings = append(im.findings, bundle.Validate(b)...)
	if bundle.HasErrors(im.findings) {
		return nil, im.findings
	}
	return b, im.findings
}

// checkMetadata covers what bundle.Validate cannot see: the metadata version
// and booleans whose absence would otherwise read as false.
func (im *importer) checkMetadata(meta *metadata) {
	if meta.SchemaVersion != MetadataVersion {
		im.errorf("unsupported_metadata_schema", "metadata.schema_version", "schema_version must be %q, got %q", MetadataVersion, meta.SchemaVersion)
	}
	if meta.Synthetic == nil {
		im.errorf("missing_field", "metadata.synthetic", "synthetic must be stated as true or false")
	}
	if meta.Source.Dirty == nil {
		im.errorf("missing_field", "metadata.source.dirty", "source.dirty must be stated as true or false; the export does not record it")
	}
}

// selectResult returns the index of the only result whose command and
// parameters equal the selector, or -1 after recording why there is none.
func (im *importer) selectResult(results []result, want selector) int {
	if len(results) == 0 {
		im.errorf("unsupported_export", "export.results", "the export holds no results")
		return -1
	}
	if want.Command == "" {
		im.errorf("missing_field", "metadata.hyperfine.command", "hyperfine.command is required; it must equal the command recorded in the export")
		return -1
	}
	matches := []int{}
	sameCommand := false
	recorded := make([]string, 0, len(results))
	for i, r := range results {
		recorded = append(recorded, fmt.Sprintf("%q", r.Command))
		if r.Command != want.Command {
			continue
		}
		sameCommand = true
		if maps.Equal(r.Parameters, want.Parameters) {
			matches = append(matches, i)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0]
	case len(matches) > 1:
		im.errorf("ambiguous_command", "metadata.hyperfine", "%d results in the export have this command and these parameters; export them separately", len(matches))
	case sameCommand:
		im.errorf("parameters_mismatch", "metadata.hyperfine.parameters", "the export records this command with other parameters; hyperfine.parameters must equal them exactly")
	default:
		im.errorf("command_not_found", "metadata.hyperfine.command", "the export has no result for command %q; it records %s", want.Command, strings.Join(recorded, ", "))
	}
	return -1
}

// checkResult rejects a result without usable per-run data, and one whose
// statistics do not describe its own times (an edited or truncated export).
func (im *importer) checkResult(path string, r *result) {
	if len(r.Times) == 0 {
		im.errorf("unsupported_export", path+".times", "the export has no per-run times; statistics cannot stand in for the runs")
	}
	if len(r.ExitCodes) == 0 {
		im.errorf("unsupported_export", path+".exit_codes", "the export has no per-run exit codes, so failed runs cannot be told apart")
	} else if len(r.ExitCodes) != len(r.Times) {
		im.errorf("inconsistent_export", path+".exit_codes", "the export has %d times but %d exit codes", len(r.Times), len(r.ExitCodes))
	}

	timesValid := len(r.Times) > 0
	for i, value := range r.Times {
		if value == nil || *value < 0 {
			timesValid = false
			im.errorf("invalid_time", fmt.Sprintf("%s.times[%d]", path, i), "every time must be a number of seconds that is not negative")
		}
	}
	if timesValid {
		lo, hi, sum := *r.Times[0], *r.Times[0], 0.0
		for _, value := range r.Times {
			lo = math.Min(lo, *value)
			hi = math.Max(hi, *value)
			sum += *value
		}
		im.checkStatistic(path+".min", r.Min, lo)
		im.checkStatistic(path+".max", r.Max, hi)
		im.checkStatistic(path+".mean", r.Mean, sum/float64(len(r.Times)))
	}

	if len(r.MemoryUsageByte) > 0 && string(r.MemoryUsageByte) != "null" {
		im.add(bundle.SeverityWarning, "metric_not_imported", path+".memory_usage_byte", "memory usage is not imported; only the per-run times are")
	}
}

// checkStatistic allows for floating-point summation order, nothing more.
func (im *importer) checkStatistic(path string, stated *float64, actual float64) {
	if stated == nil {
		im.errorf("unsupported_export", path, "the export does not state this statistic")
		return
	}
	if math.Abs(*stated-actual) > 1e-9*math.Max(math.Abs(*stated), math.Abs(actual)) {
		im.errorf("inconsistent_export", path, "the export states %s but its times give %s", bundle.FormatNumber(*stated), bundle.FormatNumber(actual))
	}
}

// build assembles the bundle. Its input has passed every check above.
func build(meta *metadata, r *result, index int, exportData []byte) *bundle.Bundle {
	runs := make([]bundle.Run, 0, len(r.Times))
	for i, seconds := range r.Times {
		run := bundle.Run{
			RunID:   fmt.Sprintf("r%d", i+1),
			Status:  bundle.StatusMeasured,
			Metrics: map[string]*float64{MetricName: seconds},
		}
		if code := r.ExitCodes[i]; code == nil {
			run.Status = bundle.StatusFailed
			run.Reason = "hyperfine recorded no exit code for this run"
		} else if *code != 0 {
			run.Status = bundle.StatusFailed
			run.Reason = fmt.Sprintf("hyperfine recorded exit code %d", *code)
		}
		if meta.RunOutputs != nil {
			run.Output = meta.RunOutputs[i]
		}
		runs = append(runs, run)
	}

	sum := sha256.Sum256(exportData)
	artifacts := append([]bundle.Artifact{}, meta.Artifacts...)
	artifacts = append(artifacts, bundle.Artifact{
		Name:        ArtifactName,
		SHA256:      "sha256:" + hex.EncodeToString(sum[:]),
		Description: fmt.Sprintf("Hyperfine JSON export the runs were imported from: results[%d], command %q", index, r.Command),
	})

	return &bundle.Bundle{
		SchemaVersion: bundle.SchemaVersion,
		BundleID:      meta.BundleID,
		Synthetic:     *meta.Synthetic,
		Source: bundle.Source{
			Repository: meta.Source.Repository,
			Commit:     meta.Source.Commit,
			Dirty:      *meta.Source.Dirty,
		},
		Workload:     meta.Workload,
		Environment:  meta.Environment,
		ResourceCaps: meta.ResourceCaps,
		Dimensions:   meta.Dimensions,
		Measurement: bundle.Measurement{
			Boundary:    meta.Measurement.Boundary,
			RepeatCount: meta.Measurement.RepeatCount,
			Metrics:     []bundle.MetricDecl{{Name: MetricName, Unit: MetricUnit}},
		},
		ExpectedOutput: meta.ExpectedOutput,
		Artifacts:      artifacts,
		Runs:           runs,
		Provenance:     meta.Provenance,
	}
}
