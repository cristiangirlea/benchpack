package bundle

import (
	"fmt"
	"regexp"
	"sort"
)

// Finding severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Finding is one validation result. Codes are stable identifiers.
type Finding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ValidID reports whether id is an acceptable bundle_id. The pattern is also
// what makes a bundle_id safe to use in a result file name.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// ValidDigest reports whether s is "sha256:" followed by 64 lowercase hex digits.
func ValidDigest(s string) bool { return digestPattern.MatchString(s) }

// HasErrors reports whether any finding has error severity.
func HasErrors(findings []Finding) bool {
	for _, f := range findings {
		if f.Severity == SeverityError {
			return true
		}
	}
	return false
}

type validator struct {
	findings []Finding
}

func (v *validator) errorf(code, path, format string, args ...any) {
	v.findings = append(v.findings, Finding{
		Severity: SeverityError,
		Code:     code,
		Path:     path,
		Message:  fmt.Sprintf(format, args...),
	})
}

func (v *validator) warnf(code, path, format string, args ...any) {
	v.findings = append(v.findings, Finding{
		Severity: SeverityWarning,
		Code:     code,
		Path:     path,
		Message:  fmt.Sprintf(format, args...),
	})
}

func (v *validator) required(path, value string) {
	if value == "" {
		v.errorf("missing_field", path, "%s is required and must not be empty", path)
	}
}

func (v *validator) digest(path, value string) {
	if !ValidDigest(value) {
		v.errorf("invalid_digest", path, "%s must be \"sha256:\" followed by 64 lowercase hex digits, got %q", path, value)
	}
}

func (v *validator) stringMap(path string, m map[string]string) {
	for _, k := range sortedKeys(m) {
		if k == "" {
			v.errorf("empty_key", path, "%s contains an empty key", path)
			continue
		}
		if m[k] == "" {
			v.errorf("missing_field", path+"."+k, "%s.%s must not be empty", path, k)
		}
	}
}

