# BenchPack architecture (v0.1)

BenchPack checks benchmark *evidence*. It does not run benchmarks. Tools such
as Hyperfine and pyperf already measure repeated runs well; BenchPack starts
where they stop, with a document describing what was run, on what, and what
came out.

## Layout

```
cmd/benchpack/        CLI: argument parsing, file I/O, exit codes
internal/bundle/      evidence document: schema, strict parsing, validation,
                      fingerprint components, artifact digest check, run views
internal/compare/     comparability decision and per-metric summary
internal/manifest/    declared set of bundles: completeness and per-bundle summary
internal/report/      validation result document, JSON and Markdown rendering
internal/hyperfine/   Hyperfine JSON export + user metadata → evidence document
examples/people-index synthetic fixtures (fabricated; nothing was measured)
examples/hyperfine    synthetic export and import metadata (fabricated)
```

Dependencies point one way: `cmd` → `report` → `manifest` → `compare` → `bundle`, and
`cmd` → `hyperfine` → `bundle`. Nothing else knows about Hyperfine. Only
`cmd` and `bundle.HashFile` touch the file system. The module has no
third-party dependencies.

## Data flow

```
bundle.json ──Parse──▶ Bundle ──Validate──▶ findings
                          │
                          ├──Components──▶ key/value map ──Fingerprint──▶ sha256
                          └──Views───────▶ every run, one slot per declared metric

two bundles ──compare.Compare──▶ Comparison (verdict, reasons, differences, metrics)

manifest + named bundles ──manifest.Summarize──▶ Summary (verdict, totals, one entry per bundle)

Validation | Comparison | Summary ──report──▶ JSON and Markdown bytes ──cmd──▶ stdout or --out-dir

export.json + metadata.json ──hyperfine.Import──▶ Bundle ──Validate──▶ bundle.json
```

## Hyperfine import

`hyperfine.Import(export, metadata)` works on bytes and returns either a bundle
that passed `bundle.Validate` or no bundle and the reasons. The result is an
ordinary bundle; `compare` cannot tell how it was made and applies every rule.

- Both documents are parsed strictly. An export field the importer does not
  know is an error, so a format change is noticed and not silently dropped.
- The result is selected by exact command and parameters. The importer never
  derives a dimension or setting from them.
- Run values come only from `times`. Aggregates (`user`, `system`, mean and so
  on) are never copied into runs. The stated min, max and mean must agree with
  the times, which catches an edited or truncated export.
- A non-zero or absent exit code makes a run `failed`. This is conservative for
  commands that exit non-zero by design.
- `synthetic` and `source.dirty` must be present in the metadata, because an
  absent boolean would otherwise read as `false`.
- The export's digest is stored as the artifact `hyperfine-export`. Artifacts
  are not fingerprint components, so this never affects comparability.

Import errors use the same finding shape as validation. Paths starting with
`export` or `metadata` refer to that file; other paths are bundle fields, which
have the same place in the metadata document.

## The evidence document

One document describes one configuration of one workload and all of its
planned repeats. Fields:

| Field | Purpose |
| --- | --- |
| `schema_version` | must be `benchpack/v0.1` |
| `bundle_id` | lowercase id, also used in result file names |
| `synthetic` | marks fabricated data; carried into every result |
| `source` | repository, full commit id, dirty flag |
| `workload` | name, `config_digest`, `fixture_digest`, free-form `settings` |
| `environment` | host class, cpu, memory, storage, os, arch, runtime |
| `resource_caps` | named limits with units, or an explicit `unbounded` |
| `dimensions` | the experimental variables, e.g. `worker_count` |
| `measurement` | boundary text, `repeat_count`, metric names with units |
| `expected_output` | count and digest a correct run must produce |
| `artifacts` | optional named file digests |
| `runs` | one entry per planned repeat |
| `provenance` | which tool collected the numbers, when, notes |

Parsing is strict: fixed fields in bundles, Hyperfine inputs and manifests use
exact JSON names. Unknown or differently cased field names, duplicate object keys
and trailing data are errors. Free-form map labels remain case-sensitive and
are not normalized, so distinct labels such as `cpu` and `CPU` stay distinct.

`synthetic` and `source.dirty` must be written out as `true` or `false`. A
document that leaves either out, or sets it to `null`, still parses but fails
validation with `missing_field`, because an absent boolean would otherwise
read as `false`: measured data from a clean working tree.

### Runs

`len(runs)` must equal `repeat_count`, and each run has one status:

- `measured` – completed. A declared metric with no value (absent or `null`)
  is reported as **unknown**. It is never turned into zero and never enters a
  summary.
- `failed` – must carry a `reason`. Any partial metrics are kept and shown.
- `not_run` – must carry a `reason` and no metrics.

Runs are never dropped. Result documents list every run of every input.

### Output correctness

Each run may record the output it produced (`count` and `digest`). Against
`expected_output` a run is `match`, `mismatch`, `not_recorded`, or
`not_applicable` (for `not_run`).

### Artifacts

