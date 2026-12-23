// Package manifest checks a declared set of evidence bundles for completeness
// and summarises each one on its own.
//
// A manifest names the bundles that should exist. It works on bytes only and
// holds no paths: the caller says which document belongs to which name. A
// bundle nobody supplied stays in the summary as unknown. Bundles are never
// compared with each other here; that is what package compare is for.
package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/compare"
)

// SchemaVersion is the only manifest document schema this version accepts.
const SchemaVersion = "benchpack-manifest/v0.1"

// ReportVersion identifies the summary result document format.
const ReportVersion = "benchpack-summary/v0.1"

// ScopeStatement is attached to every summary.
const ScopeStatement = "Describes each listed bundle on its own. Bundles are not compared or ranked, and values from different bundles may not be comparable; use the compare command for that."

// Verdicts, in order of precedence.
const (
	VerdictInvalidInput       = "invalid_input"
	VerdictCorrectnessFailure = "correctness_failure"
	VerdictIncomplete         = "incomplete"
	VerdictComplete           = "complete"
)

// Bundle statuses.
const (
	StatusUnknown            = "unknown"
	StatusInvalid            = "invalid"
	StatusCorrectnessFailure = "correctness_failure"
	StatusIncomplete         = "incomplete"
	StatusComplete           = "complete"
)

// Digest statuses of a supplied document against the manifest.
const (
	DigestVerified = "verified"
	DigestMismatch = "mismatch"
	DigestUnknown  = "unknown"
)

// Manifest is the document that declares which bundles belong together.
type Manifest struct {
	SchemaVersion string        `json:"schema_version"`
	ManifestID    string        `json:"manifest_id"`
	Description   string        `json:"description,omitempty"`
	Bundles       []Declaration `json:"bundles"`
}

// Declaration names one expected bundle. SHA256 is the digest of the exact
// document bytes; nil means it was not declared.
type Declaration struct {
	BundleID string  `json:"bundle_id"`
	SHA256   *string `json:"sha256,omitempty"`
}

// Summary is the result document of checking one manifest. Totals is nil when
// the manifest itself is unusable.
type Summary struct {
	ReportVersion  string           `json:"report_version"`
	ManifestID     string           `json:"manifest_id"`
	ManifestSHA256 string           `json:"manifest_sha256"`
	Description    string           `json:"description"`
	Verdict        string           `json:"verdict"`
	Scope          string           `json:"scope"`
	Totals         *Totals          `json:"totals"`
	Findings       []bundle.Finding `json:"findings"`
	Bundles        []Entry          `json:"bundles"`
}

// Totals counts the declared bundles per status.
type Totals struct {
	Declared           int `json:"declared"`
	Complete           int `json:"complete"`
	Incomplete         int `json:"incomplete"`
	CorrectnessFailure int `json:"correctness_failure"`
	Invalid            int `json:"invalid"`
	Unknown            int `json:"unknown"`
}

// Entry is one declared bundle, in manifest order. Evidence is nil, meaning
// unknown, unless the supplied document is valid and is the declared one.
type Entry struct {
	BundleID       string           `json:"bundle_id"`
	Status         string           `json:"status"`
	DeclaredSHA256 *string          `json:"declared_sha256"`
	InputSHA256    *string          `json:"input_sha256"`
	DigestStatus   string           `json:"digest_status"`
	Findings       []bundle.Finding `json:"findings"`
	Evidence       *Evidence        `json:"evidence"`
}

// Evidence is what one accepted bundle states. Metrics is empty when
// MetricsNote gives a reason for withholding it.
type Evidence struct {
	Synthetic    bool              `json:"synthetic"`
	Workload     string            `json:"workload"`
	Dimensions   map[string]string `json:"dimensions"`
	Fingerprint  string            `json:"comparison_fingerprint"`
	RunCounts    bundle.RunCounts  `json:"run_counts"`
	OutputCounts OutputCounts      `json:"measured_output_counts"`
	Metrics      []Metric          `json:"metrics"`
	MetricsNote  string            `json:"metrics_note"`
}

// OutputCounts tallies the output status of the measured runs.
type OutputCounts struct {
	Match       int `json:"match"`
	Mismatch    int `json:"mismatch"`
	NotRecorded int `json:"not_recorded"`
}

