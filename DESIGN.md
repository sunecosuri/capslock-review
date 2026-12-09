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
│   ├── gomod/
│   │   └── gomod.go         # go.mod replace directive parser (golang.org/x/mod/modfile)
│   └── review/
│       ├── analyze.go       # Package x capability diffing, new-path diffing, replace diffing, scoring
│       ├── evidence.go      # Version-1 machine-readable evidence JSON renderer
│       ├── markdown.go      # Markdown rendering, evidence embedding, safe truncation
│       ├── typearg.go       # Strict fail-closed type-argument-spelling path classifier
│       ├── types.go         # Report, Diff, ModuleReplace, Severity, and Verdict domain types
│       └── verdict.go       # Machine-readable verdict JSON encoding
├── testdata/
│   ├── base.json            # Real capslock v0.3.4 output (FILES, NETWORK, UNANALYZED)
│   ├── head.json            # Real output adding EXEC, MODIFY_SYSTEM_STATE/ENV, UNSAFE_POINTER
│   ├── reduced.json         # Real output with NETWORK and UNANALYZED removed
│   └── pure.json            # Real output for a pure module with zero capabilities
├── .github/
│   ├── dependabot.yml       # Weekly github-actions dependency updates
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
- `Report`: final evaluation output containing `Verdict`, `Added []CapabilityChange`, `NewPaths []CapabilityChange`, `TypeArgOnlyPaths []CapabilityChange`, `Removed []CapabilityChange`, `IgnoredAdded int`, `IgnoredNewPaths int`, `IgnoredRemoved int`, `ModuleDiffs []ModuleDiff`, `ModuleReplaces []ModuleReplaceDiff`, and `CountsBySeverity map[Severity]int`.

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

1. **CLI boundary (`cmd/capslock-review`)**: Parse `--base`, `--head`, `--base-go-mod`, `--head-go-mod`, `--config`, `--output`, `--verdict-output`, `--evidence-output`, and `--embed-evidence`. Require `--base` and `--head` file paths, and require `--base-go-mod` and `--head-go-mod` to be paired if either is set (exit `2` otherwise).
2. **Load configuration (`internal/config`)**: Decode YAML with `gopkg.in/yaml.v3` using strict field checking (`KnownFields(true)`). Validate `version`, `default_severity`, and every override value, and normalize capability keys.
3. **Parse snapshots and `go.mod` files (`internal/capslock`, `internal/gomod`)**: Read `--base` and `--head` JSON files into `Snapshot` values. Normalize `capabilityName` (falling back to `strings.TrimPrefix(capability, "CAPABILITY_")`), aggregate function-level entries by `(packageDir, capability)`, and extract `ViaPackages`, `Functions`, and `Modules`. When `--base-go-mod` and `--head-go-mod` are set, parse `replace` directives via `golang.org/x/mod/modfile`.
4. **Analyze diff and risk (`internal/review`)**:
   - Compute `Added` (`head` minus `base`) and `Removed` (`base` minus `head`) grants, plus `NewFunctions` and longest-prefix module association (`ModulePath`, `ModuleBaseVersion`, `ModuleHeadVersion`).
   - For keys present in both `base` and `head`, detect new `ViaPackages` and new `CallPaths` compared via line-number-independent `capslock.CallPathSignature` (`depPath` + step `package` and `name`), keeping `NewFunctions` and `BecameDirect` (`!base.Direct && head.Direct`) as auxiliary metadata in `NewPaths`. `splitTypeArgOnlyPaths` moves a head-only call path to `TypeArgOnlyPaths` only when it pairs uniquely with a base-only call path under the strict fail-closed type-argument-spelling rules in `internal/review/typearg.go`, scoping `TypeArgOnlyPaths[].NewFunctions` to functions from the demoted paths.
   - Apply effective severities. Exclude `ignore` entries from `Added`, `NewPaths`, and `Removed` while counting them in `IgnoredAdded`, `IgnoredNewPaths`, and `IgnoredRemoved`.
   - Keep `NewPaths` severity counts separate from `CountsBySeverity` (which tracks `Added` grants only). Set `VerdictSafe` when `len(Added) == 0` (even when `len(NewPaths) > 0`), and `VerdictReviewRequired` otherwise.
   - Sort `Added`, `NewPaths`, and `Removed` by severity descending, capability ascending, and `packageDir` ascending.
   - Compute `ModuleDiffs` (added, removed, and version-updated modules) and `ModuleReplaces` (added, removed, and changed `go.mod` `replace` directives).
