# AGENTS.md

This file provides guidance to AI agents like claude-code, codex, and others, when working with this repository.

## Project

`capy` is an MCP server and Claude Code plugin written in Go. It solves context window flooding by keeping raw tool outputs in sandboxed subprocesses and indexing them into SQLite FTS5 with BM25 ranking. It also provides persistent, queryable knowledge across sessions via an encrypted SQLite database.

Originally a Go port of [context-mode](https://github.com/mksglu/context-mode) (TypeScript), capy has evolved independently with its own feature set: mandatory encryption at rest, three source kinds with distinct lifecycle policies, session transcript indexing, multi-platform hook routing, and a tiered retention system.

## Architecture

See [docs/architecture.md](docs/architecture.md) for the full architecture document.

### Key Packages

```
cmd/capy/           CLI entry points (cobra commands)
internal/
  adapter/          Platform adapter interface (HookAdapter) + Claude Code and Codex implementations
  config/           TOML config loading with 3-level precedence, project root detection, DB path resolution
  executor/         Polyglot code executor (11 languages), process group isolation, output truncation
  execution/        Shared MCP/CLI admission, Linux/Darwin per-run supervisors, owner scheduling and bounded responses
  giturl/           Git platform URL detection (GitHub/GitLab/Bitbucket/Gitea)
  hook/             Hook event dispatch: PreToolUse routing, guidance, security, subagent injection
  platform/         Setup command (writes hooks/MCP config), doctor diagnostics, routing instructions
  retrieval/        Corpus-agnostic FTS5 retrieval core: RRF two-layer fusion, rerank, entity boosting, query sanitization — shared by store (knowledge) and vault (session chunks) via the Corpus interface (ADR-028)
  runstore/         Separate encrypted owner-local run capture/projection, lazy FTS, leases, quota and read-only diagnostics
  sanitize/         Secret stripping (regex-based redaction of API keys, tokens, credentials)
  security/         Settings parsing, glob matching, command splitting, shell-escape detection
  server/           MCP server, 12 tool handlers, stats tracking, lifecycle guard, intent search, cross-corpus vault federation
  sqliteutil/       Shared SQLite open/recovery: canary query, corruption classification, backup
  store/            SQLite FTS5 knowledge base: schema, indexing, search, cleanup, encryption, migration
  vault/            Session vault: verbatim archival, FTS5 search (per-line + chunk), discovery, import, cross-machine merge; sole session store (ADR-027)
  vault/tui/        Interactive TUI for vault browsing, search, and session viewing (bubbletea)
  version/          Build-time version injection via ldflags
```

### Critical Invariants

- **Captured commands use run storage.** MCP execute/file/batch and CLI execute share `internal/execution`; new output never becomes knowledge sources. Runs live at `<selected-owner>/.capy/runs/runs.db`, even when worktrees share a knowledge DB. Capture admission precedes spawn; mid-run capture failure drains without killing execution. Default text/search use persisted sanitized projection; raw reads require explicit unsanitized base64. Jobs remain owner-bound; logs survive restart subject to TTL/quota. See [operator workflow](docs/reference/runs.md).
- **Cleanup evidence is scoped and durable.** Run schema 10, public envelopes 2 and private helper protocol 2 carry `executor.CleanupEvidence`. Linux completes as `linux_descendants_v1` / `retired`; macOS 26–27/arm64/CGO completes as `darwin_process_group_observation_v1` / `observed`. Darwin observations allow racing survivors and normal reuse; they never prove host quiescence. Missing durable proof remains pending and quarantined even when local cleanup succeeds. Scope/state and `runs.last_phase` have no SQL defaults; admission writes admitted/queued phases and migration copies legacy unknown. Configured execution automatically migrates supported schema 8→9→10/9→10 before admission; explicit offline `capy runs upgrade` uses the same exclusive authenticated stages without execution or maintenance. Both preserve quarantine, so a refused execute may already have migrated. Busy/failed migration refuses before admission/spawn. Ordinary configured attachment still reconciles/maintains afterward; only dedicated offline administration excludes that work. Readers/helpers/doctor/stats never migrate. Offline upgrade alone can commit configured retained-quota growth before migration; TTL/per-run changes and decreases fail, and later failure reports any retained increase. Both platforms verify acquired lease continuity through the shared offset exchange; Linux also checks fdinfo. See [scoped contract](docs/feat/done/macos-captured-execution/contracts.md).
- **Run diagnostics do not perform recovery.** `runstore.Inspect`/`InspectRuns` share read-only snapshots, never initialize storage/locks, claim owners, reconcile, maintain or change policy. Active WAL inspection takes a shared lifecycle lease; a closed no-WAL store requires a fresh nonblocking exclusive lease, WAL absence recheck and no nonempty rollback journal before an immutable read. The inspection-only SQLite VFS refuses file creation/deletion and uses read-only SHM. A bounded blocker inventory is separate from recent runs; legacy schema-8/9 cursors bind registry markers/cutoff without inventing an audit epoch. Schema-10 incident/receipt membership binds a recovery epoch; current run observations remain per-page. Reconciliation publishes bounded deduplicated incidents, quarantine markers and their accounted debit atomically with that epoch; unchanged observations do not advance it, and exhaustion refuses mutation. Live quarantine does not depend on incident quota/index recount; exhausted epochs refuse admission across owners. Configured queries may recover retained bytes through a read-only attachment after attribution failure, with no maintenance or ownership claim; helpers never use it. Legacy causal identity/time stays explicitly unknown. Programs/output/stored errors stay private. Unfinished metadata is not proof of live work or healthy admission. Byte totals are counted once at owner completion, including yielded runs and batch children; response-time samples and later reads must not count again.
- **Run recovery is explicit offline administration.** `capy runs recover` plans without mutation; `--apply` requires the complete reviewed token, `--confirm-stopped`, operator-established `groups_stopped`/`host_restarted` and a bounded sanitized reason. Both default to five minutes and accept positive `--timeout`; inspection stays bounded to two seconds. Use an ordinary terminal outside captured execution after stopping all store users and originating execution groups. Exclusive permanent leases are not quiescence proof; unknown cleanup stays blocked. Authenticate and bind the physical owner/DB/locks plus full evidence; changed targets/evidence need fresh review, and structural inconsistencies require separate repair. Apply atomically funds receipts/dispositions and derives quarantine changes without retention, execution replay or PID signalling. Lost responses use `inspect --plan` or `--receipt-id`; missing audit is not proof of nonapplication. Exact retained-plan/attestation retries preserve receipt/clocks and report later blockers. MCP/doctor/stats never apply. Restart affected services to clear local refusal/query-only state, then verify a fresh harmless captured command. See [operator procedure](docs/reference/runs.md#recover-a-blocked-store).
- **Administrative closure never rewrites execution truth.** Validate dispositions against exact historical identity, cleanup/terminal fields and the immutable result snapshot/digest. Use operational closure only for admission/reconciliation/query-availability/retention consumers; never substitute it for accepted execution cleanup. Disposed `runs.result` stays byte-immutable; fresh indexing workers use their current lease/claim and separate `run_search_state`. Preserve sanitizer tails and execution-based EOF; `recovery.capture_closed` plus `end_of_available` ends polling. Mixed batches retain original child proof and get separate administrative closure/expiry; a missing uncertain child requires exact durable `payload_state=evicted` evidence. Unresolved run incidents protect retained evidence; disposition TTL starts at resolution using admission TTL, unrelated expiry stays fixed, and later quota may evict output sooner. Audit remains independently charged and dependency-pinned, with bounded pruning deleting receipt identity last. Recovery/upgrade never evicts history to fund itself. Keep attached binaries disposition-aware; schema 10 alone does not certify intermediate-build compatibility.
- **Run rotation is explicit discard in v1.** `capy encrypt` rotates knowledge only and warns before/after rotation. Stop all owners and old execution groups, update the selected credential, then explicitly `capy runs reset --discard` per affected owner; no run-rekey or preservation promise. Reset requires exclusive lifecycle ownership, deletes only the known DB/sidecars, and preserves permanent locks. Never reset automatically after `wrong_key` or `cleanup_unverified`.
- **Encryption is mandatory.** Normal knowledge access resolves `store.key_file` → database-owner `.env` → distinct main-worktree `.env` → inherited `CAPY_DB_KEY` (ADR-032). Invalid selected credentials fail without fallback. Store/server instances capture one key for all connections; an explicit empty key fails before filesystem side effects. Vault credentials remain environment-only via `CAPY_VAULT_KEY`; wrappers never source `.env`. Tests require both synthetic environment keys. Executed programs never inherit `CAPY_DB_KEY`, `CAPY_VAULT_KEY` or `CAPY_VAULT_MERGE_KEY` (`executor.BuildSafeEnv`); the supervisor receives its key on a pipe. `capy encrypt` keeps its separate prompted-old / environment-or-prompted-new key contract.
- **FTS5 build tag required.** All builds and tests must use `-tags fts5`. The Makefile handles this.
- **WAL checkpoint on close.** The connection pool must be closed before checkpointing (see `store.go:Close()` and ADR-016).
- **WAL + PRAGMA rekey incompatible.** Encryption path must switch to DELETE journal mode before rekeying (ADR-020).
- **Source kinds are schema-enforced.** `CHECK (kind IN ('ephemeral', 'durable', 'session'))` — no other values accepted.
- **Vault blob `encoding` column is authoritative.** Compressed (`'zstd'`) vs raw (`'raw'`/`NULL`-legacy) blobs are distinguished by the per-row `encoding` column, never magic-byte detection (sidecars hold arbitrary bytes). Compressed writes require reader version 2 and non-Claude platform writes require version 3. Each write stamps the version it needs in `vault_meta.min_reader_version`. Both open and merge refuse requirements above `supportedReaderVersion` (4). `content_hash`/`size_bytes`/FTS are always computed on **uncompressed** bytes.
- **Vault deletions follow the UUID across replicas.** A remembered local delete atomically removes the archive and its indexes, retains the UUID and effective project, and stamps reader version 4. Any pair for a UUID suppresses disk import, startup sweep and incoming live copies. Merge selects pairs by source project and forwards them verbatim, including to an empty vault. `vault.remember_deletions = false` affects future local deletes only. Upgrade and restart all shared-vault writers before recording or receiving the first pair. [Operator workflow](docs/reference/vault.md#delete-a-session)
- **A complete session ID wins; captured IDs resolve exactly.** Lookups select the session whose ID equals the input before applying the literal, ASCII-case-folded prefix rule (eight-byte minimum); the brief applies project scope first. Prefix lookup is only for typed input (CLI arguments, `--tui <id>`, `capy_vault_brief`). Code holding a full ID obtained earlier (TUI selections and markers, deferred TUI actions, reindex) must reject a different resolved ID: use the TUI `getSession` helper, `ExactID`/`ExactIDs` options or `lookupVaultSession(..., exact)`. Legacy filename-derived IDs can prefix one another. [ADR-038](docs/adr/038-complete-session-id-wins-over-prefix.md)
- **Vault session IDs and location hints are untrusted after a merge.** `MergeFrom` copies `uuid` and `claude_project_dir` from another machine's file; restore turns them into paths and resume passes the ID to `claude --resume`. Merge refuses, and `restoreTarget`/`RestoreSessionAt` re-check, anything `vault.ValidateSessionID` / `vault.ValidateSessionLocation` reject (one path component, no leading `-`; Codex: the session's own rollout file under `sessions/` or `archived_sessions/`). `resume` never starts `claude` in a recorded project path inside the Claude projects directory. A new consumer of these columns as a path or argument must use the same validators.
- **Vault rekey uses the backup-API, not PRAGMA rekey.** `sqliteutil.Rekey` writes a fresh new-key file (open old → checkpoint → backup-copy → swap+verify), sidestepping the WAL/PRAGMA-rekey incompatibility above. Shared by `capy vault rekey` and `capy encrypt`.
- **Hooks are short-lived processes.** Each hook invocation is a separate Go process: `capy hook <event>` for Claude, direct `capy codex-launch` dispatch for installed Codex hooks. Guidance is claimed by exclusive zero-byte `.capy/guidance-<session-component>-<bash|read|grep|webfetch>.once` markers (0600), after response serialization. Older regular, non-symlink boolean-map JSON remains read-only (4 KiB maximum; known-key presence includes false). Invalid/unavailable state returns advisory guidance without a new claim. SessionEnd leaves guidance alone; exact-path reset is a quiescent test helper. A killed claimant may leave an undelivered advisory suppressed.
- **Codex hooks and MCP share one portable owner per installation.** Commit `.codex/capy-owner` with its generated bindings; preserve its ID during setup. The final `capy-codex-launch-v2` grammar requires compatible capy on PATH: hooks retain a compact signal/failure supervisor; MCP invokes capy directly. Both dispatch in process after owner validation, without a project wrapper. Setup probes PATH before any writes (including default-both setup); `--binary` must identify that same executable. The shared inspector checks all physical ancestors and validates each adjacent marker/binding. Distinct nested owners are supported; copied IDs on the same chain remain ambiguous. The nearest owner handles events and storage: validated ancestor hooks are no-ops, ancestor MCP commands fail without rebinding, and a missing nearest event/mode binding fails without fallback (ADR-036). Missing live markers must be restored, never regenerated. Stop/reload affected sessions before moving or removing loaded artifacts; cached commands cannot recover entirely deleted provenance.
- **Codex PreToolUse launch failures exit 2 with repair diagnostics.** Successful structured denials exit 0. Preserve Claude's legacy wrapper crash behavior and MCP status/stdout. Setup registers hooks but never changes project trust, exact-hook trust or feature overrides. Matched asks deny with the exact rule/source because this Codex hook cannot request approval. Hooks remain credential-free; static doctor checks cannot prove activation.
- **Codex input admission requires bounded EOF.** Ordinary events use 2s idle / 10s total / 8 MiB; SessionEnd uses 100ms / 250ms / 64 KiB. Pipe reads must own a deadline-capable descriptor, with no abandoned read goroutine. Regular-file checks cannot interrupt blocked kernel I/O. Transport failures precede parsing/policies/state and emit no stdout; PreToolUse exits 2, while complete malformed JSON keeps the exit-0 denial contract. Claude's reader and MCP stdio remain separate.
- **Child tool observations are one-use evidence.** `.capy/tool-observations.json` is capped at 64 KiB/128 entries; execute/fetch timestamps expire independently after 60 seconds. All alternatives for a child must be consumed atomically before a routing denial. Serialize updates with the separate permanent `tool-observations.lock` (20 ms maximum lock wait); never unlink or replace that lock file. SessionEnd removes only its stable session's entries and never opens a database.
- **Codex main HTTP routing requires its own evidence.** Only successful root `capy_execute` calls with stable Codex identity populate `.capy/codex-main-observations.json`; its entries require empty `agent` and execute-only tools. It has independent 64-KiB/128-entry/60-second bounds and a permanent `codex-main-observations.lock` (20 ms wait). Security and safe-download checks precede one-use consumption; absent, expired, consumed or unavailable evidence returns advisory context without a permission grant. Root Codex SessionEnd clears main and child scopes independently; child-labelled end events clear neither. Claude main routing and child evidence semantics remain unchanged.
- **`capy setup` generates artifacts in two places — keep the generator and this repo's committed copies in sync.** Everything `capy setup` writes (`internal/platform/setup.go` + `routing.go`) has a committed counterpart in this repo. A fix applied to the committed file but NOT the generator (or vice versa) works here but ships stale to every consumer that re-runs `capy setup`. This has already bitten us more than once (PR #93 wrapper fix; commit `8d5f2a2` routing wording). The generator is the source of truth; the committed files must be reproducible from it. Any fix MUST edit BOTH sides. The generated artifacts and their generators:
  - `.claude/scripts/capy.sh` ← `capyWrapperScript` (whole file); Codex has no generated wrapper
  - `.capy/AGENTS.md` ← `GenerateRoutingInstructions()` (whole file)
  - `.mcp.json` capy server ← `mergeMCPServer`; `.claude/settings*.json` capy hooks ← `mergeHooks`
  - `.codex/hooks.json` capy handlers ← `mergeCodexHooks` + `codexHookEvents`; preserve external handlers
  - `.codex/capy-owner` ← `codexOwnerContent` with the preserved installation ID (creation: `ensureCodexOwner`); parameterized whole-file coverage
  - `.codex/config.toml` `[mcp_servers.capy]` ← `mergeCodexMCPServer`; hook commands and MCP argv ← `codexHookCommand` / `codexLaunchArgs` in `setup_codex_launch.go`
  - root `CLAUDE.md` import ← `ensureClaudeMDImport`; `.gitignore` capy entries ← `ensureGitignoreEntry`
  - `TestGeneratedWholeFileArtifacts` and `TestMergedArtifactsAreIdempotent` (`internal/platform/`) enforce this. Never "fix" a failure by editing just one side.

  `capy setup --db-repo` (`SetupDBRepo`) is the exception: its two outputs have **no committed counterpart in this repo**, so the sync rule above does not apply to them. The guard hook is an uncommitted git hook (written into the target repo's `.git/hooks/`, never tracked anywhere), and the `*.db-wal`/`*.db-shm` `.gitignore` entries land in the *separate DB repo*, not here. It is drift-guarded by its own generator tests instead — `TestSetupDBRepo_WritesOnlyGitignoreAndHook`, `TestPreCommitHookBlockDBRepo_Content`, and the `TestDriftGuardCoversEverySetupArtifact` DB-repo case.

### Build & Test

```bash
export CAPY_DB_KEY=test-key-for-development   # required for knowledge store tests
export CAPY_VAULT_KEY=test-key                # required for vault tests
make build                                    # CGO_ENABLED=1, -tags fts5
make build-glamour                            # + opt-in glamour TUI markdown (-tags fts5,glamour)
make test                                     # all tests
make test-race                                # with race detector
make test-integration                         # uncached executor/execution, fts5,integration, serial packages
make test-integration-race                    # same native suites with race detector
go test -tags fts5 -count=1 ./internal/<pkg>/... # single package
go test -tags fts5,glamour ./internal/vault/tui/... # glamour-tagged TUI subset
```

### Benchmarks

After changing search, indexing, chunking, or executor code, run benchmarks to check for regressions:

```bash
make bench-quality   # quality benchmarks → bench-results/{branch}.json
```

Compare against a baseline with `make bench-compare BASE=master TARGET={branch}` or view a single report with `go run -tags fts5 ./cmd/qualstat bench-results/{branch}.json`. Quality benchmarks are skipped during `go test ./...` (gated by `CAPY_BENCH_RESULTS`). The result file is named after `git rev-parse --abbrev-ref HEAD` with `/` → `-`, so `feat/x` writes `feat-x.json` and a **detached** checkout (e.g. a `git worktree add --detach … master` used to produce the baseline without leaving the branch) writes `HEAD.json` — rename it to `master.json` before comparing. `bench-compare` also runs `benchstat` over `bench-results/{branch}.txt` from `make bench` when `benchstat` is installed, and skips that half otherwise.

Key files: `internal/store/bench_test.go` (retrieval + NIAH), `internal/store/bench_perf_test.go` (performance), `internal/server/bench_integration_test.go` (5000-byte threshold), `internal/store/testdata/bench/*.jsonl` (fixtures). Fixture authoring guide: [benchmark/FIXTURES.md](benchmark/FIXTURES.md).

## ADRs

Architecture Decision Records are in [docs/adr/](docs/adr/).

## Knowledge note labels

Knowledge indexing replaces content with the same source label; it does not append to a category. For plugin-managed notes, use a stable, unique per-concept suffix such as `kk:review-findings:upstream-sync-v1.0.169:fetch-freshness`, and search by the category prefix. Never index a new concept under a bare category label such as `kk:review-findings` or `kk:arch-decisions`. Skip indexing when the finding is already captured in repository documentation.

## Completed Features

Design docs for completed features are in [docs/feat/done/](docs/feat/done/). Each has design.md, implementation.md, and tasks.md.
