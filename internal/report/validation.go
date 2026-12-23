// Package report builds the validation result document and renders result
// documents as deterministic JSON and Markdown. Nothing here reads a clock,
// an environment variable, or a local path into the output.
package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/cristiangirlea/benchpack/internal/bundle"
)

// ValidationVersion identifies the validation result document format.
const ValidationVersion = "benchpack-validation/v0.1"

// Component is one fingerprint component.
type Component struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Validation is the result document of validating one bundle.
type Validation struct {
	ReportVersion string                 `json:"report_version"`
	InputSHA256   string                 `json:"input_sha256"`
	BundleID      string                 `json:"bundle_id"`
	Synthetic     bool                   `json:"synthetic"`
	Valid         bool                   `json:"valid"`
	Fingerprint   string                 `json:"comparison_fingerprint"`
	RunCounts     bundle.RunCounts       `json:"run_counts"`
	Findings      []bundle.Finding       `json:"findings"`
	Artifacts     []bundle.ArtifactCheck `json:"artifacts"`
	Runs          []bundle.RunView       `json:"runs"`
	Components    []Component            `json:"components"`
	Provenance    bundle.Provenance      `json:"provenance"`
}

// BuildValidation validates one raw bundle document. supplied maps declared
// artifact names to explicitly given local file paths; it may be nil.
func BuildValidation(data []byte, supplied map[string]string) *Validation {
	sum := sha256.Sum256(data)
	v := &Validation{
		ReportVersion: ValidationVersion,
		InputSHA256:   "sha256:" + hex.EncodeToString(sum[:]),
		Findings:      []bundle.Finding{},
		Artifacts:     []bundle.ArtifactCheck{},
		Runs:          []bundle.RunView{},
		Components:    []Component{},
	}

	b, err := bundle.Parse(data)
	if err != nil {
		v.Findings = append(v.Findings, bundle.Finding{
			Severity: bundle.SeverityError,
			Code:     "invalid_document",
			Path:     "",
			Message:  err.Error(),
		})
		return v
	}

	v.BundleID = b.BundleID
	v.Synthetic = b.Synthetic
	v.Provenance = b.Provenance
	v.RunCounts = bundle.CountRuns(b)
	v.Runs = bundle.Views(b)
	v.Findings = bundle.Validate(b)

	checks, artifactFindings := bundle.VerifyArtifacts(b, supplied)
	v.Artifacts = checks
	v.Findings = append(v.Findings, artifactFindings...)
	v.Valid = !bundle.HasErrors(v.Findings)

	components := bundle.Components(b)
	keys := make([]string, 0, len(components))
	for k := range components {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v.Components = append(v.Components, Component{Key: k, Value: components[k]})
	}
	if v.Valid {
		v.Fingerprint = bundle.Fingerprint(components)
	}
	return v
}

// JSON renders any result document as indented JSON with a trailing newline.
// Struct field order is fixed and map keys are sorted by encoding/json, so
// equal inputs always give equal bytes.
func JSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