func (v *validator) output(path string, o *Output) {
	if o.Count == nil {
		v.errorf("missing_field", path+".count", "%s.count is required", path)
	} else if *o.Count < 0 {
		v.errorf("invalid_count", path+".count", "%s.count must not be negative, got %d", path, *o.Count)
	}
	v.digest(path+".digest", o.Digest)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Validate checks a parsed bundle and returns findings in a deterministic
// order. A bundle is valid when no finding has error severity.
func Validate(b *Bundle) []Finding {
	v := &validator{findings: []Finding{}}

	if b.SchemaVersion != SchemaVersion {
		v.errorf("unsupported_schema", "schema_version", "schema_version must be %q, got %q", SchemaVersion, b.SchemaVersion)
	}
	if !ValidID(b.BundleID) {
		v.errorf("invalid_bundle_id", "bundle_id", "bundle_id %q must match %s", b.BundleID, idPattern.String())
	}
	if b.unstated.synthetic {
		v.errorf("missing_field", "synthetic", "synthetic is required and must be stated as true or false; an absent or null value is not read as false")
	}

	v.required("source.repository", b.Source.Repository)
	if !commitPattern.MatchString(b.Source.Commit) {
		v.errorf("invalid_commit", "source.commit", "source.commit must be a full 40 or 64 digit lowercase hex commit id, got %q", b.Source.Commit)
	}
	if b.unstated.dirty {
		v.errorf("missing_field", "source.dirty", "source.dirty is required and must be stated as true or false; an absent or null value is not read as a clean working tree")
	} else if b.Source.Dirty {
		v.warnf("dirty_source", "source.dirty", "the working tree was dirty, so the commit does not fully identify the measured code; this bundle cannot be used in a comparison")
	}

	v.required("workload.name", b.Workload.Name)
	v.digest("workload.config_digest", b.Workload.ConfigDigest)
	v.digest("workload.fixture_digest", b.Workload.FixtureDigest)
	v.stringMap("workload.settings", b.Workload.Settings)

	v.required("environment.host_class", b.Environment.HostClass)
	v.required("environment.cpu", b.Environment.CPU)
	v.required("environment.memory", b.Environment.Memory)
	v.required("environment.storage", b.Environment.Storage)
	v.required("environment.os", b.Environment.OS)
	v.required("environment.arch", b.Environment.Arch)
	v.required("environment.runtime", b.Environment.Runtime)

	v.resourceCaps(b)
	v.stringMap("dimensions", b.Dimensions)
	declared := v.measurement(b)

	if b.ExpectedOutput == nil {
		v.errorf("missing_field", "expected_output", "expected_output is required")
	} else {
		v.output("expected_output", b.ExpectedOutput)
	}

	seenArtifact := map[string]bool{}
	for i, a := range b.Artifacts {
		path := fmt.Sprintf("artifacts[%d]", i)
		v.required(path+".name", a.Name)
		if a.Name != "" && seenArtifact[a.Name] {
			v.errorf("duplicate_artifact", path+".name", "artifact name %q is declared more than once", a.Name)
		}
		seenArtifact[a.Name] = true
		v.digest(path+".sha256", a.SHA256)
	}

	v.runs(b, declared)
	v.required("provenance.collector", b.Provenance.Collector)

	return v.findings
}

func (v *validator) resourceCaps(b *Bundle) {
	if len(b.ResourceCaps) == 0 {
		v.errorf("missing_resource_caps", "resource_caps", "at least one resource cap must be declared; use \"unbounded\": true to state that a resource was not capped")
	}
	seen := map[string]bool{}
	for i, c := range b.ResourceCaps {
		path := fmt.Sprintf("resource_caps[%d]", i)
		v.required(path+".name", c.Name)
		if c.Name != "" && seen[c.Name] {
			v.errorf("duplicate_resource_cap", path+".name", "resource cap %q is declared more than once", c.Name)
		}
		seen[c.Name] = true
		switch {
		case c.Unbounded && c.Limit != nil:
			v.errorf("invalid_resource_cap", path, "resource cap %q sets both limit and unbounded; choose one", c.Name)
		case c.Unbounded:
			// Explicitly uncapped; no unit needed.
		case c.Limit == nil:
			v.errorf("invalid_resource_cap", path, "resource cap %q needs either a limit or \"unbounded\": true", c.Name)
		default:
			if *c.Limit <= 0 {
				v.errorf("invalid_resource_cap", path+".limit", "resource cap %q limit must be greater than zero", c.Name)
			}
			v.required(path+".unit", c.Unit)
		}
	}
}

// measurement validates the measurement block and returns the declared
// metric names.
func (v *validator) measurement(b *Bundle) map[string]bool {
	v.required("measurement.boundary", b.Measurement.Boundary)
	if b.Measurement.RepeatCount < 1 {
		v.errorf("invalid_repeat_count", "measurement.repeat_count", "measurement.repeat_count must be at least 1, got %d", b.Measurement.RepeatCount)
	}
	if len(b.Measurement.Metrics) == 0 {
		v.errorf("missing_metrics", "measurement.metrics", "at least one metric must be declared")
	}
	declared := map[string]bool{}
	for i, m := range b.Measurement.Metrics {
		path := fmt.Sprintf("measurement.metrics[%d]", i)
		v.required(path+".name", m.Name)
		v.required(path+".unit", m.Unit)
		if m.Name != "" && declared[m.Name] {
			v.errorf("duplicate_metric", path+".name", "metric %q is declared more than once", m.Name)
		}
		declared[m.Name] = true
	}
	return declared
}

func (v *validator) runs(b *Bundle, declared map[string]bool) {
	if len(b.Runs) != b.Measurement.RepeatCount {
		v.errorf("repeat_count_mismatch", "runs", "measurement.repeat_count is %d but %d runs are recorded; every planned repeat needs an explicit measured, failed or not_run entry", b.Measurement.RepeatCount, len(b.Runs))
	}
	seen := map[string]bool{}
	for i := range b.Runs {
		r := &b.Runs[i]
		path := fmt.Sprintf("runs[%d]", i)

		if r.RunID == "" {
			v.errorf("missing_field", path+".run_id", "%s.run_id is required and must not be empty", path)
		} else if seen[r.RunID] {
			v.errorf("duplicate_run", path+".run_id", "run_id %q is recorded more than once", r.RunID)
		}
		seen[r.RunID] = true

		for _, name := range sortedKeys(r.Metrics) {
			if !declared[name] {
				v.errorf("undeclared_metric", path+".metrics."+name, "metric %q is not declared in measurement.metrics, so it has no unit", name)
			}
		}

		switch r.Status {
		case StatusMeasured:
			for _, m := range b.Measurement.Metrics {
				if value, ok := r.Metrics[m.Name]; !ok || value == nil {
					v.warnf("unknown_measurement", path+".metrics."+m.Name, "run %q has no value for metric %q; it is reported as unknown, never as zero", r.RunID, m.Name)
				}
			}
			if r.Output == nil {
				v.warnf("output_not_recorded", path+".output", "run %q records no output count/digest, so its correctness cannot be confirmed", r.RunID)
			}
		case StatusFailed:
			if r.Reason == "" {
				v.errorf("missing_reason", path+".reason", "failed run %q must state a reason", r.RunID)
			}
		case StatusNotRun:
			if r.Reason == "" {
				v.errorf("missing_reason", path+".reason", "not_run run %q must state a reason", r.RunID)
			}
			if len(r.Metrics) > 0 {
				v.errorf("not_run_has_metrics", path+".metrics", "not_run run %q must not carry metric values", r.RunID)
			}
			if r.Output != nil {
				v.errorf("not_run_has_output", path+".output", "not_run run %q must not carry an output", r.RunID)
			}
		default:
			v.errorf("invalid_status", path+".status", "status must be %q, %q or %q, got %q", StatusMeasured, StatusFailed, StatusNotRun, r.Status)
		}

		if r.Output != nil {
			v.output(path+".output", r.Output)
		}
	}
}
