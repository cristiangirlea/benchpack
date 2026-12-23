package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
)

// Components flattens every comparison-relevant field of a bundle into a
// key/value map. Two bundles describe the same experiment exactly when their
// component maps are equal.
//
// Deliberately excluded: bundle_id, synthetic, repeat_count, artifacts, runs
// and provenance. They describe the evidence, not the experiment.
func Components(b *Bundle) map[string]string {
	c := map[string]string{
		"source.repository":       b.Source.Repository,
		"source.commit":           b.Source.Commit,
		"source.dirty":            strconv.FormatBool(b.Source.Dirty),
		"workload.name":           b.Workload.Name,
		"workload.config_digest":  b.Workload.ConfigDigest,
		"workload.fixture_digest": b.Workload.FixtureDigest,
		"environment.host_class":  b.Environment.HostClass,
		"environment.cpu":         b.Environment.CPU,
		"environment.memory":      b.Environment.Memory,
		"environment.storage":     b.Environment.Storage,
		"environment.os":          b.Environment.OS,
		"environment.arch":        b.Environment.Arch,
		"environment.runtime":     b.Environment.Runtime,
		"measurement.boundary":    b.Measurement.Boundary,
	}
	for k, v := range b.Workload.Settings {
		c["workload.settings."+k] = v
	}
	for _, rc := range b.ResourceCaps {
		c["resource_caps."+rc.Name] = capValue(rc)
	}
	for k, v := range b.Dimensions {
		c["dimensions."+k] = v
	}
	for _, m := range b.Measurement.Metrics {
		c["measurement.metrics."+m.Name+".unit"] = m.Unit
	}
	if b.ExpectedOutput != nil {
		if b.ExpectedOutput.Count != nil {
			c["expected_output.count"] = strconv.FormatInt(*b.ExpectedOutput.Count, 10)
		}
		c["expected_output.digest"] = b.ExpectedOutput.Digest
	}
	return c
}

func capValue(rc ResourceCap) string {
	if rc.Unbounded {
		return "unbounded"
	}
	if rc.Limit == nil {
		return ""
	}
	return FormatNumber(*rc.Limit) + " " + rc.Unit
}

// FormatNumber renders a float deterministically, without exponent notation
// and without inventing digits.
func FormatNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Fingerprint hashes a component map, skipping any excluded keys. Keys are
// sorted and both key and value are quoted, so the encoding is unambiguous.
func Fingerprint(components map[string]string, exclude ...string) string {
	skip := map[string]bool{}
	for _, k := range exclude {
		skip[k] = true
	}
	keys := make([]string, 0, len(components))
	for k := range components {
		if !skip[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(strconv.Quote(k)))
		h.Write([]byte{'='})
		h.Write([]byte(strconv.Quote(components[k])))
		h.Write([]byte{'\n'})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
