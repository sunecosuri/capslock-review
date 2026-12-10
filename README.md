# capslock-review

`capslock-review` compares Google [`capslock`](https://github.com/google/capslock) JSON capability reports between a base revision and a head revision, detects added capabilities, removed capabilities, new call paths to existing capabilities, and optional `go.mod` `replace` directive changes against `.capslock-review.yaml`, and renders a Markdown report for pull request comments.

The Go binary reads local files only and contains no GitHub API client. A companion GitHub Composite Action (`action.yml`) and sample workflow (`.github/workflows/capslock-review.yml`) handle checkouts, running `capslock`, and posting sticky pull request comments via `marocchino/sticky-pull-request-comment`.

## Run locally

Install `capslock` and `capslock-review`:

```bash
go install github.com/google/capslock/cmd/capslock@v0.3.4
go install github.com/sunecosuri/capslock-review/cmd/capslock-review@latest
```

`capslock` must be built with a Go toolchain at least as new as the `go` directive in the target module's `go.mod`. Avoid reusing an older prebuilt or cached `capslock` binary when analyzing a module that requires a newer Go version.

To build from a local checkout instead, run:

```bash
go build -o capslock-review ./cmd/capslock-review
```

Generate `capslock` JSON snapshots for the base and head revisions, then compare them:

```bash
capslock -packages=./... -output=json > base.json
# Switch to the updated dependency revision, then run:
capslock -packages=./... -output=json > head.json

capslock-review --base base.json --head head.json
```

### CLI flags and exit codes

| Flag | Required | Default | Description |
| :--- | :--- | :--- | :--- |
| `--base` | Yes | `""` | Path to the base `capslock -output=json` file. |
| `--head` | Yes | `""` | Path to the head `capslock -output=json` file. |
| `--base-go-mod` | No | `""` | Path to the base `go.mod` file for `replace` directive diffs. Must be paired with `--head-go-mod`. |
| `--head-go-mod` | No | `""` | Path to the head `go.mod` file for `replace` directive diffs. Must be paired with `--base-go-mod`. |
| `--config` | No | `.capslock-review.yaml` | Path to the policy file. If omitted and `.capslock-review.yaml` is absent in the working directory, built-in defaults apply. If passed explicitly and missing, the command exits with code `1`. |
| `--output` | No | stdout | File path where the Markdown report is written. |
| `--verdict-output` | No | `""` | File path where a single-line JSON verdict summary is written. Can be combined with `--output` or stdout. |
| `--evidence-output` | No | `""` | File path where a pretty-printed version-1 JSON evidence pack is written. |
| `--embed-evidence` | No | `false` | Append the evidence JSON inside a collapsed `<details>` block at the end of the Markdown output. Works with stdout and `--output`. |

Exit codes:

- `0`: Report generated (both safe and new-capability verdicts exit `0`).
- `1`: Failed to read or parse config, input JSON, `go.mod` files, or write `--output`, `--verdict-output`, or `--evidence-output`.
- `2`: Invalid flags, unexpected positional arguments, missing `--base` or `--head`, or passing only one of `--base-go-mod` or `--head-go-mod`.

When `--verdict-output` is set, `capslock-review` writes a JSON object with this schema:

```json
{"verdict":"new_capabilities","added":3,"removed":0,"new_paths":0,"type_arg_only_paths":0,"ignored":0,"high":2,"medium":1,"low":0}
```

- `verdict`: `"new_capabilities"` when one or more non-ignored capabilities are added, or `"no_new_capabilities"` otherwise. New paths to existing capabilities do not change `verdict`.
- `added`: Count of non-ignored added capability grants.
- `removed`: Count of non-ignored removed capability grants.
- `new_paths`: Count of non-ignored existing `(package, capability)` grants with new `via` packages or new call paths.
- `type_arg_only_paths`: Count of non-ignored existing grants whose head-only call paths pair uniquely with a base-only call path under the strict type-argument spelling rules (see [Paths differing only in type argument spelling](#paths-differing-only-in-type-argument-spelling)). Not included in `new_paths`.
- `ignored`: Total count of added, removed, and new-path findings ignored by configuration.
- `high`, `medium`, `low`: Counts of non-ignored added grants by severity (separate from `new_paths`).

### Evidence pack (`--evidence-output` and `--embed-evidence`)

Hand the evidence JSON pack to an AI agent alongside module and package context to judge whether a newly granted capability is plausible and expected for that package.

When `--evidence-output` is set, `capslock-review` writes pretty-printed version-1 JSON (default cap of `10` call paths per added grant):

```json
{
  "version": 1,
  "verdict": "new_capabilities",
  "counts": {
    "added": 3,
    "removed": 0,
    "new_paths": 0,
    "type_arg_only_paths": 0,
    "ignored_added": 0,
    "ignored_removed": 0,
    "ignored_new_paths": 0,
    "high": 2,
    "medium": 1,
    "low": 0
  },
  "modules": [
    {
      "path": "example.com/extdep",
      "change": "updated",
      "base_version": "v1.0.0",
      "head_version": "v1.1.0"
    }
  ],
  "module_replaces": [],
  "added": [
    {
      "package": "example.com/sampleapp",
      "package_name": "main",
      "module": null,
      "capability": "EXEC",
      "severity": "high",
      "direct": false,
      "transitive": true,
      "via_packages": ["example.com/extdep"],
      "new_functions": ["example.com/sampleapp.main"],
      "call_paths": [
        {
          "dep_path": "example.com/sampleapp.main example.com/extdep.RunCmd os/exec.Command",
          "steps": [
            {
              "name": "example.com/sampleapp.main",
              "package": "example.com/sampleapp"
            }
          ]
        }
      ],
      "call_path_count": 1,
      "call_paths_truncated": false
    }
  ],
  "new_paths": [],
  "type_arg_only_paths": [],
  "removed": []
}
```

Key fields and rules:

- `modules[]`: Base-to-head Go module changes (`added`, `removed`, or `updated`), omitting empty version fields.
- `module_replaces[]`: Base-to-head `go.mod` `replace` directive changes (`added`, `removed`, or `changed`) when `--base-go-mod` and `--head-go-mod` are provided.
- `added[].module`: `null` when no external module matches the package import path (for example, the main module), or `{ "path", "base_version", "head_version" }` using the longest matching module prefix.
- `added[].new_functions`: Sorted distinct function names in the head grant minus functions in the base grant for the same `(package, capability)` key.
- `added[].call_paths`, `call_path_count`, `call_paths_truncated`: Up to `10` call paths by default (`MaxEvidenceCallPathsPerGrant`). `call_path_count` records the total before capping, and `call_paths_truncated` is `true` when included paths are fewer than `call_path_count`.
- `new_paths[]`: Existing `(package, capability)` grants with newly introduced `via` packages or line-number-independent call paths, including `became_direct`, `new_via_packages`, `new_functions`, `call_paths`, `call_path_count`, and `call_paths_truncated` (subject to the same per-grant cap and staged embedding degradation).
- `type_arg_only_paths[]`: Same shape as `new_paths[]`, for call paths that satisfy the strict type-argument spelling demotion rules. `new_via_packages` is always empty, and `new_functions` contains only new functions present in the demoted paths.
- `removed[]`: Basic identifiers only (`package`, optional `package_name`, `capability`, and `severity`).

### Paths differing only in type argument spelling

`capslock` can spell the same generic instantiation with a type alias or its target across runs on identical code, for example `slices.SortFunc[[]os.DirEntry, os.DirEntry]` and `slices.SortFunc[[]io/fs.DirEntry, io/fs.DirEntry]` (`os.DirEntry` is an alias of `io/fs.DirEntry`).

`capslock-review` moves a head-only call path from `New paths to existing capabilities` into `Paths differing only in type argument spelling` (`type_arg_only_paths`) only when every condition below holds. Any failed check, ambiguity, or parse error fails closed and keeps the path in `New paths to existing capabilities`:

1. **Base-only pairing**: The candidate pairs a head-only call path with a base-only call path (using exact `CallPathSignature`). Surviving base paths never absorb newly added instantiations.
2. **Step structure**: Both paths have the same non-zero step count, matching `Package` on every step, identical non-type-argument text (function name, receiver shape, method name, and suffixes such as `$1`, `$thunk`, or `$bound`), at least one step with a bracketed type argument list, and consistent `DepPath` values. Lexical scanning accounts for nested brackets, string, raw-string, and rune literals, and comments.
3. **Type-argument skeleton**: Every type argument list has the same arity and identical Go type structure (`*`, `[]`, `[N]` including length `N`, `map[K]V`, channel direction, `func` signature shape, `struct` fields and tags, `interface` methods and type terms, and nested generic applications `G[...]`).
4. **Leaf type tokens**: Every differing named type token has the same trailing identifier and matching package qualification (`pkgB.Ident` versus `pkgH.Ident`), except the Go specification aliases `byte`/`uint8` and `rune`/`int32`. `any` versus `interface{}` has a different skeleton and stays in `new_paths`.
5. **Package boundary**: Every differing package pair `(pkgB, pkgH)` is either two Go standard library packages, or two non-stdlib packages that both exist in base `PackageInfo`, belong to the same module in base `ModuleInfo`, and do not belong to a module added in head. Standard library and non-stdlib packages never match across boundaries.
6. **Package conversion consistency**: All differing package pairs within one path pair reduce to a single unordered package pair, and one `(pkgB, Ident)` never splits into different head packages (or vice versa).
7. **Strict uniqueness**: Within a grant, each stripped-signature group must contain exactly one base-only path and one head-only path. Groups with multiple candidates keep all head-only paths in `new_paths`.
8. **Site filename and functions**: When both corresponding steps carry a non-empty `Site.Filename`, the filenames must match. `type_arg_only_paths[].new_functions` includes only new functions from the demoted paths.

Demoted paths are not counted in `new_paths` and do not trigger `label-on-new-paths`, while remaining visible in Markdown and JSON output.

When `--embed-evidence` is set, `capslock-review` appends the JSON inside a collapsed `<details><summary>Evidence (JSON)</summary>...</details>` block at the end of the Markdown report while keeping the combined output within GitHub's comment limit (`64,000` runes). The human-readable report body comes first. If the combined comment exceeds `64,000` runes, `capslock-review` retries embedding with per-grant call-path caps of `5`, `2`, `1`, and `0`. If even cap `0` does not fit, it omits the JSON and appends a complete `<details>` block advising callers to use `--evidence-output` instead.

## Configure `.capslock-review.yaml`

`capslock-review` decodes `.capslock-review.yaml` strictly and rejects unknown fields or multiple YAML documents.

### Schema

| Field | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `version` | integer | `1` | Schema version. Only `1` is supported. |
| `default_severity` | string | `medium` | Fallback severity for capabilities not listed in `capabilities` or built-in defaults. Allowed values are `high`, `medium`, `low`, and `ignore`. |
| `capabilities` | map of string to string | `{}` | Per-capability severity overrides. Keys accept short names (`EXEC`, `MODIFY_SYSTEM_STATE/ENV`) or legacy `CAPABILITY_*` names (`CAPABILITY_EXEC`). |

Built-in default severities:

| Severity | Capabilities |
| :--- | :--- |
| `high` | `ARBITRARY_EXECUTION`, `EXEC`, `UNSAFE_POINTER`, `CGO`, `SYSTEM_CALLS`, `NETWORK`, `FILES` |
| `medium` | `OPERATING_SYSTEM`, `MODIFY_SYSTEM_STATE`, `READ_SYSTEM_STATE`, `RUNTIME`, `REFLECT` |
| `low` | `UNANALYZED` |

Severity lookup checks keys in four steps:

1. Exact normalized capability name in `capabilities` (for example, `MODIFY_SYSTEM_STATE/ENV`).
2. Exact normalized capability name in built-in defaults.
3. Parent prefix before `/` (for example, `MODIFY_SYSTEM_STATE`) in `capabilities`, then in built-in defaults.
4. `default_severity`.

Capabilities assigned `ignore` do not appear in the added, new-path, or removed tables and do not trigger a new-capabilities warning. The summary still reports how many findings were ignored.

### Example `.capslock-review.yaml`

```yaml
version: 1
default_severity: medium
capabilities:
  UNANALYZED: ignore
  REFLECT: high
  MODIFY_SYSTEM_STATE/ENV: high
  FILES: medium
```

## Set up GitHub Actions

### Responsibility split between workflow and action

`action.yml` and `.github/workflows/capslock-review.yml` split responsibilities cleanly:

- **Caller workflow (`.github/workflows/capslock-review.yml`)** owns triggers (`pull_request` on `**/go.mod` and `**/go.sum`), bot filtering (`dependabot[bot]` and `renovate[bot]`), `GITHUB_TOKEN` permissions, checking out the `base` and `head` commits, setting up Go, and installing `capslock`. Keeping `actions/checkout` in the workflow lets repositories configure custom fetch depths, private submodules, or sparse checkouts. When `post-comment` is `"false"`, the caller workflow can also compose `outputs.report-path` with output from other tools into one pull request comment.
- **Composite Action (`action.yml`)** checks out nothing itself. It validates the target directories, builds `capslock-review` from the action checkout when not already on `PATH`, runs `capslock` in both the base and head directories, passes `--base-go-mod` and `--head-go-mod` automatically when `go.mod` exists in both directories, runs `capslock-review`, posts or updates the pull request comment with `marocchino/sticky-pull-request-comment` (pinned to a commit SHA) unless `post-comment` is `"false"`, and optionally adds or removes pull request labels with `gh`.

### Workflow example

Copy `.github/workflows/capslock-review.yml` into your repository, remove the self-hosting `Checkout action repository` and `Build capslock-review` steps, and point the action step at `sunecosuri/capslock-review@v1`:

```yaml
name: Capslock Review

on:
  pull_request:
    types: [opened, synchronize, reopened]
    paths:
      - "**/go.mod"
      - "**/go.sum"

permissions:
  contents: read
  issues: write
  pull-requests: write

jobs:
  capslock-review:
    if: >-
      github.event.pull_request.user.login == 'dependabot[bot]' ||
      github.event.pull_request.user.login == 'renovate[bot]'
    runs-on: ubuntu-latest
    steps:
      - name: Checkout head revision
        uses: actions/checkout@v7
        with:
          fetch-depth: 2
          path: head

      - name: Create base worktree
        working-directory: head
        run: git worktree add --detach ../base HEAD^1

      - name: Set up Go
        uses: actions/setup-go@v7
        with:
          go-version-file: head/go.mod

      - name: Install capslock
        run: go install github.com/google/capslock/cmd/capslock@v0.3.4

      - name: Run capslock-review
        uses: sunecosuri/capslock-review@v1
        with:
          base-path: base
          head-path: head
          working-directory: .
          label-on-new-capabilities: "capslock-review"
```

Note on Go toolchain setup:

- In CI, run `actions/setup-go` with `go-version-file: head/go.mod` before installing `capslock` (`go install github.com/google/capslock/cmd/capslock@v0.3.4`). `capslock` must be built with a Go toolchain at least as new as the head revision's `go` directive, so avoid installing an older prebuilt or cached `capslock` binary.

Note on checkout refs:

- On `pull_request`, omitting `ref` checks out the PR merge commit (`refs/pull/<number>/merge`), so `HEAD^1` is the base branch at merge time and the diff excludes unrelated commits merged to the base branch after the PR opened. On `pull_request_target`, `actions/checkout` defaults to the base branch instead, so set `ref: refs/pull/${{ github.event.pull_request.number }}/merge` explicitly.
- Pull requests with merge conflicts have no `refs/pull/<number>/merge` ref, so `actions/checkout` fails until conflicts are resolved.

### Pull request labeling and permissions

Set `label-on-new-capabilities` to track the `verdict`, and optionally set `label-on-new-paths` to track `new_paths > 0`, on `pull_request` and `pull_request_target` events:

- `label-on-new-capabilities`: Added when `verdict` is `new_capabilities` and removed when `verdict` is `no_new_capabilities`.
- `label-on-new-paths`: Added when `new_paths > 0` and removed when `new_paths` is `0`. This lets repositories flag new call paths to existing capabilities independently of the two-value `verdict`.
- When either label does not exist in the repository yet, `action.yml` runs `gh label create` before applying it. Re-running on `synchronize` removes stale labels once findings are resolved.
- When either input is empty (the default), that label is skipped.

Label operations require `pull-requests: write` to add or remove labels on a pull request, and `issues: write` if the label does not exist in the repository yet and must be created with `gh label create`.

If `gh` fails to inspect, create, or update a label, the action fails the workflow job. This matches the sticky comment step (`marocchino/sticky-pull-request-comment`) and prevents a silent permission error from leaving a pull request unlabeled.

GitHub treats `dependabot[bot]` `pull_request` events as untrusted and downgrades `GITHUB_TOKEN` to read-only even when `pull-requests: write` and `issues: write` are set. For Dependabot pull requests, neither sticky comments nor PR label edits can run directly inside `pull_request`. For Renovate pull requests pushed to branches in the same repository, `pull-requests: write` and `issues: write` work directly. For Dependabot pull requests, either read `outputs.verdict` and upload `outputs.report-path` from `pull_request` to apply comments and labels in a `workflow_run` workflow, or review your repository's `pull_request_target` security policy before enabling write tokens.

### Monorepo usage

Set `working-directory` to the module directory relative to `base-path` and `head-path`. Set a distinct `comment-header` per module when multiple jobs comment on the same pull request:

```yaml
- name: Run capslock-review for services/api
  uses: sunecosuri/capslock-review@v1
  with:
    base-path: base
    head-path: head
    working-directory: services/api
    config: services/api/.capslock-review.yaml
    comment-header: capslock-review-api
```

When `config` is omitted, `action.yml` checks `<head-path>/<working-directory>/.capslock-review.yaml` first and `<head-path>/.capslock-review.yaml` second, then falls back to built-in defaults.

### Combine with other tools in one PR comment

Set `post-comment: "false"` when you want the caller workflow to merge the `capslock-review` report with output from another tool, such as `govulncheck`, into a single sticky pull request comment. Report generation, `report-path`, `evidence-path`, and `verdict` outputs, and `label-on-new-capabilities` label sync still run.

The action keeps `report-path` plain (without embedded evidence JSON) and generates the embedded report only for the sticky PR comment it posts itself. Callers that build combined comments can compose `report-path` cleanly and attach or inspect `evidence-path` separately.

```yaml
name: Dependency Security Review

on:
  pull_request:
    types: [opened, synchronize, reopened]
    paths:
      - "**/go.mod"
      - "**/go.sum"

permissions:
  contents: read
  issues: write
  pull-requests: write

jobs:
  dependency-review:
    if: >-
      github.event.pull_request.user.login == 'dependabot[bot]' ||
      github.event.pull_request.user.login == 'renovate[bot]'
    runs-on: ubuntu-latest
    steps:
      - name: Checkout head revision
        uses: actions/checkout@v7
        with:
          fetch-depth: 2
          path: head

      - name: Create base worktree
        working-directory: head
        run: git worktree add --detach ../base HEAD^1

      - name: Set up Go
        uses: actions/setup-go@v7
        with:
          go-version-file: head/go.mod

      - name: Install capslock
        run: go install github.com/google/capslock/cmd/capslock@v0.3.4

      - name: Run capslock-review
        id: capslock
        uses: sunecosuri/capslock-review@v1
        with:
          base-path: base
          head-path: head
          working-directory: .
          post-comment: "false"
          label-on-new-capabilities: "capslock-review"

      - name: Run govulncheck
        id: govulncheck
        working-directory: head
        run: |
          go install golang.org/x/vuln/cmd/govulncheck@latest
          export PATH="$(go env GOPATH)/bin:${PATH}"
          status=0
          govulncheck ./... > "${{ runner.temp }}/govulncheck.txt" 2>&1 || status=$?
          printf 'exit-code=%s\n' "$status" >> "$GITHUB_OUTPUT"

      - name: Combine reports
        env:
          CAPSLOCK_REPORT: ${{ steps.capslock.outputs.report-path }}
          GOVULNCHECK_REPORT: ${{ runner.temp }}/govulncheck.txt
          GOVULNCHECK_EXIT: ${{ steps.govulncheck.outputs.exit-code }}
        run: |
          {
            cat "$CAPSLOCK_REPORT"
            printf '\n---\n\n## govulncheck (exit code %s)\n\n```text\n' "$GOVULNCHECK_EXIT"
            cat "$GOVULNCHECK_REPORT"
            printf '\n```\n'
          } > "${{ runner.temp }}/combined-report.md"

      - name: Post combined PR comment
        if: github.event_name == 'pull_request' || github.event_name == 'pull_request_target'
        uses: marocchino/sticky-pull-request-comment@5770ad5eb8f42dd2c4f34da00c94c5381e49af88 # v3.0.5
        with:
          GITHUB_TOKEN: ${{ github.token }}
          header: dependency-security-review
          path: ${{ runner.temp }}/combined-report.md

      - name: Fail if govulncheck reported vulnerabilities
        if: steps.govulncheck.outputs.exit-code != '0'
        run: exit "${{ steps.govulncheck.outputs.exit-code }}"
```

### Action inputs and outputs

| Input | Required | Default | Description |
| :--- | :--- | :--- | :--- |
| `base-path` | No | `base` | Path to the checked-out base revision. |
| `head-path` | No | `head` | Path to the checked-out head revision. |
| `working-directory` | No | `.` | Go module directory relative to `base-path` and `head-path`. |
| `config` | No | `""` | Path to `.capslock-review.yaml` (absolute, or relative to `head-path` or working directory). |
| `packages` | No | `./...` | Package pattern passed to `capslock -packages`. |
| `post-comment` | No | `"true"` | Post or update the sticky pull request comment with the generated report (including collapsed evidence JSON). Set to `"false"` to skip generating the embedded comment and skip the sticky comment step. Report generation, `report-path`, `evidence-path`, `verdict` outputs, and label sync still run. |
| `comment-header` | No | `capslock-review` | Sticky comment identifier passed to `marocchino/sticky-pull-request-comment`. |
| `label-on-new-capabilities` | No | `""` | Pull request label added when `verdict` is `new_capabilities` and removed when `verdict` is `no_new_capabilities`. Leave empty to disable labeling. |
| `label-on-new-paths` | No | `""` | Pull request label added when `new_paths > 0` and removed when `new_paths` is `0`. Leave empty to disable labeling. |
| `github-token` | No | `${{ github.token }}` | Token passed to `marocchino/sticky-pull-request-comment` and `gh` for PR label updates. |

| Output | Description |
| :--- | :--- |
| `report-path` | Path to the generated plain Markdown report file (without embedded evidence JSON). |
| `evidence-path` | Path to the generated machine-readable evidence JSON file. |
| `verdict` | Analysis verdict (`new_capabilities` or `no_new_capabilities`). |
| `new-paths` | Count of non-ignored new paths to existing capability grants. |

## PR comment preview

The example below was generated directly from the repository fixtures with:

```bash
go run ./cmd/capslock-review --base testdata/base.json --head testdata/head.json
```

````markdown
## ⚠️ New capabilities detected

Detected **3** new capability grant(s) (2 high, 1 medium, 0 low).

### Module changes

- `example.com/extdep`: `v1.0.0` -> `v1.1.0`

### Added capabilities

| Severity | Capability | Package | Relation | Via |
| :--- | :--- | :--- | :--- | :--- |
| 🔴 **HIGH** | **`EXEC`** | `example.com/sampleapp` | transitive | `example.com/extdep` |
| 🔴 **HIGH** | **`UNSAFE_POINTER`** | `example.com/sampleapp` | transitive | `example.com/extdep` |
| 🟡 MEDIUM | `MODIFY_SYSTEM_STATE/ENV` | `example.com/sampleapp` | transitive | `example.com/extdep` |

### Call path details

<details>
<summary><code>example.com/sampleapp</code> — <code>EXEC</code> (HIGH, 1 call path(s))</summary>

1. `example.com/sampleapp.main` -> `example.com/extdep.RunCmd` (`main.go:25:22`) -> `os/exec.Command` (`dep.go:15:21`)

</details>

<details>
<summary><code>example.com/sampleapp</code> — <code>UNSAFE_POINTER</code> (HIGH, 1 call path(s))</summary>

1. `example.com/sampleapp.main` -> `example.com/extdep.DerefByte` (`main.go:27:22`)

</details>

<details>
<summary><code>example.com/sampleapp</code> — <code>MODIFY_SYSTEM_STATE/ENV</code> (MEDIUM, 1 call path(s))</summary>

1. `example.com/sampleapp.main` -> `example.com/extdep.RunCmd` (`main.go:25:22`) -> `os.Setenv` (`dep.go:14:15`)

</details>
````
