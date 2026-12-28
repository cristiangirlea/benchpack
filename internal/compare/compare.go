// Package compare decides whether two evidence bundles may be compared and,
// only if they may, summarises the observed values side by side.
package compare

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/cristiangirlea/benchpack/internal/bundle"
)

// ReportVersion identifies the comparison result document format.
const ReportVersion = "benchpack-comparison/v0.1"

// Verdicts, in order of precedence.
const (
	VerdictInvalidInput          = "invalid_input"
	VerdictNotComparable         = "not_comparable"
	VerdictCorrectnessFailure    = "correctness_failure"
	VerdictInsufficientData      = "insufficient_data"
	VerdictCorrectnessUnverified = "correctness_unverified"
	VerdictComparable            = "comparable"
)

// ScopeStatement is attached to every comparison.
const ScopeStatement = "Describes only the runs listed in these two documents. It is not a statistical estimate and does not generalise to other hosts, datasets, configurations or workloads."

// Absent is shown for a component that one side does not declare.
const Absent = "(absent)"

// Comparison is the result document of comparing two bundles.
type Comparison struct {
	ReportVersion string             `json:"report_version"`
	Verdict       string             `json:"verdict"`
	Scope         string             `json:"scope"`
	Varied        *Varied            `json:"varied_dimension"`
	Reasons       []Reason           `json:"reasons"`
	Differences   []Difference       `json:"differences"`
	Metrics       []MetricComparison `json:"metrics"`
	Baseline      Side               `json:"baseline"`
	Candidate     Side               `json:"candidate"`
}

// Varied is the single, explicitly named dimension that was changed.
type Varied struct {
	Key       string `json:"key"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
}

// Reason explains a verdict. Codes are stable identifiers.
type Reason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Difference is one fingerprint component that differs between the sides.
type Difference struct {
	Key       string `json:"key"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
	Declared  bool   `json:"declared"`
}

// Side is everything carried over from one input document.
type Side struct {
	BundleID         string            `json:"bundle_id"`
	InputSHA256      string            `json:"input_sha256"`
	Synthetic        bool              `json:"synthetic"`
	Valid            bool              `json:"valid"`
	Fingerprint      string            `json:"comparison_fingerprint"`
	FixedFingerprint string            `json:"fixed_fingerprint"`
	RunCounts        bundle.RunCounts  `json:"run_counts"`
	Findings         []bundle.Finding  `json:"findings"`
	Runs             []bundle.RunView  `json:"runs"`
	Provenance       bundle.Provenance `json:"provenance"`
}

// SampleValue is one measured run's value for a metric.
type SampleValue struct {
	RunID string   `json:"run_id"`
	Known bool     `json:"known"`
	Value *float64 `json:"value"`
}

// Sample lists the values of one metric across the measured runs of one
// side. Min, Median and Max describe the known values only and are nil when
// there are none.
type Sample struct {
	Values  []SampleValue `json:"values"`
	Known   int           `json:"known"`
	Unknown int           `json:"unknown"`
	Min     *float64      `json:"min"`
	Median  *float64      `json:"median"`
	Max     *float64      `json:"max"`
}

// MetricComparison sets the two samples of one metric side by side.
type MetricComparison struct {
	Metric      string   `json:"metric"`
	Unit        string   `json:"unit"`
	Baseline    Sample   `json:"baseline"`
	Candidate   Sample   `json:"candidate"`
	MedianRatio *float64 `json:"median_ratio_candidate_over_baseline"`
	Note        string   `json:"note"`
}