5. **Render Markdown and truncate (`internal/review`)**:
   - Render the summary header (`✅ No new capabilities` or `⚠️ New capabilities detected`), omitting LGTM wording and explicitly recommending review when `VerdictSafe` has `len(NewPaths) > 0`.
   - Render `Module changes` (when `ModuleDiffs` or `ModuleReplaces` is non-empty), `Added capabilities`, `New paths to existing capabilities`, `Paths differing only in type argument spelling`, and `Removed capabilities` tables.
   - Render call paths for both `Added` and `NewPaths` inside collapsible `<details>` blocks.
   - Enforce a character budget of `64,000` runes (safe margin under GitHub's `65,536`-character PR comment limit) using structural section assembly so table rows, UTF-8 runes, and `<details>` tags are never cut mid-construct. Append an explicit truncation notice when content is omitted.
   - When `--embed-evidence` is enabled, append a collapsed `<details><summary>Evidence (JSON)</summary>...</details>` block via `RenderMarkdownWithEvidence`, stepping down embedded call-path caps (`10`, `5`, `2`, `1`, `0`) across both `added` and `new_paths` or falling back to an omission notice if needed to stay within `64,000` runes.
6. **Emit output (`cmd/capslock-review`)**: Write the Markdown report to `--output` if set, or to stdout. If `--verdict-output` is set, write the JSON verdict summary (`{"verdict": ..., "added": ..., "removed": ..., "new_paths": ..., "type_arg_only_paths": ..., "ignored": ..., "high": ..., "medium": ..., "low": ...}`) to that path. If `--evidence-output` is set, write the version-1 evidence JSON pack to that path.

## Design decisions

### 1. Standard library `encoding/json` DTOs instead of `capslock/proto` + `protojson`

Importing `github.com/google/capslock/proto` and `google.golang.org/protobuf` would pull `capslock` and its protobuf/tooling graph into `go.mod` solely to read one JSON file. In addition, `protojson.Unmarshal` rejects unknown fields by default and rejects unknown enum values if a newer `capslock` binary introduces a new `Capability` or `CapabilityType` enum value.

Using minimal `encoding/json` DTOs in `internal/capslock` with `flexInt64` (accepting string-encoded and numeric `int64`), string-typed enum fields, and unknown-field tolerance keeps `go.mod` restricted to the Go standard library, `gopkg.in/yaml.v3`, and `golang.org/x/mod` (with zero transitive dependencies). It also insulates `capslock-review` from `capslock`'s pre-1.0 schema additions.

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

### 9. New call paths to existing capability grants (`#1`)

Packages near the top of the import graph (such as `cmd/*`) often hold `EXEC`, `NETWORK`, or `FILES` in the base snapshot already. When an updated dependency introduces a new call path into one of those capabilities, package-level `(packageDir, capability)` set difference alone misses the change.

- **Line-number-independent signature**: `capslock.CallPathSignature` keys each path by `depPath` plus every step's `package` and `name`, excluding `site` (`filename`, `line`, `column`). Routine line shifts in unchanged call chains (such as `testdata/base.json` -> `testdata/head.json`) do not fire false positives.
- **Strict fail-closed type argument spelling classification**: `capslock` (through `golang.org/x/tools/go/ssa`) names a generic instance after the type arguments of whichever caller created it first, and instances are created concurrently, so the same instantiation can be spelled with a type alias (`os.DirEntry`) or its target (`io/fs.DirEntry`) across runs on identical code. `CallPathSignature` keeps the exact spelling. Rather than matching against all base paths with naive bracket stripping (which would hide pure additions such as adding `(*Store[Remote]).Save` while `(*Store[Local]).Save` remains), `internal/review/typearg.go` pairs only `headOnly` and `baseOnly` paths in unique 1-to-1 stripped-signature groups and parses every type argument list with a lexical Go type parser. A path is demoted to `Report.TypeArgOnlyPaths` (counted as `type_arg_only_paths`, outside `new_paths` and `label-on-new-paths`, with `NewFunctions` scoped to the demoted paths) only when step structure, `DepPath` consistency, type-argument arity and structural skeleton, trailing leaf identifiers (or `byte`/`uint8`, `rune`/`int32`), package boundary (both stdlib, or both present in base `PackageInfo` and belonging to the same non-new base module in `ModuleInfo`), single unordered package-pair consistency, and non-empty `Site.Filename` equality all hold. Any mismatch, ambiguity, or parse error fails closed into `Report.NewPaths`.
- **Preserved two-value verdict and separated counts**: `Analyze` reports existing grants with new `ViaPackages` or new `CallPaths` in `Report.NewPaths` (with `NewFunctions` and `BecameDirect` as auxiliary context), applies `SeverityResolver` including `ignore`, and keeps `CountsBySeverity` dedicated to `Added` grants. `Verdict` stays binary (`no_new_capabilities` / `new_capabilities`) for backward compatibility, while the Markdown summary omits LGTM wording when `len(NewPaths) > 0` and recommends review. `action.yml` exposes opt-in `label-on-new-paths` for repositories that want a dedicated PR label when `new_paths > 0`.
- **Additive JSON keys without `"verdict"`**: `action.yml` extracts `verdict` with a greedy `sed` pattern (`.*"verdict"...`), so additive keys in `--verdict-output` must never contain `"verdict"` as a substring; `new_paths` and `type_arg_only_paths` satisfy this constraint. Evidence schema `version: 1` adds `counts.new_paths`, `counts.ignored_new_paths`, `counts.type_arg_only_paths`, `new_paths[]`, and `type_arg_only_paths[]` additively and degrades `new_paths[]` call paths alongside `added[]` when embedding comments.

### 10. Using `golang.org/x/mod/modfile` for `go.mod` `replace` diffing (`#2`)

`capslock` JSON `moduleInfo` only reports `path` and `version`, so `replace` directives that keep a module's path and version unchanged (such as `replace example.com/dep => ./local`) were invisible in `Module changes`.

- **Parser choice**: `internal/gomod` uses `golang.org/x/mod/modfile` (`modfile.Parse`) instead of a custom `replace`-only parser. Verification with `golang.org/x/mod@v0.43.0` confirmed it brings zero transitive dependencies into `go.mod` and `go.sum`, while handling single-line and block `replace` directives, comments, quoted strings, and strict syntax validation using Go's canonical module-file parser.
- **Paired optional CLI flags and additive schemas**: `--base-go-mod` and `--head-go-mod` are optional, but providing only one exits with code `2` so partial diffs never silently look empty. `action.yml` passes both flags automatically when `go.mod` exists in both target directories without adding new action inputs. `Module changes` renders `replace` diffs even when `ModuleDiffs` is empty, and `evidence.go` adds a top-level `module_replaces` array so existing `modules[].change` enum consumers (`added`, `removed`, `updated`) remain unbroken.

### 11. Merge-ref worktree diffing, SHA pinning, and Go toolchain pairing (`#3`, `#4`, `#5`)

- **Merge commit vs `HEAD^1`**: Checking out `pull_request.base.sha` vs `pull_request.head.sha` mixes unrelated base-branch commits into long-lived PR diffs. Workflows check out the default PR merge ref (`refs/pull/<number>/merge`) with `fetch-depth: 2` as `head` and create `base` via `git worktree add --detach ../base HEAD^1` (`pull_request_target` requires specifying the merge ref explicitly, and merge conflicts prevent checkout until resolved).
- **SHA pinning**: `action.yml` and the combined-comment README example pin `marocchino/sticky-pull-request-comment` to commit SHA `5770ad5eb8f42dd2c4f34da00c94c5381e49af88` (`v3.0.5`) so `pull-requests: write` tokens cannot run an unpinned moving tag; `.github/dependabot.yml` keeps GitHub Actions pins updated weekly.
- **Toolchain requirement**: `capslock` must be compiled with a Go toolchain at least as new as the target module's `go` directive, so CI workflows set up Go from `head/go.mod` before running `go install` for `capslock`.
