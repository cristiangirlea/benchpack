package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cristiangirlea/benchpack/internal/bundle"
	"github.com/cristiangirlea/benchpack/internal/manifest"
)

const (
	idW1 = "people-index-synthetic-w1"
	idW3 = "people-index-synthetic-w3"
)

func TestSummaryRendersMissingEvidenceAsUnknown(t *testing.T) {
	w1 := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
		delete(b.Runs[1].Metrics, "total")
	})
	s := manifest.Summarize(example(t, "manifest.json"), map[string][]byte{idW1: w1, idW3: example(t, "three-workers.json")})
	md := SummaryMarkdown(s)

	wantContains(t, md,
		"- Verdict: **incomplete**",
		"- Bundles: 3 declared; 1 complete, 1 incomplete, 0 correctness failure, 0 invalid, 1 unknown",
		"| people-index-synthetic-w1 | incomplete | unknown | yes | people-index-full-reindex | worker_count=1 | 3 measured, 0 failed, 0 not run | 3 match, 0 mismatch, 0 not recorded |",
		"| people-index-synthetic-w5 | unknown | unknown | unknown | unknown | unknown | unknown | unknown |",
		"| people-index-synthetic-w1 | total | ms | r1=30000, r2=unknown, r3=29500 | 1 | 29500 | 29750 | 30000 | - |",
		"| people-index-synthetic-w3 | total | ms | r1=14000, r3=14500, r4=13500 | 0 | 13500 | 14000 | 14500 | - |",
		"| people-index-synthetic-w5 | warning | bundle_not_supplied |",
		"- Scope: "+manifest.ScopeStatement,
	)
	wantContains(t, mustJSON(t, s), `"input_sha256": null`, `"evidence": null`, `"value": null`)
}

func TestSummaryNeverRanksBundles(t *testing.T) {
	s := manifest.Summarize(example(t, "manifest.json"), map[string][]byte{
		idW1: example(t, "one-worker.json"),
		idW3: example(t, "three-workers.json"),
	})
	for _, doc := range [][]byte{SummaryMarkdown(s), mustJSON(t, s)} {
		for _, forbidden := range []string{"ratio", "speedup", "faster", "0.4667"} {
			if strings.Contains(strings.ToLower(string(doc)), forbidden) {
				t.Errorf("a summary must not mention %q\n---\n%s", forbidden, doc)
			}
		}
	}
}

func TestSummaryOfAnUnusableManifest(t *testing.T) {
	s := manifest.Summarize([]byte("{"), nil)
	wantContains(t, SummaryMarkdown(s), "- Verdict: **invalid_input**", "- Bundles: unknown", "invalid_document", "Not checked.")
	wantContains(t, mustJSON(t, s), `"totals": null`, `"bundles": []`)
}

func TestSummaryOutputIsDeterministic(t *testing.T) {
	render := func() (js, md []byte) {
		w1 := mutate(t, example(t, "one-worker.json"), func(b *bundle.Bundle) {
			b.Dimensions["cache"] = "warm"
			b.Dimensions["batch"] = "large"
		})
		s := manifest.Summarize(example(t, "manifest.json"), map[string][]byte{idW1: w1})
		return mustJSON(t, s), SummaryMarkdown(s)
	}
	js1, md1 := render()
	wantContains(t, md1, "batch=large, cache=warm, worker_count=1")
	for i := 0; i < 20; i++ {
		js2, md2 := render()
		if !bytes.Equal(js1, js2) || !bytes.Equal(md1, md2) {
			t.Fatalf("render %d differs from the first render", i+2)
		}
	}
}
