# capslock-review design

`capslock-review` compares Google `capslock` JSON capability reports between a base revision and a head revision, evaluates capability risk against `.capslock-review.yaml`, and writes a Markdown review report for pull request comments.

## Directory layout

```text
capslock-review/
├── cmd/
│   └── capslock-review/
│       └── main.go          # CLI flag parsing, exit codes, stdout/file output
├── internal/
│   ├── capslock/
│   │   ├── parse.go         # Tolerant JSON parser for capslock -output=json
│   │   └── types.go         # Wire DTOs and normalized Snapshot domain types
│   ├── config/
│   │   └── config.go        # .capslock-review.yaml loader, defaults, validation
│   └── review/
│       ├── analyze.go       # Package x capability diffing and risk scoring
│       ├── evidence.go      # Version-1 machine-readable evidence JSON renderer
│       ├── markdown.go      # Markdown rendering, evidence embedding, safe truncation
│       ├── types.go         # Report, Diff, Severity, and Verdict domain types
│       └── verdict.go       # Machine-readable verdict JSON encoding
├── testdata/
│   ├── base.json            # Real capslock v0.3.4 output (FILES, NETWORK, UNANALYZED)
│   ├── head.json            # Real output adding EXEC, MODIFY_SYSTEM_STATE/ENV, UNSAFE_POINTER
│   ├── reduced.json         # Real output with NETWORK and UNANALYZED removed
│   └── pure.json            # Real output for a pure module with zero capabilities
├── .github/
│   └── workflows/
│       └── capslock-review.yml
├── action.yml
├── DESIGN.md
├── README.md
├── go.mod
└── go.sum
```

All application packages live under `internal/` so external callers cannot depend on internal representations, and `cmd/capslock-review` stays a thin boundary shell with no business logic.

## Capslock CLI and JSON schema findings

Inspection of `github.com/google/capslock` (`v0.3.4`, checked via `capslock -h`, `capslock -version`, `proto/capability.proto`, `analyzer/scan.go`, and real runs in `/tmp`) established these facts:

1. **CLI invocation**: `capslock -packages=./... -output=json` defaults `-granularity` to `function`, emitting one `CapabilityInfo` entry per `(function, capability)` pair. Passing `-granularity=package` collapses entries to one per `(package, capability)` pair. Both modes emit the same `CapabilityInfoList` JSON root object.
2. **Serialization format**: `analyzer/scan.go` marshals `proto.CapabilityInfoList` using `google.golang.org/protobuf/encoding/protojson` with `Multiline: true`. JSON field names are `lowerCamelCase` (`capabilityInfo`, `moduleInfo`, `packageInfo`), and empty slices are omitted (for example, `testdata/pure.json` contains only `packageInfo`).
3. **Wire schema fields used**:
   - `capabilityInfo[]`: `packageName` (short Go package name), `packageDir` (full package import path, despite the field name), `capabilityName` (string without `CAPABILITY_` prefix, such as `"EXEC"` or `"MODIFY_SYSTEM_STATE/ENV"`), `capability` (legacy proto2 enum such as `"CAPABILITY_EXEC"`), `capabilityType` (`"CAPABILITY_TYPE_DIRECT"` or `"CAPABILITY_TYPE_TRANSITIVE"`), `depPath` (space-separated call chain), and `path[]` (`name`, `package`, and optional `site` with `filename`, `line`, `column`).
   - `moduleInfo[]`: `path` and `version` for versioned external modules loaded during analysis.
   - `packageInfo[]`: `path` and optional `ignoredFiles`.
4. **`int64` as JSON strings**: `protojson` encodes proto `int64` fields (`site.line` and `site.column`) as quoted JSON strings (for example, `"line": "20"`, `"column": "30"`).
5. **Capability naming and pre-1.0 instability**: `docs/capabilities.md` notes that capability names and mappings are not stable until `capslock` 1.0. Newer `capslock` releases use `capabilityName` with hierarchical names such as `MODIFY_SYSTEM_STATE/ENV`, while truncating the sub-capability on the legacy `capability` enum field (`CAPABILITY_MODIFY_SYSTEM_STATE`).

## Data model

Boundary parsing converts wire JSON into normalized domain types once at the edge (`internal/capslock`), and downstream logic operates exclusively on domain types.

### Wire DTOs (`internal/capslock`)

