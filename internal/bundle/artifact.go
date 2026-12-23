package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// Artifact check statuses.
const (
	ArtifactVerified    = "verified"
	ArtifactMismatch    = "mismatch"
	ArtifactUnreadable  = "unreadable"
	ArtifactNotVerified = "not_verified"
)

// ArtifactCheck is the outcome for one declared artifact. Local paths are
// deliberately left out so result documents do not depend on the machine.
type ArtifactCheck struct {
	Name     string `json:"name"`
	Declared string `json:"declared_sha256"`
	Actual   string `json:"actual_sha256"`
	Status   string `json:"status"`
}

// HashFile returns the "sha256:<hex>" digest of one regular local file.
func HashFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyArtifacts checks declared artifact digests against the files the
// caller explicitly supplied (artifact name -> local path). It opens only
// those exact paths. A declared artifact with no supplied path is reported
// as not_verified, which is neither a pass nor a failure.
func VerifyArtifacts(b *Bundle, supplied map[string]string) ([]ArtifactCheck, []Finding) {
	checks := []ArtifactCheck{}
	findings := []Finding{}
	declared := map[string]bool{}

	for i, a := range b.Artifacts {
		declared[a.Name] = true
		check := ArtifactCheck{Name: a.Name, Declared: a.SHA256, Status: ArtifactNotVerified}
		path, ok := supplied[a.Name]
		if ok {
			findingPath := fmt.Sprintf("artifacts[%d]", i)
			actual, err := HashFile(path)
			switch {
			case err != nil:
				check.Status = ArtifactUnreadable
				findings = append(findings, Finding{
					Severity: SeverityError,
					Code:     "artifact_unreadable",
					Path:     findingPath,
					Message:  fmt.Sprintf("supplied file for artifact %q could not be read as a regular file", a.Name),
				})
			case actual != a.SHA256:
				check.Actual = actual
				check.Status = ArtifactMismatch
				findings = append(findings, Finding{
					Severity: SeverityError,
					Code:     "artifact_digest_mismatch",
					Path:     findingPath,
					Message:  fmt.Sprintf("artifact %q: declared %s but the supplied file hashes to %s", a.Name, a.SHA256, actual),
				})
			default:
				check.Actual = actual
				check.Status = ArtifactVerified
			}
		}
		checks = append(checks, check)
	}

	for _, name := range sortedKeys(supplied) {
		if !declared[name] {
			findings = append(findings, Finding{
				Severity: SeverityError,
				Code:     "undeclared_artifact",
				Path:     "artifacts",
				Message:  fmt.Sprintf("a file was supplied for artifact %q, which the bundle does not declare", name),
			})
		}
	}
	return checks, findings
}
