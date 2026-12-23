# Next milestone: ready for outside users

Goal: someone who has never seen BenchPack can install a known version, import
their own Hyperfine export, and send a change that passes review. Nothing below
has been started. It adds no evidence rules and changes no verdict.

## Before starting

1. The commands under "Reproduce" in the README pass with the `summary` command
   included, and the README records the result. Completed locally on Windows
   with Go 1.26.4; hosted CI and minimum Go version still need verification.
2. Synthetic JSON examples have been run with a built binary. Run the
   remaining Markdown examples and verify their exact output.
3. The import has been tried on an export from a real, current Hyperfine
   version, kept outside the repository. The accepted fields were written from
   knowledge of the format; correct them and the synthetic fixture if needed.
   Explicitly distinguish the supported 1.x-style export from Hyperfine 2.x.

## Work, in order

### 1. README for a first-time reader

- Open with the problem, one import → validate → compare example and its
  output. Move the verification log and the test table to `docs/`.
- Add install instructions for a tagged version once one exists.

Done when the example can be followed from a clean checkout without reading
another file.

### 2. Contributor guide

- `CONTRIBUTING.md`: setup, the exact check commands, and the rules now under
  "Code style" in the README, moved and not copied.
- How to add an importer: own package, bytes in and bundle out, strict parsing,
  no inferred metadata, synthetic fixtures, refusal tests.
- `CHANGELOG.md` in the Keep a Changelog format, starting with Unreleased.
- `AGENTS.md` pointing to these files, and a security contact chosen by the
  owner.

Done when each rule is written in one place only.

### 3. CI on named versions

- Test on the Go version in `go.mod` and on the current stable release, each
  written as an explicit version.
- Add a Windows job: path comparison and exclusive file creation differ there.
- Pin actions to full commit ids with the version in a comment.
- Build the binary and run the README's CLI examples, checking exit codes.
- Keep read-only permissions, no secrets and no uploads.

Done when all jobs pass and a wrong expected exit code makes CI fail.

### 4. Lifecycle policy

- State what a version promises for bundle, metadata and report schemas and for
  finding codes, and how an old document is treated after a schema change.
- Keep one bundle per schema version as a fixture that must stay readable.
- Write down the release steps: changelog section, version constant, tag, notes.

Done when the policy is written and the schema fixture is tested.

## Owner decisions

- When to publish the repository and tag the first version.
- The security contact address.
- Whether v0.1 schemas are frozen at the first tag (recommended) or stay
  changeable until v1.

## Later, not in this milestone

A pyperf importer, importing Hyperfine memory usage, and comparing more than two
bundles (`summary` lists them but does not compare). Each needs a user who asks for it first.