`artifacts` declares digests. A digest is checked only when the caller passes
`--artifact name=path` for that exact name; BenchPack then hashes that one
file. It never resolves paths from inside a document and never lists a
directory. A declared artifact with no supplied path is `not_verified`, which
is neither a pass nor a failure. Result documents record digests, not paths.

## Fingerprint

`bundle.Components` flattens the experiment-defining fields into a sorted
key/value list:

```
source.repository, source.commit, source.dirty
workload.name, workload.config_digest, workload.fixture_digest
workload.settings.<key>
environment.<field>
resource_caps.<name>
dimensions.<key>
measurement.boundary
measurement.metrics.<name>.unit
expected_output.count, expected_output.digest
```

The fingerprint is the SHA-256 of those pairs, each key and value quoted, one
pair per line. Left out on purpose because they describe the evidence rather
than the experiment: `bundle_id`, `synthetic`, `repeat_count`, `artifacts`,
`runs`, `provenance`.

## Comparison rules

`compare.Compare(baseline, candidate, vary)` returns one verdict. They are
checked in this order and the first that applies wins:

| Verdict | When |
| --- | --- |
| `invalid_input` | either document fails validation |
| `not_comparable` | the component lists differ anywhere other than the one named `vary` key, or `vary` is unusable |
| `correctness_failure` | a measured run's output does not match the expected count/digest |
| `insufficient_data` | a side has no measured run, or its measured runs hold no known value for a declared metric |
| `correctness_unverified` | a measured run records no output |
| `comparable` | none of the above |

`vary` rules:

- At most one key, and it must start with `dimensions.` or `environment.`.
  Source, workload, settings, input, caps, units, boundary and expected
  output can never be the changed dimension.
- The key must exist on both sides and its values must differ.
- Every other component must be identical. Any other difference, including a
  dimension that only one side declares, is listed as a reason.

Both sides' *fixed fingerprint* (the fingerprint without the `vary` key) is
reported, so "everything else was held fixed" is a checkable equality.

Only `comparable` produces a metrics table. Every other verdict returns an
empty `metrics` list, so a wrong-output run that happens to be quick cannot
be read as a performance result.

A metric whose value is unknown in some measured runs but known in at least
one on each side does not change the verdict: the unknown values are listed
and counted, and the summary covers the known ones. A metric with no known
value at all on a side gives `insufficient_data` with a `no_known_values`
reason per side and metric, baseline first, in declaration order.

### What the metrics table contains

Per declared metric: each measured run's value labelled with its run id, the
count of known and unknown values, and the minimum, median and maximum of the
known values on each side, plus the ratio of the two medians.

For an even number of known values, BenchPack averages the middle pair
without overflowing their sum. If the baseline median is zero or dividing
the candidate median by it overflows, both medians remain visible. The
ratio is unknown (JSON `null`) and the metric note explains why. If the ratio
overflows and measured runs lack values, the note also explains that the
medians cover the known values only.

These describe the listed runs and nothing else. There is no mean, standard
deviation, confidence interval or significance test, because each of those
is a claim about runs that were not made. Units are opaque labels; BenchPack
does not convert between them, so `ms` against `s` is a mismatch.

## Manifest summary

`manifest.Summarize(manifest, supplied)` checks a declared list of bundles. The
verdicts are listed in the README. The rules behind them:

- The manifest is parsed strictly and holds no paths. The caller names the file
  for each `bundle_id`, as with artifacts. A named file that cannot be read is
  an I/O error (exit 2), not missing evidence.
- An invalid manifest stops the check: `totals` is `null` and no bundle is
  listed, because the declared set is not known.
- Each entry has a status: `unknown` (not supplied), `invalid`,
  `correctness_failure`, `incomplete` or `complete`. `evidence` is `null` for
  the first two, so a rejected document contributes only its digest and
  findings.
- Metrics use the same per-run sample as a comparison and the same gate: a
  measured run with a wrong or unrecorded output withholds them.
- A missing `sha256` declaration is a warning and does not change the status,
  like an artifact that is `not_verified`.
- Values are never combined across bundles. Whether two bundles may be set side
  by side is decided only by `compare`.

## Determinism

- Result documents contain no timestamp, hostname, user name or local path.
- JSON comes from fixed-order structs; the only maps are written in key order.
- A summary follows manifest order, whatever the order of `--bundle` flags.
- Findings, reasons and differences are produced in input order or sorted
  key order.
- Each result records the SHA-256 of the input bytes it was derived from.

The same input bytes and flags give the same output bytes on any machine.

## Separation of inputs and results

With `--out-dir`, the CLI refuses a directory that holds one of the input
documents, and otherwise writes only `<name>.json` and `<name>.md` there.
`import` writes only `<bundle_id>.json` and fails if that file exists, because
a bundle is evidence and not a regenerated report.
Inputs are opened read-only and never modified.

## Deliberate limits of v0.1

- No benchmark runner. The only importer reads Hyperfine JSON exports; any
  other evidence document is written by the user or their own script.
- One changed dimension per comparison, two bundles per comparison.
- No unit conversion, no statistics beyond min/median/max of listed values.
- No network access, telemetry, configuration file or environment variable.