// Compare evaluates two raw bundle documents. vary is either empty (the
// bundles must describe the identical experiment) or the one component key,
// under "dimensions." or "environment.", that was deliberately changed.
func Compare(baselineData, candidateData []byte, vary string) *Comparison {
	c := &Comparison{
		ReportVersion: ReportVersion,
		Scope:         ScopeStatement,
		Reasons:       []Reason{},
		Differences:   []Difference{},
		Metrics:       []MetricComparison{},
	}
	add := func(code, message string) {
		c.Reasons = append(c.Reasons, Reason{Code: code, Message: message})
	}

	var baseline, candidate *bundle.Bundle
	c.Baseline, baseline = Load(baselineData)
	c.Candidate, candidate = Load(candidateData)

	if !c.Baseline.Valid || !c.Candidate.Valid {
		c.Verdict = VerdictInvalidInput
		if !c.Baseline.Valid {
			add("invalid_baseline", "the baseline document failed validation; see its findings")
		}
		if !c.Candidate.Valid {
			add("invalid_candidate", "the candidate document failed validation; see its findings")
		}
		return c
	}

	bc := bundle.Components(baseline)
	cc := bundle.Components(candidate)
	c.Baseline.Fingerprint = bundle.Fingerprint(bc)
	c.Candidate.Fingerprint = bundle.Fingerprint(cc)
	c.Baseline.FixedFingerprint = bundle.Fingerprint(bc, vary)
	c.Candidate.FixedFingerprint = bundle.Fingerprint(cc, vary)

	notComparable := false

	if baseline.Source.Dirty || candidate.Source.Dirty {
		notComparable = true
		add("dirty_source", "at least one bundle was measured from a dirty working tree, so its commit does not identify the code")
	}

	if vary != "" {
		bv, bok := bc[vary]
		cv, cok := cc[vary]
		switch {
		case !variable(vary):
			notComparable = true
			add("vary_not_permitted", fmt.Sprintf("%q cannot be the changed dimension; only keys under \"dimensions.\" or \"environment.\" may be deliberately varied", vary))
		case !bok || !cok:
			notComparable = true
			add("varied_dimension_missing", fmt.Sprintf("the named dimension %q must be declared in both bundles", vary))
		case bv == cv:
			notComparable = true
			add("varied_dimension_unchanged", fmt.Sprintf("the named dimension %q has the same value %q in both bundles", vary, bv))
		default:
			c.Varied = &Varied{Key: vary, Baseline: bv, Candidate: cv}
		}
	}

	for _, key := range unionKeys(bc, cc) {
		bv, bok := bc[key]
		cv, cok := cc[key]
		if bok && cok && bv == cv {
			continue
		}
		d := Difference{
			Key:       key,
			Baseline:  orAbsent(bv, bok),
			Candidate: orAbsent(cv, cok),
			Declared:  key == vary && bok && cok && variable(key),
		}
		c.Differences = append(c.Differences, d)
		if d.Declared {
			continue
		}
		notComparable = true
		add(differenceCode(key, bok && cok), fmt.Sprintf("%s differs and was not named as the changed dimension: baseline %q, candidate %q", key, d.Baseline, d.Candidate))
	}

	mismatch := false
	unverified := false
	checkOutputs := func(label string, s Side) {
		for _, r := range s.Runs {
			if r.Status != bundle.StatusMeasured {
				continue
			}
			switch r.OutputStatus {
			case bundle.OutputMismatch:
				mismatch = true
				add("output_mismatch", fmt.Sprintf("%s run %q: recorded output does not match the expected count/digest; this is a correctness failure, not a performance result", label, r.RunID))
			case bundle.OutputNotRecorded:
				unverified = true
				add("output_not_recorded", fmt.Sprintf("%s run %q: no output count/digest recorded, so correctness is unverified", label, r.RunID))
			}
		}
	}
	checkOutputs("baseline", c.Baseline)
	checkOutputs("candidate", c.Candidate)

	insufficient := false
	if c.Baseline.RunCounts.Measured == 0 {
		insufficient = true
		add("no_measured_runs", "the baseline has no measured runs")
	}
	if c.Candidate.RunCounts.Measured == 0 {
		insufficient = true
		add("no_measured_runs", "the candidate has no measured runs")
	}
	// A declared metric needs at least one known value on each side. Unknown
	// values next to known ones are fine and stay visible in the summary.
	checkKnownValues := func(label string, b *bundle.Bundle, s Side) {
		if s.RunCounts.Measured == 0 {
			return // already reported above
		}
		for _, m := range b.Measurement.Metrics {
			if Summarize(s.Runs, m.Name).Known == 0 {
				insufficient = true
				add("no_known_values", fmt.Sprintf("the %s has no known value for metric %q in any measured run", label, m.Name))
			}
		}
	}
	checkKnownValues("baseline", baseline, c.Baseline)
	checkKnownValues("candidate", candidate, c.Candidate)

	switch {
	case notComparable:
		c.Verdict = VerdictNotComparable
	case mismatch:
		c.Verdict = VerdictCorrectnessFailure
	case insufficient:
		c.Verdict = VerdictInsufficientData
	case unverified:
		c.Verdict = VerdictCorrectnessUnverified
	default:
		c.Verdict = VerdictComparable
		for _, m := range baseline.Measurement.Metrics {
			c.Metrics = append(c.Metrics, compareMetric(m, c.Baseline.Runs, c.Candidate.Runs))
		}
	}
	return c
}