// Metric is one declared metric over the measured runs of one bundle.
type Metric struct {
	Metric string         `json:"metric"`
	Unit   string         `json:"unit"`
	Sample compare.Sample `json:"sample"`
}

// Summarize checks a raw manifest document against the supplied raw bundle
// documents, keyed by the bundle_id each one is supplied for.
func Summarize(manifestData []byte, supplied map[string][]byte) *Summary {
	sum := sha256.Sum256(manifestData)
	s := &Summary{
		ReportVersion:  ReportVersion,
		ManifestSHA256: "sha256:" + hex.EncodeToString(sum[:]),
		Verdict:        VerdictInvalidInput,
		Scope:          ScopeStatement,
		Findings:       []bundle.Finding{},
		Bundles:        []Entry{},
	}

	var m Manifest
	if err := bundle.DecodeStrict(manifestData, &m); err != nil {
		s.Findings = append(s.Findings, finding(bundle.SeverityError, "invalid_document", "", "decode manifest: %v", err))
		return s
	}
	s.ManifestID = m.ManifestID
	s.Description = m.Description
	s.Findings = Validate(&m)
	if bundle.HasErrors(s.Findings) {
		return s
	}

	totals := &Totals{Declared: len(m.Bundles)}
	declared := map[string]bool{}
	for _, d := range m.Bundles {
		declared[d.BundleID] = true
		data, ok := supplied[d.BundleID]
		e := unknownEntry(d)
		if ok {
			e = checkBundle(d, data)
		}
		totals.add(e.Status)
		s.Bundles = append(s.Bundles, e)
	}
	s.Totals = totals

	names := make([]string, 0, len(supplied))
	for name := range supplied {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !declared[name] {
			s.Findings = append(s.Findings, finding(bundle.SeverityError, "undeclared_bundle", "bundles", "a document was supplied for bundle %q, which the manifest does not declare", name))
		}
	}

	switch {
	case bundle.HasErrors(s.Findings) || totals.Invalid > 0:
		s.Verdict = VerdictInvalidInput
	case totals.CorrectnessFailure > 0:
		s.Verdict = VerdictCorrectnessFailure
	case totals.Incomplete > 0 || totals.Unknown > 0:
		s.Verdict = VerdictIncomplete
	default:
		s.Verdict = VerdictComplete
	}
	return s
}

// Validate checks a parsed manifest and returns findings in document order.
func Validate(m *Manifest) []bundle.Finding {
	findings := []bundle.Finding{}
	add := func(severity, code, path, format string, args ...any) {
		findings = append(findings, finding(severity, code, path, format, args...))
	}

	if m.SchemaVersion != SchemaVersion {
		add(bundle.SeverityError, "unsupported_manifest_schema", "schema_version", "schema_version must be %q, got %q", SchemaVersion, m.SchemaVersion)
	}
	if !bundle.ValidID(m.ManifestID) {
		add(bundle.SeverityError, "invalid_manifest_id", "manifest_id", "manifest_id %q must follow the same rules as a bundle_id", m.ManifestID)
	}
	if len(m.Bundles) == 0 {
		add(bundle.SeverityError, "missing_bundles", "bundles", "at least one bundle must be declared")
	}
	seen := map[string]bool{}
	for i, d := range m.Bundles {
		path := fmt.Sprintf("bundles[%d]", i)
		switch {
		case !bundle.ValidID(d.BundleID):
			add(bundle.SeverityError, "invalid_bundle_id", path+".bundle_id", "%q is not a valid bundle_id", d.BundleID)
		case seen[d.BundleID]:
			add(bundle.SeverityError, "duplicate_bundle", path+".bundle_id", "bundle %q is declared more than once", d.BundleID)
		}
		seen[d.BundleID] = true
		switch {
		case d.SHA256 == nil:
			add(bundle.SeverityWarning, "bundle_digest_not_declared", path+".sha256", "no digest is declared for bundle %q, so a changed document cannot be noticed", d.BundleID)
		case !bundle.ValidDigest(*d.SHA256):
			add(bundle.SeverityError, "invalid_digest", path+".sha256", "%s.sha256 must be \"sha256:\" followed by 64 lowercase hex digits, got %q", path, *d.SHA256)
		}
	}
	return findings
}

