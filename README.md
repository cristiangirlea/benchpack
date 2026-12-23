# BenchPack

BenchPack validates and compares **benchmark evidence bundles**: small JSON
documents that say what was measured, on which commit, input, configuration
and host, and what every repeat produced.

It is not a benchmark runner. Hyperfine, pyperf and similar tools already
measure repeated runs. BenchPack takes the evidence afterwards and answers
two questions:

1. Is this evidence complete and internally consistent?
2. May these two bundles be compared at all, and if so, what do the recorded
   runs show?

It is local-first and deterministic: no network access, no telemetry, no
configuration file, no third-party dependencies. It is not specific to any
kind of workload.

> **Status: v0.1, unreleased.** All six Go packages, vet, formatting, build and synthetic JSON CLI checks passed locally (Windows, 2026-12-23). Real Hyperfine exports and hosted CI remain unverified.

## Build

Requires Go 1.22 or newer.

```
go build -o benchpack ./cmd/benchpack
```

## Usage

Flags go before positional arguments.

```
benchpack validate [--artifact name=path]... [--out-dir DIR] [--format markdown|json] BUNDLE.json
benchpack compare  --baseline A.json --candidate B.json [--vary KEY] [--out-dir DIR] [--format markdown|json]
benchpack summary  [--bundle bundle_id=path]... [--out-dir DIR] [--format markdown|json] MANIFEST.json
benchpack import hyperfine --export EXPORT.json --metadata META.json [--out-dir DIR]
benchpack digest   FILE...
benchpack version
```

| Exit code | Meaning |
| --- | --- |
| 0 | bundle valid / bundles comparable / summary complete / bundle imported |
| 1 | bundle invalid / any other comparison or summary verdict / import refused |
| 2 | bad invocation or local I/O error |

For `validate`, `compare` and `summary`, without `--out-dir` the result goes to
standard output in `--format` (Markdown by default). With `--out-dir` both a `.json` and a `.md` result
document are written there. That directory must not be the one holding an
input document, so results are always stored apart from inputs.

### Validate

```
benchpack validate examples/people-index/one-worker.json
```

Checks the schema, digest formats, that every planned repeat has an explicit
`measured`, `failed` or `not_run` entry, that run ids are unique, and that
every metric has a declared unit. `synthetic` and `source.dirty` must be
written out as `true` or `false`; leaving one out or setting it to `null` is
a `missing_field` error, never a silent `false`.

To check a declared artifact digest, name the file yourself:

```
benchpack validate \
  --artifact synthetic-marker=examples/people-index/artifacts/synthetic-marker.txt \
  examples/people-index/one-worker.json
```

BenchPack hashes exactly that file. It never follows paths from inside a
document and never scans a directory. An artifact you do not supply is
reported as `not_verified`.

### Compare

```
benchpack compare \
  --baseline  examples/people-index/one-worker.json \
  --candidate examples/people-index/three-workers.json \
  --vary dimensions.worker_count \
  --out-dir results
```

`--vary` names the single thing you changed on purpose. It must be a key
under `dimensions.` or `environment.`. Everything else that defines the
experiment has to be identical: commit, workload, config and fixture
digests, settings, host, resource caps, metric units, measurement boundary
and expected output.

| Verdict | Meaning |
| --- | --- |
| `comparable` | same experiment apart from the named dimension; every measured run produced the expected output |
| `not_comparable` | something other than the named dimension differs; each difference is listed |
| `correctness_failure` | a measured run produced the wrong output count or digest |
| `correctness_unverified` | a measured run records no output |
| `insufficient_data` | one side has no measured run, or no known value for a declared metric |
| `invalid_input` | a document failed validation |

Only `comparable` produces a metrics table. A run with the wrong output is a
correctness failure however quick it was.

### What a comparison reports

For each metric: every measured run's value with its run id, and the
minimum, median and maximum of those values per side, plus the ratio of the
medians. These describe the listed runs only. BenchPack reports no mean,
deviation, interval or significance, and makes no claim about other hosts,
datasets or workloads.

A missing value is shown as `unknown` (`null` in JSON). It is never zero.
A metric that is unknown in some measured runs is still summarised from the
known ones. A metric with no known value on a side makes the pair
`insufficient_data`.
Failed and not-run repeats stay in every result document with their reason.

### Summarise a set of bundles

A manifest lists the bundles that should exist, so a missing one is noticed:

```json
{
  "schema_version": "benchpack-manifest/v0.1",
  "manifest_id": "my-set",
  "description": "optional",
  "bundles": [
    { "bundle_id": "my-bundle", "sha256": "sha256:<64 hex>" },
    { "bundle_id": "my-other-bundle" }
  ]
}
```

`sha256` is optional and is the digest of the bundle file, as printed by
`benchpack digest`. Without it the digest status is `unknown` and a warning is
given. The manifest holds no paths; name each file yourself:

```
benchpack summary \
  --bundle people-index-synthetic-w1=examples/people-index/one-worker.json \
  --bundle people-index-synthetic-w3=examples/people-index/three-workers.json \
  examples/people-index/manifest.json
```

| Verdict | Meaning (the first that applies) |
| --- | --- |
| `invalid_input` | the manifest is invalid, a file was supplied for an undeclared bundle, or a supplied document is invalid, has another `bundle_id` or a different digest |
| `correctness_failure` | a measured run produced the wrong output |
| `incomplete` | a declared bundle was not supplied or has no measured run, or a measured run lacks an output or a metric value |
| `complete` | none of the above; failed and not-run repeats are allowed and counted |

The summary lists every declared bundle in manifest order with its own status,
run and output counts, and the minimum, median and maximum of each metric.
Evidence that is missing or was rejected is `unknown` (`null` in JSON). Metrics
are withheld, with a note, when a measured run's output is wrong or not
recorded. Bundles are not compared or ranked; use `compare` for that.

### Import a Hyperfine export

If you already have a file written by `hyperfine --export-json`, BenchPack can
turn one of its results into a bundle. It reads the two files you name and
never runs Hyperfine or the command.

```
benchpack import hyperfine \
  --export   examples/hyperfine/export.json \
  --metadata examples/hyperfine/one-worker.metadata.json \
  --out-dir  bundles
```

This writes `bundles/<bundle_id>.json` and refuses to replace an existing
file. Without `--out-dir` the bundle goes to standard output. Findings go to
standard error, and an import with any error writes nothing.

**Taken from the export:** each run's time, as metric `wall_time` in `s`, and
its exit code. A run with a non-zero or missing exit code becomes a `failed`
run and keeps its time, which then never enters a summary. The export's
SHA-256 is recorded as the artifact `hyperfine-export`, so you can check it
later with `validate --artifact hyperfine-export=EXPORT.json`. Its description
holds the command line, so keep secrets out of the commands you time.

**Not imported:** `user`, `system` and the statistics, which Hyperfine reports
per command and not per run, and `memory_usage_byte`, which gives a warning.
The minimum, maximum and mean are only used to check that they agree with the
listed times.

**Stated by you in the metadata document**, because the export does not record
it. Start from a file in `examples/hyperfine/`. The layout is the bundle's own,
without `runs` and `measurement.metrics`, and with these differences:

| Field | Rule |
| --- | --- |
| `schema_version` | `benchpack-hyperfine-metadata/v0.1` |
| `synthetic`, `source.dirty` | must be written out as `true` or `false` |
| `hyperfine.command`, `hyperfine.parameters` | select the result; both must equal the export exactly |
| `measurement.repeat_count` | how many runs you planned; must equal the number exported |
| `measurement.boundary` | what the time covers, including shell use and warmup runs, which the export does not mention |
| `run_outputs` | optional; one `{count, digest}` per run in export order, or `null` |

Hyperfine does not record what a command produced. Without `run_outputs` the
bundle is valid, but comparing it gives `correctness_unverified`, never
`comparable`. An import also says nothing about comparability: two results from
one export go through the same `compare` rules as any other pair. BenchPack
cannot check that your metadata is true.

The importer accepts the flat Hyperfine 1.x-style JSON shape with `times` and
`exit_codes`; Hyperfine 2.x format is not supported. An export is refused if
it has a field BenchPack does not know, or no per-run
times or exit codes (some older Hyperfine versions). The accepted fields were
written from knowledge of the format and have not been checked against a file
from a real Hyperfine run.

## The evidence document

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the full field list and
rules, and `examples/people-index/` for complete documents. In outline:

```json
{
  "schema_version": "benchpack/v0.1",
  "bundle_id": "my-bundle",
  "synthetic": false,
  "source": { "repository": "...", "commit": "<40 hex>", "dirty": false },
  "workload": {
    "name": "...",
    "config_digest": "sha256:<64 hex>",
    "fixture_digest": "sha256:<64 hex>",
    "settings": { "dataset_seed": "..." }
  },
  "environment": {
    "host_class": "...", "cpu": "...", "memory": "...", "storage": "...",
    "os": "...", "arch": "...", "runtime": "..."
  },
  "resource_caps": [
    { "name": "cpu", "unit": "cores", "limit": 8 },
    { "name": "memory", "unbounded": true }
  ],
  "dimensions": { "worker_count": "1" },
  "measurement": {
    "boundary": "what the timer covers and what it excludes",
    "repeat_count": 2,
    "metrics": [ { "name": "total", "unit": "ms" } ]
  },
  "expected_output": { "count": 50000, "digest": "sha256:<64 hex>" },
  "artifacts": [ { "name": "...", "sha256": "sha256:<64 hex>" } ],
  "runs": [
    { "run_id": "r1", "status": "measured", "metrics": { "total": 30000 },
      "output": { "count": 50000, "digest": "sha256:<64 hex>" } },
    { "run_id": "r2", "status": "failed", "reason": "why it failed" }
  ],
  "provenance": { "collector": "tool that produced the numbers" }
}
```

`benchpack digest FILE` prints a file's digest in the `sha256:<hex>` form the
document expects.

## Worked example: People Index, one worker against three

`examples/people-index/` holds three hand-written bundles describing an
imaginary reindex job with one and with three workers, and a manifest.

**Everything in them is fabricated.** No Elasticsearch cluster was started,
no People Index code was run, and none of the numbers is a measurement. The
documents exist to exercise the rules. The bundles are marked
`"synthetic": true` and their provenance says so.

| File | What it shows |
| --- | --- |
| `one-worker.json` | 3 repeats, all measured |
| `three-workers.json` | 4 repeats: 3 measured, 1 failed and retained |
| `three-workers-output-mismatch.json` | a quick run that indexed 49998 documents instead of 50000 |
| `manifest.json` | declares the first two and a `w5` bundle that does not exist, so its summary is `incomplete` |
| `artifacts/synthetic-marker.txt` | the three bytes `abc`, whose SHA-256 is a published test vector |

Each bundle records the commit, dataset seed and shape, shard, replica and
refresh settings, bulk batch size, worker count, host class, storage,
resource caps, per-phase timings with the measurement boundary, the expected
output count and digest, and each run's actual output.

Naming the worker count as the changed dimension makes the first pair
comparable, because every other component matches:

```
benchpack compare --baseline examples/people-index/one-worker.json \
  --candidate examples/people-index/three-workers.json \
  --vary dimensions.worker_count
```

The same pair without `--vary` is `not_comparable`. So is any pair where the
dataset, an Elasticsearch setting, a unit, the measurement boundary or an
undeclared dimension differs. Against the mismatch document the verdict is
`correctness_failure` and no metric is compared.

## Verification

None of these commands needs network access; the module has no dependencies.

### Recorded local checks (2026-12-23)

Windows/amd64, Go 1.26.4, module and toolchain downloads disabled:

- `gofmt -l .`: no output; `go vet -p 1 ./...`: exit 0.
- `go test -p 1 -count=1 ./...`: all six packages passed (cmd/benchpack,
  internal/bundle, compare, hyperfine, manifest and report).
- Standalone build succeeded; `version` printed `0.1.0`.
- Synthetic JSON CLI checks: validate with explicit artifact (0), comparable
  pair (0), incomplete manifest with intentionally missing w5 (1), and
  Hyperfine fixture import (0). Outputs parsed as JSON.

After the evidence-presence, missing-measurement and comparison wording
corrections, the coordinator reran formatting, vet and all six package
test suites on Go 1.26.4 windows/amd64 on 2026-12-23: all passed. A standalone
build and version check succeeded, and the five validate/compare/digest
Markdown examples below matched all expected exit codes and lines. Independent
source-and-test review approved the latest changes. Real Hyperfine exports and
hosted CI remain separate verification steps; the examples are synthetic.

### Reproduce

```
gofmt -l .
go vet -p 1 ./...
go test -p 1 -count=1 ./...
go build -o benchpack ./cmd/benchpack
```

On Windows build with `-o benchpack.exe`. `gofmt -l .` must print nothing and
the others must exit 0. The test run must show an `ok` line for all six packages listed above.

### CLI examples (first five checked standalone)

Build with `go build -o benchpack ./cmd/benchpack`, then check the CLI
against the fixtures. Expected exit codes and the first line of the Markdown
verdict:

| Command | Exit | Expected line |
| --- | --- | --- |
| `benchpack validate examples/people-index/one-worker.json` | 0 | `- Result: **valid**` |
| `benchpack compare --baseline examples/people-index/one-worker.json --candidate examples/people-index/three-workers.json --vary dimensions.worker_count` | 0 | `- Verdict: **comparable**` |
| same, without `--vary` | 1 | `- Verdict: **not_comparable**` |
| `benchpack compare --baseline examples/people-index/one-worker.json --candidate examples/people-index/three-workers-output-mismatch.json --vary dimensions.worker_count` | 1 | `- Verdict: **correctness_failure**` |
| `benchpack digest examples/people-index/artifacts/synthetic-marker.txt` | 0 | `sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  examples/people-index/artifacts/synthetic-marker.txt` |

For the comparable pair the metrics table should contain this row for
`total` (from the fabricated values; median 30000 against 14000):

```
| total | ms | r1=30000, r2=30500, r3=29500 | r1=14000, r3=14500, r4=13500 | 30000 | 14000 | 0.4667 | - |
```

The `summary` command shown under
[Summarise a set of bundles](#summarise-a-set-of-bundles) should exit 1 with
`- Verdict: **incomplete**` and contain these rows:

```
| people-index-synthetic-w3 | total | ms | r1=14000, r3=14500, r4=13500 | 0 | 13500 | 14000 | 14500 | - |
| people-index-synthetic-w5 | unknown | unknown | unknown | unknown | unknown | unknown | unknown | no accepted document |
```

Running a command twice should give byte-identical output.

For the import, in this order, starting without a `bundles` directory:

| Command | Exit | Expected line |
| --- | --- | --- |
| `benchpack import hyperfine --export examples/hyperfine/export.json --metadata examples/hyperfine/one-worker.metadata.json --out-dir bundles` | 0 | `wrote bundles/widget-sort-synthetic-w1.json` |
| the same command again | 2 | an error on standard error; the file is unchanged |
| `benchpack import hyperfine --export examples/hyperfine/export.json --metadata examples/hyperfine/three-workers.metadata.json --out-dir bundles` | 0 | `wrote bundles/widget-sort-synthetic-w3.json` |
| `benchpack validate --artifact hyperfine-export=examples/hyperfine/export.json bundles/widget-sort-synthetic-w1.json` | 0 | `- Result: **valid**` |
| `benchpack compare --baseline bundles/widget-sort-synthetic-w1.json --candidate bundles/widget-sort-synthetic-w3.json --vary dimensions.worker_count` | 0 | `- Verdict: **comparable**` |

The last one should contain this row (fabricated values):

```
| wall_time | s | r1=0.5, r2=0.75, r3=0.625 | r1=0.25, r2=0.375, r3=0.3125 | 0.625 | 0.3125 | 0.5000 | - |
```

### Where each requirement is tested

| Requirement | Test |
| --- | --- |
| invalid digest rejected | `bundle`: `TestInvalidDigestRejected`, `TestArtifactDigestChecks` |
| missing measurement is unknown, not zero | `bundle`: `TestMissingMeasurementIsUnknownNotZero`; `compare`: `TestUnknownValueStaysUnknownInSummary`; `report`: `TestMissingMeasurementRendersUnknownNotZero` |
| unstated `synthetic` or `source.dirty` rejected | `bundle`: `TestSyntheticAndDirtyMustBeStated` |
| metric with no known value on a side is insufficient data | `compare`: `TestMetricWithNoKnownValuesIsInsufficientData`, `TestNoKnownValuesKeepsVerdictPrecedence` |
| failed run retained | `bundle`: `TestFailedAndNotRunRunsAreRetained`; `compare`: `TestFailedRunAndProvenanceSurviveComparison` |
| incompatible configs not comparable | `compare`: `TestIncompatibleConfigsNotComparable`, `TestChangedInputNotComparable`, `TestChangedElasticsearchSettingsNotComparable`, `TestMeasurementBoundaryChangeNotComparable`, `TestUndeclaredDimensionNotComparable` |
| duplicate run rejected | `bundle`: `TestDuplicateRunRejected` |
| repeat values visible | `report`: `TestRepeatValuesVisible` |
| units mismatch rejected | `compare`: `TestUnitsMismatchRejected` |
| declared worker-count change permitted | `compare`: `TestDeclaredWorkerCountChangeIsComparable` |
| output mismatch is a correctness failure | `compare`: `TestOutputMismatchIsCorrectnessFailureNotAResult`; `report`: `TestCorrectnessFailureNeverRendersARatio` |
| results stored apart from inputs | `cmd/benchpack`: `TestResultDirectoryMustNotHoldTheInput` |
| deterministic output | `report`: `TestOutputsAreDeterministic`; `hyperfine`: `TestImportedBundleRoundTripsDeterministically` |
| import takes run values unchanged and adds no metric | `hyperfine`: `TestImportKeepsEveryRunValue`, `TestMemoryUsageIsReportedAsNotImported` |
| import keeps failed runs | `hyperfine`: `TestFailedRunsAreRetained` |
| import never assumes an output | `hyperfine`: `TestOutputsAreNeverAssumed` |
| unusable or edited export refused | `hyperfine`: `TestUnusableExportsAreRefused`, `TestAmbiguousResultIsRefused` |
| incomplete metadata refused | `hyperfine`: `TestIncompleteMetadataIsRefused` |
| imported bundles pass through every compare gate | `cmd/benchpack`: `TestImportedBundlesGoThroughTheCompareGates` |
| refused import writes nothing; no file is replaced | `cmd/benchpack`: `TestRefusedImportWritesNothing`, `TestImportNeverReplacesAFile` |
| missing bundle or digest is unknown | `manifest`: `TestMissingBundleIsUnknown`, `TestUndeclaredDigestIsUnknownNotVerified`; `report`: `TestSummaryRendersMissingEvidenceAsUnknown` |
| unknown values make a bundle incomplete | `manifest`: `TestUnknownEvidenceMakesABundleIncomplete` |
| wrong output withholds a bundle's metrics | `manifest`: `TestWrongOutputWithholdsMetrics` |
| rejected or undeclared bundle documents are not summarised | `manifest`: `TestRejectedDocumentsAreNotSummarised`, `TestUndeclaredBundleRejected` |
| invalid manifest rejected | `manifest`: `TestInvalidManifestRejected`; `report`: `TestSummaryOfAnUnusableManifest` |
| summary never compares bundles | `report`: `TestSummaryNeverRanksBundles` |
| summary is deterministic and independent of flag order | `manifest`: `TestSummaryIsDeterministic`; `report`: `TestSummaryOutputIsDeterministic`; `cmd/benchpack`: `TestSummaryExitCodes` |
| summary results stored apart from inputs | `cmd/benchpack`: `TestSummaryResultsAreWrittenSeparatelyFromInputs` |

## Continuous integration

`.github/workflows/ci.yml` runs a `gofmt` gate, `go vet ./...` and
`go test -count=1 ./...` on a standard `ubuntu-latest` runner with read-only
repository permissions. The checkout does not keep credentials. It uses no
secrets, uploads no artifacts and deploys nothing.

## Code style

- Standard library only. Adding a dependency needs a stated reason.
- `gofmt` formatting is required; CI fails on any file `gofmt -l .` lists.
- Finding, reason and verdict codes are stable identifiers. Add new ones
  rather than changing the meaning of an existing one.
- Result documents must stay deterministic: no clock, hostname, user name,
  environment variable or local path in any output.
- Test data is fabricated and marked `"synthetic": true`. Never commit real
  measurements, credentials or customer data as fixtures.
- Each rule has a test that names it; a behaviour change updates that test
  and the table above.

## Lifecycle

- `schema_version` is `benchpack/v0.1`. Documents with any other value are
  rejected, so a later schema needs an explicit new version string.
- Result documents carry their own `report_version`
  (`benchpack-validation/v0.1`, `benchpack-comparison/v0.1`,
  `benchpack-summary/v0.1`).
- Import metadata and manifests have their own versions,
  `benchpack-hyperfine-metadata/v0.1` and `benchpack-manifest/v0.1`.
- v0.1 is an early development milestone and makes no stability promise;
  fields and codes may change between 0.x releases.
- The next milestone is planned in [docs/ROADMAP.md](docs/ROADMAP.md).

## Limits of v0.1

- The only importer is for Hyperfine JSON exports, one result at a time. For
  pyperf and others you write the evidence document or generate it yourself.
- One changed dimension and two bundles per comparison. A summary covers more
  bundles but does not compare them.
- No unit conversion: `ms` against `s` is a mismatch.
- No statistics beyond the minimum, median and maximum of the listed values.

## License

MIT; see [LICENSE](LICENSE).
