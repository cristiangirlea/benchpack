package bundle

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStrictFixedFieldNames(t *testing.T) {
	raw := string(encode(t, sample()))
	for _, tc := range []struct {
		name, old, updated, path string
	}{
		{"lone synthetic alias", `"synthetic":true`, `"Synthetic":true`, "$"},
		{"synthetic overwrite", `"synthetic":true`, `"synthetic":true,"Synthetic":false`, "$"},
		{"lone dirty alias", `"dirty":false`, `"Dirty":false`, "$.source"},
		{"dirty overwrite", `"dirty":false`, `"dirty":false,"Dirty":true`, "$.source"},
		{"source alias", `"source":`, `"Source":`, "$"},
		{"environment alias", `"cpu":"synthetic cpu"`, `"CPU":"synthetic cpu"`, "$.environment"},
		{"resource cap alias", `"limit":4`, `"Limit":4`, "$.resource_caps[0]"},
		{"pointer output alias", `"expected_output":{"count":100`, `"expected_output":{"Count":100`, "$.expected_output"},
		{"nested run alias", `"run_id":"r1"`, `"Run_ID":"r1"`, "$.runs[0]"},
		{"nested metric declaration", `"name":"total"`, `"Name":"total"`, "$.measurement.metrics[0]"},
		{"nested run output", `"output":{"count":100`, `"output":{"Count":100`, "$.runs[0].output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := strings.Replace(raw, tc.old, tc.updated, 1)
			if doc == raw {
				t.Fatalf("test setup: no %s", tc.old)
			}
			b, err := Parse([]byte(doc))
			if b != nil || err == nil || !strings.Contains(err.Error(), "noncanonical object key") ||
				!strings.HasSuffix(err.Error(), "at "+tc.path) {
				t.Fatalf("want fixed field rejection at %s, got %+v, %v", tc.path, b, err)
			}
		})
	}
}

func TestStrictCaseDistinctMapLabels(t *testing.T) {
	b := sample()
	b.Dimensions["Worker_Count"] = "2"
	b.Workload.Settings["Dataset_Seed"] = "8"
	b.Measurement.Metrics = append(b.Measurement.Metrics, MetricDecl{Name: "Total", Unit: "ms"})
	b.Runs[0].Metrics["Total"] = num(121)
	parsed, err := Parse(encode(t, b))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Dimensions["worker_count"] != "1" || parsed.Dimensions["Worker_Count"] != "2" ||
		parsed.Workload.Settings["dataset_seed"] != "7" || parsed.Workload.Settings["Dataset_Seed"] != "8" ||
		parsed.Runs[0].Metrics["total"] == nil || *parsed.Runs[0].Metrics["total"] != 120 ||
		parsed.Runs[0].Metrics["Total"] == nil || *parsed.Runs[0].Metrics["Total"] != 121 {
		t.Fatalf("case-distinct labels changed: %+v", parsed)
	}
	if findings := Validate(parsed); HasErrors(findings) {
		t.Fatalf("case-distinct map labels are valid, got %+v", findings)
	}
}

func TestStrictTypedValuesAndOpaqueKeys(t *testing.T) {
	type namedOutput Output
	type document struct {
		Groups  map[string]*namedOutput `json:"groups"`
		Raw     json.RawMessage         `json:"raw"`
		Ignored string                  `json:"-"`
	}
	var d document
	canonical := `{"groups":{"CPU":{"count":1},"cpu":{"count":2}},"raw":{"CPU":1,"cpu":2}}`
	if err := DecodeStrict([]byte(canonical), &d); err != nil {
		t.Fatal(err)
	}
	if d.Groups["CPU"] == nil || d.Groups["CPU"].Count == nil || *d.Groups["CPU"].Count != 1 ||
		d.Groups["cpu"] == nil || d.Groups["cpu"].Count == nil || *d.Groups["cpu"].Count != 2 ||
		string(d.Raw) != `{"CPU":1,"cpu":2}` {
		t.Fatalf("dynamic keys changed: %+v", d)
	}

	for _, tc := range []struct {
		name, doc, reason string
	}{
		{"named pointer value", `{"groups":{"CPU":{"Count":1}}}`, "noncanonical object key"},
		{"ignored field", `{"Ignored":"unused"}`, "noncanonical object key"},
		{"dynamic key repeated", `{"groups":{"CPU":null,"CPU":null}}`, "duplicate object key"},
		{"opaque key repeated", `{"raw":{"CPU":1,"CPU":2}}`, "duplicate object key"},
		{"duplicate after alias", `{"Groups":null,"raw":null,"raw":null}`, "duplicate object key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d document
			if err := DecodeStrict([]byte(tc.doc), &d); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("want %s, got %v", tc.reason, err)
			}
		})
	}
}