func finding(severity, code, path, format string, args ...any) bundle.Finding {
	return bundle.Finding{
		Severity: severity,
		Code:     code,
		Path:     path,
		Message:  fmt.Sprintf(format, args...),
	}
}

func (t *Totals) add(status string) {
	switch status {
	case StatusComplete:
		t.Complete++
	case StatusIncomplete:
		t.Incomplete++
	case StatusCorrectnessFailure:
		t.CorrectnessFailure++
	case StatusInvalid:
		t.Invalid++
	default:
		t.Unknown++
	}
}

// unknownEntry is a declared bundle for which no document was supplied.
func unknownEntry(d Declaration) Entry {
	return Entry{
		BundleID:       d.BundleID,
		Status:         StatusUnknown,
		DeclaredSHA256: d.SHA256,
		DigestStatus:   DigestUnknown,
		Findings: []bundle.Finding{
			finding(bundle.SeverityWarning, "bundle_not_supplied", "", "no document was supplied for bundle %q; everything about it is unknown", d.BundleID),
		},
	}
}

// checkBundle validates one supplied document and, only if it is the declared
// one, records what it states. Finding paths refer to the bundle document; an
// empty path means the document as a whole.
func checkBundle(d Declaration, data []byte) Entry {
	side, b := compare.Load(data)
	e := Entry{
		BundleID:       d.BundleID,
		Status:         StatusInvalid,
		DeclaredSHA256: d.SHA256,
		InputSHA256:    &side.InputSHA256,
		DigestStatus:   DigestUnknown,
		Findings:       side.Findings,
	}
	if d.SHA256 != nil {
		e.DigestStatus = DigestVerified
		if *d.SHA256 != side.InputSHA256 {
			e.DigestStatus = DigestMismatch
			e.Findings = append(e.Findings, finding(bundle.SeverityError, "bundle_digest_mismatch", "", "the manifest declares %s but the supplied document hashes to %s", *d.SHA256, side.InputSHA256))
		}
	}
	if b != nil && b.BundleID != d.BundleID {
		e.Findings = append(e.Findings, finding(bundle.SeverityError, "bundle_id_mismatch", "bundle_id", "the document supplied for bundle %q has bundle_id %q", d.BundleID, b.BundleID))
	}
	if b == nil || bundle.HasErrors(e.Findings) {
		return e
	}
	e.Evidence, e.Status = evidence(b, side)
	return e
}

// evidence summarises a valid bundle and decides its status. As in a
// comparison, metrics are only summarised when every measured run is known to
// have produced the expected output.
func evidence(b *bundle.Bundle, side compare.Side) (*Evidence, string) {
	ev := &Evidence{
		Synthetic:   b.Synthetic,
		Workload:    b.Workload.Name,
		Dimensions:  map[string]string{},
		Fingerprint: bundle.Fingerprint(bundle.Components(b)),
		RunCounts:   side.RunCounts,
		Metrics:     []Metric{},
	}
	for k, v := range b.Dimensions {
		ev.Dimensions[k] = v
	}
	for _, r := range side.Runs {
		if r.Status != bundle.StatusMeasured {
			continue
		}
		switch r.OutputStatus {
		case bundle.OutputMatch:
			ev.OutputCounts.Match++
		case bundle.OutputMismatch:
			ev.OutputCounts.Mismatch++
		default:
			ev.OutputCounts.NotRecorded++
		}
	}

	switch {
	case ev.OutputCounts.Mismatch > 0:
		ev.MetricsNote = "withheld: a measured run produced the wrong output, which is a correctness failure"
		return ev, StatusCorrectnessFailure
	case ev.OutputCounts.NotRecorded > 0:
		ev.MetricsNote = "withheld: a measured run records no output, so correctness is unknown"
		return ev, StatusIncomplete
	}

	status := StatusComplete
	if side.RunCounts.Measured == 0 {
		status = StatusIncomplete
	}
	for _, m := range b.Measurement.Metrics {
		sample := compare.Summarize(side.Runs, m.Name)
		if sample.Unknown > 0 {
			status = StatusIncomplete
		}
		ev.Metrics = append(ev.Metrics, Metric{Metric: m.Name, Unit: m.Unit, Sample: sample})
	}
	return ev, status
}