- `wireReport`: holds `CapabilityInfo []wireCapabilityInfo`, `ModuleInfo []wireModuleInfo`, and `PackageInfo []wirePackageInfo`.
- `flexInt64`: custom unmarshaler implementing `json.Unmarshaler` that accepts both quoted strings (`"20"`) from `protojson` and bare JSON numbers (`20`).

### Domain types (`internal/capslock` and `internal/review`)

- `CapabilityName` (`string`): normalized capability identifier without the `CAPABILITY_` prefix (for example, `EXEC`, `FILES`, `NETWORK`, `MODIFY_SYSTEM_STATE/ENV`).
- `GrantKey`: comparable key `{PackageDir string, Capability CapabilityName}` representing one package-capability pair.
- `Grant`: aggregated capability record for a `GrantKey`, containing `PackageName`, `Direct bool`, `Transitive bool`, sorted `ViaPackages []string` (non-stdlib external packages appearing in `path`), sorted `Functions []string` (distinct package-local function names from `path`, falling back to first step names), and `CallPaths []CallPath` (retaining `DepPath` and `Steps` from function-granularity entries).
- `Snapshot`: normalized output of one `capslock` run, containing `Grants map[GrantKey]Grant`, `Modules map[string]string` (`module path -> version`), and `Packages []string`.
- `Severity` (`uint8` enum): ordered levels `SeverityIgnore` (`0`), `SeverityLow` (`1`), `SeverityMedium` (`2`), `SeverityHigh` (`3`).
- `Verdict` (`uint8` enum): `VerdictSafe` (zero non-ignored capabilities added) or `VerdictReviewRequired` (one or more non-ignored capabilities added).
- `Report`: final evaluation output containing `Verdict`, `Added []CapabilityChange`, `Removed []CapabilityChange`, `IgnoredAdded int`, `IgnoredRemoved int`, `ModuleDiffs []ModuleDiff`, and `CountsBySeverity map[Severity]int`.

## YAML configuration schema

The optional config file defaults to `.capslock-review.yaml` in the current working directory when `--config` is omitted. If the default file does not exist, built-in defaults apply. If `--config` is passed explicitly and the file does not exist, the CLI returns an error.

```yaml
# Optional schema version (default: 1)
version: 1

# Severity applied to capabilities not listed below or in built-in defaults.
# Allowed values: high, medium, low, ignore (default: medium)
default_severity: medium

# Per-capability severity overrides.
# Keys accept short names (EXEC, MODIFY_SYSTEM_STATE/ENV) or CAPABILITY_* names.
capabilities:
  UNANALYZED: ignore
  REFLECT: high
  MODIFY_SYSTEM_STATE/ENV: high
  FILES: medium
```

### Built-in default severities

| Severity | Capabilities |
| :--- | :--- |
| `high` | `ARBITRARY_EXECUTION`, `EXEC`, `UNSAFE_POINTER`, `CGO`, `SYSTEM_CALLS`, `NETWORK`, `FILES` |
| `medium` | `OPERATING_SYSTEM`, `MODIFY_SYSTEM_STATE` (and sub-capabilities unless overridden), `READ_SYSTEM_STATE`, `RUNTIME`, `REFLECT` |
| `low` | `UNANALYZED` |

Severity resolution checks an exact normalized capability name first (such as `MODIFY_SYSTEM_STATE/ENV`), then the parent prefix before `/` (such as `MODIFY_SYSTEM_STATE`), and finally `default_severity`.

## Processing flow

1. **CLI boundary (`cmd/capslock-review`)**: Parse `--base`, `--head`, `--config`, `--output`, `--verdict-output`, `--evidence-output`, and `--embed-evidence`. Require `--base` and `--head` file paths.
2. **Load configuration (`internal/config`)**: Decode YAML with `gopkg.in/yaml.v3` using strict field checking (`KnownFields(true)`). Validate `version`, `default_severity`, and every override value, and normalize capability keys.
3. **Parse snapshots (`internal/capslock`)**: Read `--base` and `--head` JSON files into `Snapshot` values. Normalize `capabilityName` (falling back to `strings.TrimPrefix(capability, "CAPABILITY_")`), aggregate function-level entries by `(packageDir, capability)`, and extract `ViaPackages`, `Functions`, and `Modules`.
4. **Analyze diff and risk (`internal/review`)**:
   - Compute `Added` (`head` minus `base`) and `Removed` (`base` minus `head`) grants, plus `NewFunctions` and longest-prefix module association (`ModulePath`, `ModuleBaseVersion`, `ModuleHeadVersion`).
   - Apply effective severities. Exclude `ignore` entries from `Added` and `Removed` while counting them in `IgnoredAdded` and `IgnoredRemoved`.
   - Set `VerdictSafe` when `len(Added) == 0` (no change or removals only), and `VerdictReviewRequired` otherwise.
   - Sort changes by severity descending, capability ascending, and `packageDir` ascending.
   - Compute `ModuleDiffs` (added, removed, and version-updated modules).