// Load parses and validates one document and captures what must be carried
// into the result, including every run regardless of status. The bundle is nil
// when the document cannot be parsed. Fingerprints are left for the caller.
func Load(data []byte) (Side, *bundle.Bundle) {
	sum := sha256.Sum256(data)
	s := Side{
		InputSHA256: "sha256:" + hex.EncodeToString(sum[:]),
		Findings:    []bundle.Finding{},
		Runs:        []bundle.RunView{},
	}
	b, err := bundle.Parse(data)
	if err != nil {
		s.Findings = append(s.Findings, bundle.Finding{
			Severity: bundle.SeverityError,
			Code:     "invalid_document",
			Path:     "",
			Message:  err.Error(),
		})
		return s, nil
	}
	s.BundleID = b.BundleID
	s.Synthetic = b.Synthetic
	s.Findings = bundle.Validate(b)
	s.Valid = !bundle.HasErrors(s.Findings)
	s.Runs = bundle.Views(b)
	s.RunCounts = bundle.CountRuns(b)
	s.Provenance = b.Provenance
	return s, b
}

// variable reports whether a component may be named as the changed dimension.
func variable(key string) bool {
	return strings.HasPrefix(key, "dimensions.") || strings.HasPrefix(key, "environment.")
}

func differenceCode(key string, onBothSides bool) string {
	switch {
	case strings.HasPrefix(key, "measurement.metrics.") && strings.HasSuffix(key, ".unit"):
		return "unit_mismatch"
	case strings.HasPrefix(key, "dimensions.") && !onBothSides:
		return "undeclared_dimension"
	default:
		return "undeclared_difference"
	}
}

func orAbsent(value string, present bool) string {
	if !present {
		return Absent
	}
	return value
}

func unionKeys(a, b map[string]string) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func compareMetric(m bundle.MetricDecl, baselineRuns, candidateRuns []bundle.RunView) MetricComparison {
	mc := MetricComparison{
		Metric:    m.Name,
		Unit:      m.Unit,
		Baseline:  Summarize(baselineRuns, m.Name),
		Candidate: Summarize(candidateRuns, m.Name),
	}
	switch {
	case mc.Baseline.Median == nil || mc.Candidate.Median == nil:
		// Compare never gets here: it returns insufficient_data first.
		mc.Note = "ratio unknown: at least one side has no known value for this metric"
	case *mc.Baseline.Median == 0:
		mc.Note = "ratio unknown: the baseline median is zero"
	default:
		ratio := *mc.Candidate.Median / *mc.Baseline.Median
		if math.IsInf(ratio, 0) {
			mc.Note = "ratio unknown: the median ratio exceeds the finite float64 range"
			if mc.Baseline.Unknown > 0 || mc.Candidate.Unknown > 0 {
				mc.Note += "; some measured runs have no value for this metric; medians cover the known values only"
			}
			break
		}
		mc.MedianRatio = &ratio
		if mc.Baseline.Unknown > 0 || mc.Candidate.Unknown > 0 {
			mc.Note = "some measured runs have no value for this metric; medians cover the known values only"
		}
	}
	return mc
}

// Summarize collects one metric from measured runs only. Failed and not_run
// runs stay visible in the per-side run list but never enter a summary.
func Summarize(runs []bundle.RunView, metric string) Sample {
	s := Sample{Values: []SampleValue{}}
	known := []float64{}
	for _, r := range runs {
		if r.Status != bundle.StatusMeasured {
			continue
		}
		for _, mv := range r.Values {
			if mv.Metric != metric {
				continue
			}
			s.Values = append(s.Values, SampleValue{RunID: r.RunID, Known: mv.Known, Value: mv.Value})
			if mv.Known && mv.Value != nil {
				known = append(known, *mv.Value)
				s.Known++
			} else {
				s.Unknown++
			}
		}
	}
	if len(known) == 0 {
		return s
	}
	sort.Float64s(known)
	lo, hi, mid := known[0], known[len(known)-1], median(known)
	s.Min, s.Max, s.Median = &lo, &hi, &mid
	return s
}

// median expects a sorted, non-empty slice.
func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	a, b := sorted[n/2-1], sorted[n/2]
	// Halve large operands first to avoid overflow. Otherwise add first
	// so halving subnormal values individually cannot lose precision.
	if math.Abs(a) > math.MaxFloat64/2 || math.Abs(b) > math.MaxFloat64/2 {
		return a/2 + b/2
	}
	return (a + b) / 2
}
