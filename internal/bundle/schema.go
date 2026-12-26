// Package bundle defines the BenchPack evidence document, parses it strictly,
// validates it, and derives the comparison fingerprint.
//
// A bundle is evidence that some other tool (Hyperfine, pyperf, a custom
// harness) already produced. BenchPack never runs a benchmark itself.
package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// SchemaVersion is the only document schema this version understands.
const SchemaVersion = "benchpack/v0.1"

// Run statuses. Every planned repeat must carry exactly one of these.
const (
	StatusMeasured = "measured"
	StatusFailed   = "failed"
	StatusNotRun   = "not_run"
)

// Bundle is one evidence document: one workload, one configuration, N repeats.
type Bundle struct {
	SchemaVersion  string            `json:"schema_version"`
	BundleID       string            `json:"bundle_id"`
	Synthetic      bool              `json:"synthetic"`
	Source         Source            `json:"source"`
	Workload       Workload          `json:"workload"`
	Environment    Environment       `json:"environment"`
	ResourceCaps   []ResourceCap     `json:"resource_caps"`
	Dimensions     map[string]string `json:"dimensions"`
	Measurement    Measurement       `json:"measurement"`
	ExpectedOutput *Output           `json:"expected_output"`
	Artifacts      []Artifact        `json:"artifacts,omitempty"`
	Runs           []Run             `json:"runs"`
	Provenance     Provenance        `json:"provenance"`

	// unstated is filled in by Parse. A bundle built in Go code states both
	// booleans by construction, so the zero value means "nothing missing".
	unstated unstatedBooleans
}

// unstatedBooleans records the required booleans that a parsed document left
// out or set to null. Both would otherwise decode as false, which reads as
// "measured data" and "clean working tree" without anyone having said so.
type unstatedBooleans struct {
	synthetic bool
	dirty     bool
}

// Source identifies the code that was measured.
type Source struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Dirty      bool   `json:"dirty"`
}

// Workload identifies what was run and on which input.
type Workload struct {
	Name          string            `json:"name"`
	ConfigDigest  string            `json:"config_digest"`
	FixtureDigest string            `json:"fixture_digest"`
	Settings      map[string]string `json:"settings"`
}

// Environment is the hardware and runtime identity of the measuring host.
type Environment struct {
	HostClass string `json:"host_class"`
	CPU       string `json:"cpu"`
	Memory    string `json:"memory"`
	Storage   string `json:"storage"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Runtime   string `json:"runtime"`
}

// ResourceCap is one declared resource limit. Exactly one of Limit or
// Unbounded must be set, so "no cap" is always an explicit statement.
type ResourceCap struct {
	Name      string   `json:"name"`
	Unit      string   `json:"unit,omitempty"`
	Limit     *float64 `json:"limit,omitempty"`
	Unbounded bool     `json:"unbounded,omitempty"`
}

// Measurement declares what was timed, how often, and in which units.
type Measurement struct {
	Boundary    string       `json:"boundary"`
	RepeatCount int          `json:"repeat_count"`
	Metrics     []MetricDecl `json:"metrics"`
}

// MetricDecl declares one metric and its unit. Units are opaque labels:
// BenchPack never converts between them.
type MetricDecl struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
}

// Output describes a result set by size and digest.
type Output struct {
	Count  *int64 `json:"count"`
	Digest string `json:"digest"`
}

// Artifact is a declared local file digest. It is only checked when the
// caller explicitly supplies a path for this exact name.
type Artifact struct {
	Name        string `json:"name"`
	SHA256      string `json:"sha256"`
	Description string `json:"description,omitempty"`
}

// Run is one planned repeat. A nil metric value means "unknown".
type Run struct {
	RunID   string              `json:"run_id"`
	Status  string              `json:"status"`
	Reason  string              `json:"reason,omitempty"`
	Metrics map[string]*float64 `json:"metrics,omitempty"`
	Output  *Output             `json:"output,omitempty"`
}

// Provenance records where the evidence came from. It is carried through to
// every result document and is not part of the comparison fingerprint.
type Provenance struct {
	Collector   string `json:"collector"`
	CollectedAt string `json:"collected_at,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

// Parse decodes a bundle strictly: unknown fields, noncanonical field names,
// duplicate object keys and trailing data are all errors. It also notes whether
// "synthetic" and "source.dirty" were stated, so that Validate can reject a
// document that leaves either out or sets it to null.
func Parse(data []byte) (*Bundle, error) {
	var b Bundle
	if err := DecodeStrict(data, &b); err != nil {
		return nil, fmt.Errorf("decode bundle: %w", err)
	}
	// The document has already decoded strictly into the same shape, so this
	// second pass only looks at presence.
	var stated struct {
		Synthetic *bool `json:"synthetic"`
		Source    struct {
			Dirty *bool `json:"dirty"`
		} `json:"source"`
	}
	if err := json.Unmarshal(data, &stated); err != nil {
		return nil, fmt.Errorf("decode bundle: %w", err)
	}
	b.unstated = unstatedBooleans{
		synthetic: stated.Synthetic == nil,
		dirty:     stated.Source.Dirty == nil,
	}
	return &b, nil
}

// DecodeStrict decodes exactly one JSON value into v. Fields in the typed
// input structs must use their exact JSON names. Map labels remain case-sensitive.
// Unknown fields, duplicate object keys and trailing data are all errors.
func DecodeStrict(data []byte, v any) error {
	if err := checkObjectKeys(data, reflect.TypeOf(v)); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the top-level JSON value")
	}
	return nil
}

// checkObjectKeys rejects exact duplicate keys everywhere and noncanonical
// names in typed objects, before encoding/json can fold the case of struct keys.
func checkObjectKeys(data []byte, typ reflect.Type) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var keyErr error
	if err := walkValue(dec, "$", typ, &keyErr); err != nil {
		return err
	}
	return keyErr
}

// objectField follows exact JSON tags on the direct fields of our input structs.
// The schemas have no embedded or custom-decoded struct fields. Map labels and
// opaque values (including json.RawMessage) have no fixed set of field names.
func objectField(typ reflect.Type, key string) (reflect.Type, bool) {
	if typ == nil {
		return nil, true
	}
	switch typ.Kind() {
	case reflect.Map:
		return typ.Elem(), true
	case reflect.Struct:
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}
			if name == key {
				return field.Type, true
			}
		}
		return nil, false
	default:
		return nil, true
	}
}

func walkValue(dec *json.Decoder, path string, typ reflect.Type, keyErr *error) error {
	for typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := keyTok.(string)
			if seen[key] {
				return fmt.Errorf("duplicate object key %q at %s", key, path)
			}
			seen[key] = true
			child, known := objectField(typ, key)
			if !known && *keyErr == nil {
				// Keep scanning so duplicate keys and malformed JSON retain precedence.
				*keyErr = fmt.Errorf("unknown or noncanonical object key %q at %s", key, path)
			}
			if err := walkValue(dec, path+"."+key, child, keyErr); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		var child reflect.Type
		if typ != nil && (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) {
			child = typ.Elem()
		}
		index := 0
		for dec.More() {
			if err := walkValue(dec, fmt.Sprintf("%s[%d]", path, index), child, keyErr); err != nil {
				return err
			}
			index++
		}
		_, err := dec.Token()
		return err
	}
	return nil
}