5. **Render Markdown and truncate (`internal/review`)**:
   - Render the summary header (`✅ No new capabilities` or `⚠️ New capabilities detected`), counts, and module version changes.
   - Render the added and removed capability tables.
   - Render call paths inside collapsible `<details>` blocks.
   - Enforce a character budget of `64,000` runes (safe margin under GitHub's `65,536`-character PR comment limit) using structural section assembly so table rows, UTF-8 runes, and `<details>` tags are never cut mid-construct. Append an explicit truncation notice when content is omitted.
   - When `--embed-evidence` is enabled, append a collapsed `<details><summary>Evidence (JSON)</summary>...</details>` block via `RenderMarkdownWithEvidence`, stepping down embedded call-path caps (`10`, `5`, `2`, `1`, `0`) or falling back to an omission notice if needed to stay within `64,000` runes.
6. **Emit output (`cmd/capslock-review`)**: Write the Markdown report to `--output` if set, or to stdout. If `--verdict-output` is set, write the JSON verdict summary (`{"verdict": ..., "added": ..., "removed": ..., "ignored": ..., "high": ..., "medium": ..., "low": ...}`) to that path. If `--evidence-output` is set, write the version-1 evidence JSON pack to that path.

## Design decisions

### 1. Standard library `encoding/json` DTOs instead of `capslock/proto` + `protojson`

Importing `github.com/google/capslock/proto` and `google.golang.org/protobuf` would pull `capslock` and its protobuf/tooling graph into `go.mod` solely to read one JSON file. In addition, `protojson.Unmarshal` rejects unknown fields by default and rejects unknown enum values if a newer `capslock` binary introduces a new `Capability` or `CapabilityType` enum value.

Using minimal `encoding/json` DTOs in `internal/capslock` with `flexInt64` (accepting string-encoded and numeric `int64`), string-typed enum fields, and unknown-field tolerance keeps `go.mod` restricted to the Go standard library and `gopkg.in/yaml.v3`. It also insulates `capslock-review` from `capslock`'s pre-1.0 schema additions.

### 2. Normalize capability names at the boundary

`capslock` documents `capabilityName` as the successor to the `capability` enum, and sub-capabilities such as `MODIFY_SYSTEM_STATE/ENV` exist only in `capabilityName`. Meanwhile, older `capslock` versions only set `capability` (`CAPABILITY_*`), and users may write either form in `.capslock-review.yaml`.

Normalizing both JSON inputs and YAML override keys at parse time (`strings.TrimPrefix(strings.ToUpper(s), "CAPABILITY_")`, preferring `capabilityName` over `capability`) eliminates duplicate matching logic inside diffing and risk evaluation.

### 3. Aggregate by `(packageDir, capability)` while preserving call paths

Default `capslock -output=json` runs at function granularity and emits multiple entries for the same package and capability (for example, `testdata/base.json` emits two `NETWORK` entries for `example.com/sampleapp`, one from `fetchStatus` and one from `main`). Diffing at raw function level creates noisy alerts when callers refactor internal functions without adding new package permissions.

Aggregating into `GrantKey{PackageDir, Capability}` matches the `package × capability` review model, deduplicates noise, and retains the underlying `CallPaths` and `ViaPackages` for `<details>` inspection. Both `-granularity=function` and `-granularity=package` inputs produce consistent package-level diffs.

### 4. Default `UNANALYZED` to `low` rather than `high` or `ignore`

Real `capslock` runs on ordinary standard library code emit `CAPABILITY_UNANALYZED` on interface calls such as `(*http.Response).Body.Close()` (observed directly in `testdata/base.json` and `testdata/head.json`). Marking `UNANALYZED` as `high` would flood routine dependency updates with red alerts, while hardcoding `ignore` would hide newly introduced unanalyzed dynamic calls. Setting `UNANALYZED` to `low` by default surfaces new unanalyzed call sites below high-risk capabilities and lets repositories silence them with `UNANALYZED: ignore` in `.capslock-review.yaml`.

### 5. Structural truncation instead of byte slicing

Slicing a rendered Markdown string at 65,536 characters can split a multi-byte UTF-8 character, cut a Markdown table row in half, or leave an unclosed `<details>` tag that breaks GitHub comment rendering. Assembling the report in priority order (`Summary` -> `Added/Removed tables` -> `<details>` blocks) within a `64,000`-rune budget guarantees valid Markdown on every truncated output.

### 6. Emit `--verdict-output` JSON and keep GitHub label calls in `action.yml`

Adding a GitHub API client to the Go CLI would introduce authentication, retry, and REST/GraphQL client dependencies into a binary designed to read local files only. Instead, `--verdict-output` writes a small JSON summary (`verdict`, `added`, `removed`, `ignored`, `high`, `medium`, `low`) while keeping exit code `0` on successful report generation. `action.yml` reads `verdict` with standard POSIX tools (`tr` and `sed`) without assuming `jq`, exposes it as a step/action output, and syncs the optional `label-on-new-capabilities` label with `gh`. Label errors fail the job by default, matching the sticky comment step so permission misconfigurations cannot silently skip labeling.

### 7. Keep comment posting opt-out via `post-comment` and leave cooldowns and external scanners to the caller

Dependency update cooldowns (configured in Dependabot or Renovate) and complementary scanners such as `govulncheck` belong in the caller workflow rather than inside `action.yml` or `capslock-review`. Keeping `capslock-review` focused on capability diffing, verdict generation, and report rendering avoids coupling its installation steps, inputs, and failure semantics to unrelated tools.

Comment posting in `action.yml` is opt-out (`post-comment: "true"` by default) rather than removed altogether. Single-tool workflows keep the zero-config default that posts and updates the sticky PR comment automatically, while workflows combining multiple checks into one comment can set `post-comment: "false"` and compose `outputs.report-path` caller-side. Keeping the `Sync PR label` step independent of `post-comment` ensures automated label updates continue to work when the caller manages comments itself.

### 8. Evidence pack and collapsed comment embedding

Human reviewers often cannot tell from a capability table alone whether a new capability is plausible for a package. `internal/review/evidence.go` produces a versioned (`version: 1`) JSON evidence pack for AI-assisted review without altering existing verdict semantics or Markdown tables:

- **Function-level evidence retention**: `internal/capslock` aggregates entries at `(packageDir, capability)` granularity, so `Grant.Functions` retains distinct sorted `CallStep.Name` values where `step.Package == PackageDir` (falling back to each call path's first step name when none match). `review.Analyze` computes `NewFunctions` as the sorted set difference between head and base functions for that key.
- **Longest-prefix module association**: `capslock`'s `moduleInfo` lists external modules and versions, omitting the main module. `review.Analyze` matches each grant's `PackageDir` against the union of base and head module maps by exact equality or `<module>/` prefix, picking the longest matching module path so nested sub-modules resolve accurately and main-module packages serialize `"module": null`.
- **Call-path capping with totals**: `RenderEvidenceJSON` caps each added grant at `MaxEvidenceCallPathsPerGrant` (`10`) call paths to keep standalone evidence files bounded while recording `call_path_count` (total before capping) and `call_paths_truncated` (`true` when capped).
- **Staged degradation for comment embedding**: `RenderMarkdownWithEvidence` treats the human-readable Markdown body as primary within `MaxCommentRunes` (`64,000`). It first tries appending the evidence block at cap `10`, then retries caps `5`, `2`, `1`, and `0`. If even cap `0` exceeds `MaxCommentRunes`, it renders the plain body within a reduced budget and appends a complete `<details>` block containing an omission note directing callers to `--evidence-output`, guaranteeing valid UTF-8, intact code fences, and balanced `<details>` tags.
- **Action output split**: `action.yml` always runs `capslock-review` without `--embed-evidence` to produce `outputs.report-path` (plain Markdown) and `outputs.evidence-path` (`evidence.json`). Only when `post-comment` is enabled does it run a second pass with `--embed-evidence` to write a separate `comment-path` file for `marocchino/sticky-pull-request-comment`. Callers composing combined comments with `post-comment: "false"` keep a small plain `report-path` and can inspect `evidence-path` separately.
