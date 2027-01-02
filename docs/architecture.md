# Architecture

## Overview

capy is an MCP server and CLI that bounds returned execution output while keeping
retained logs recoverable. Captured commands use a separate encrypted owner-local
run store, with lazy sanitized search. Durable knowledge/fetched content and the
session vault retain their own storage and lifecycle. Context savings depend on
the workload and returned bytes, not a universal fixed percentage.

```
┌─────────────────────────────────────────────────────────────────────────┐
│  LLM (Claude Code / Codex / Cursor / etc.)                             │
│                                                                         │
│  Tool calls: capy_execute, capy_search, capy_batch_execute, ...         │
└───────────────┬─────────────────────────────────────────────────────────┘
                │ MCP (JSON-RPC over stdio)
┌───────────────▼─────────────────────────────────────────────────────────┐
│  capy MCP Server  (internal/server)                                     │
│                                                                         │
│  ┌─────────────┐  ┌──────────────┐  ┌──────────────┐  ┌────────────┐  │
│  │  12 Tool     │  │  Stats       │  │  Search      │  │  Lifecycle │  │
│  │  Handlers    │  │  Tracker     │  │  Throttle    │  │  Guard     │  │
│  └──────┬──────┘  └──────────────┘  └──────────────┘  └────────────┘  │
│         │                                                               │
│  ┌──────▼──────┐  ┌──────────────┐  ┌──────────────────────────────┐  │
│  │  Executor   │  │  Security    │  │  Content Store (FTS5 + WAL)  │  │
│  │  (sandbox)  │  │  (policies)  │  │  Encrypted with sqlite3mc   │  │
│  └─────────────┘  └──────────────┘  └──────────────────────────────┘  │
└─────────────────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────────────────┐
│  Hook System  (internal/hook)                                           │
│  Runs as short-lived processes: `capy hook <event>`                     │
│                                                                         │
│  PreToolUse:  security → Codex routine capture → HTTP routing,        │
│               Agent/Task → inject routing, capy_* → security check      │
│  SessionStart: inject routing block                                     │
│  PostToolUse: record successful child execute/fetch observations       │
│  SessionEnd: clear its session observations; no database access        │
│  PreCompact / UserPromptSubmit: stubs (future use)                     │
└─────────────────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────────────────┐
│  Vault  (internal/vault)  — sole session store (ADR-027)                │
│  Background goroutine on server start + CLI `capy vault`                │
│                                                                         │
│  Discovers session JSONL files → scans for FTS text → archives          │
│  verbatim in encrypted vault.db (separate from knowledge store) →       │
│  chunks into vault_chunks FTS for semantic session search               │
│  Federates into capy_search via cross-corpus RRF (ADR-028); also        │
│  cross-project search, restore, resume, and TUI browsing                │
└─────────────────────────────────────────────────────────────────────────┘
```

## Data Flow

### Tool Execution (capy_execute / capy_batch_execute)

1. MCP execute/file/batch or CLI execute validates inputs and security policies.
2. `internal/execution` admits encrypted metadata and a write probe before spawn.
3. A per-run supervisor owns executor phases, pipes and process-group cleanup.
4. `internal/runstore` persists exact raw streams plus streaming sanitized
   projection/checkpoints, using bounded queues and writes.
5. The adapter returns a version-2 result with durable scoped cleanup evidence within the complete serialized response
   budget (8,192 bytes by default), regardless of intent.
6. Intent/search/batch queries lazily build FTS from finalized projection only.
7. `capy_runs` / CLI runs recover retained status, pages and matches by ID.

MCP response handoff atomically detaches request cancellation; owner shutdown,
execution deadlines and same-owner explicit cancellation remain effective. A lost
response cannot prove receipt or authorize a rerun. CLI stays attached. Each
standalone/child outcome contributes session observed/captured bytes exactly once
at owner completion, including output produced after handoff.

Batch preflight is atomic for the whole inventory. Unique batch/child IDs retain
ordinals and skipped/failed states independently of response omission. One owner
scheduler shares active/finalizing capacity across standalone and batch work,
with bounded pending inventory and fair dispatch. Serial deadlines include queue
time; parallel children have dispatch deadlines and a queue cutoff.

MCP boolean inputs share a presence-aware parser in `internal/server/coerce.go`.
It accepts native booleans and trimmed, case-insensitive true/false strings;
omission preserves defaults, while malformed supplied values return tool errors.
Execute/fetch/cleanup validate before process, cache, network or storage work.
Both search tools validate `all_projects` before vault access, and knowledge
search validates it before advancing the throttle, including knowledge-only
requests and explicit `project: "*"` selectors.

`capy_search` captures `[search]` policy at server construction. Its mutex protects
reset and increment together, returning one admission-time snapshot for both
enforcement and every valid response's budget notice. Defaults are a 60,000 ms
window, taper after 3 calls and block after 8; reset occurs at or after expiry.
The effective per-query limit is at most two, one after taper and zero when
blocked. Validation precedes accounting and storage, including supplied array
types, nonblank queries, selectors and positive integral limits. Invalid calls
consume no budget; empty/error/partial results from valid requests do.
All callers of one MCP server share the counter. Per-agent isolation remains
[D1](feat/done/upstream-sync-v1.0.169/upstream-audit.md#d1-per-agent-search-budgets).
Neither the terminal knowledge search nor vault-only MCP search uses this budget.
A `capy_search` call that carries `sections_of` is a [section page](#section-browsing)
request: it is validated on its own rules, charged to the same counter once, and
served at the same effective limit as sections per page.

Both MCP keyword search tools render through a request-local `replyWriter`
(`internal/server/search_reply.go`). It reserves 2,048 bytes for request-wide
notices and requires 1,024 bytes free before dispatching each query. Ranked hits
are committed whole, and the first one that does not fit stops the batch with an
inclusive retry notice. `federateHits` keeps hits typed through the rank merge.
A passage is registered only after its block commits. A later hit with the same
corpus, identity digest and rendered block becomes a reference. For knowledge,
the digest covers the winning FTS table, rowid, source ID and windows; for the
vault, it covers the session, sidecar, chunk index, window and attribution. Hits
without a known location are never cited. See the
[reply contract](reference/tools.md#keyword-search-replies).

The retrieval engine is corpus-agnostic (`internal/retrieval`, ADR-028): the same
two-layer RRF / rerank / entity-boost pipeline runs over any `Corpus` — the knowledge
store's `chunks`/`chunks_trigram` tables and the vault's `vault_chunks`/`vault_chunks_trigram`
tables both implement it. Fuzzy correction is corpus-supplied (knowledge has a
vocabulary table; the vault passes `nil`).

1. Query sanitized for FTS5 (strip special chars, expand synonyms)
2. Two-layer RRF (Reciprocal Rank Fusion):
   - Porter stemming FTS5 search (AND, then fallback to OR)
   - Trigram substring FTS5 search (AND, then fallback to OR)
3. Fuzzy correction pass if results < limit (Levenshtein against vocabulary table; knowledge corpus only)
4. Post-processing: per-source diversification, title-match boost, proximity reranking, entity boosting
5. Access tracking (last_accessed_at, access_count) for retention scoring
6. **Cross-corpus federation:** when the vault is enabled and `session` is in scope,
   the knowledge and vault result lists are each independently RRF-ranked, then
   rank-merged on `1/(k+rank)` — never on raw BM25, which is incomparable across
   tables (ADR-028). Vault hits are tagged `session:<uuid>`; ties keep knowledge
   before vault. `include_kinds:["session"]` targets the vault alone.

### Fetch and Index (capy_fetch_and_index)

1. Validate `force` and optional millisecond `ttl` before I/O; SSRF validation blocks localhost, private networks and cloud metadata
2. Git platform URL detection → redirect to platform CLI
3. TTL cache check against nullable `fetch_validated_at_ms` (skip re-fetch within the request's effective window only for a matching kind and nonfuture marker; `ttl: 0` or `force: true` bypasses)
4. HTTP fetch with timeout and size limits; capture validation time after the complete body passes admission, before conversion, cleanup and batch queueing
5. Content-type routing: HTML → readable-article Markdown, JSON → key-path chunking, text → plaintext chunking. HTML conversion (`fetch_readable.go`) decodes the charset, removes `<private>` regions on the token stream, prunes hidden and boilerplate nodes on the parsed tree, selects the readable root, normalizes table structure and deep nesting, rewrites links against the final URL, then expands and charges table grids within a shared `max_source_bytes` budget, redacts secrets on the tree and again after rendering, and fails (keeping the prior copy) on an empty shell or ambiguous input. See [fetched HTML pages](reference/tools.md#fetched-html-pages)
6. Atomically index as ephemeral (default, 24h retention TTL) or durable (explicit), pairing the content with its validation time

Migration 021 adds nullable integer milliseconds without changing `indexed_at`.
Legacy rows miss conservatively until revalidated. `IndexFetched` updates the
marker in the same transaction as deduplication, kind changes or replacement;
out-of-order commits keep their own content/time pair. Same-hash successes return
retained chunk metadata and preserve retention age. Cache hits, searches and
generic dedup do not renew validation; generic replacements bind NULL. Fetch,
conversion and transactional indexing failures leave the prior entry intact.
See [ADR-013](adr/013-configurable-fetch-ttl.md).

The presence-aware TTL parser accepts nonnegative integral numbers and decimal
digit strings up to the whole-millisecond `time.Duration` limit. Omission uses
checked conversion from configured fetch hours; invalid or overflowing values
fail before cache/storage/network work. One duration is passed through all batch
workers, never stored on the server or persisted with a source. Success/cache
responses show effective freshness separately from retention; batch output uses
one shared notice.

Only errors from HTTP request dispatch are classified for retry guidance, while
their Go error chains remain available. Typed temporary/timeout DNS, uncanceled
network timeouts and network/host-unreachable errors can receive a fixed one-retry
hint. Cancellation, permission errors and NXDOMAIN take precedence; ordinary
policy, certificate, HTTP, body, conversion and indexing errors get no hint.
There is no automatic retry loop or error-string matching.

Fetch accounting carries a typed hit/attempted-miss/excluded outcome through
single and batch paths. Transport policy errors remain typed through HTTP
wrappers, so SSRF rejections do not look like network failures. Missing hosts
and invalid ports are rejected before cache/network work. A failed eligible
dispatch or later body/conversion/indexing failure counts once as an attempted
miss; force and zero TTL follow the same rule. Git-platform redirects and
pre-dispatch cancellation are excluded. The stats mutex protects hits, misses,
estimated avoided bytes, snapshots and purge resets together.

The cache report always displays counts and `hits / (hits + attempted misses)`,
using `n/a` before any eligible outcome. Default freshness comes directly from
configuration, not uptime. Both savings percentages share a one-decimal formatter
that reserves `100.0%` for positive processed bytes with zero returned bytes;
the existing savings formula and source/chunk statistics remain unchanged.

## Knowledge Base

### Batch provenance and response bounds

New execute/file/batch output is not stored in knowledge. Historical ephemeral
sources remain searchable until normal cleanup. Captured batch scope uses child
run IDs; global search adds labelled durable/ephemeral knowledge results without
vault federation. A retained manifest preserves terminal child summaries after
individual log eviction, with `output_available=false`.

The shared execution response budget includes structured content, fallback text,
metadata, escaping and errors. Optional content is shortened with omission flags;
IDs, states and recovery remain available. Run responses count serialized result
bytes; older knowledge/fetch text responses retain their text-byte accounting.

## Run storage and diagnostics

`internal/runstore` owns schema 10 in `<selected-owner>/.capy/runs/runs.db`.
It shares sqliteutil and corpus-independent retrieval without importing server
or changing knowledge/vault source kinds. The physical selected owner determines
the path; execution cwd and knowledge worktree sharing do not relocate it.
Credential resolution follows ADR-032 once per service; supervisors receive that
captured key through a private descriptor, never argv or a disk manifest.

Raw events (16 KiB blocks), projection/checkpoints and anchors are committed
together. A bounded 1 MiB queue and 250 ms write budget limit capture pressure.
Loss marks capture incomplete while draining and execution continue. Projection
state failures close default text/search access; explicit raw reads remain
unsanitized base64. Per-stream order is exact; merged order is observed order.

Permanent lifecycle/recovery and 64 owner-slot locks protect reset, admission
and generation recovery. `runstore.LeaseRefs` retains the successfully acquired
exclusive owner and shared lifecycle descriptions. Linux and Darwin helpers use
the same private protocol-v2 shared-offset exchange to verify inherited
description identity; Linux additionally checks fdinfo locks. A gate shared by
all acquisition aliases serializes exchanges before helper creation and consumes
the three-second startup budget. The helper then authenticates the admitted
store, reports ready, accepts start authorization and persists pending cleanup
before spawning. Credentials and private descriptors never reach the command.

Before any start-frame write attempt, cancellation can kill the retained direct
helper and release its gate/leases only after confirmed reap. After possible
authorization, cooperative cleanup and durable proof govern recovery. Helpers
retain leases through cleanup, drainage, persistence, reap and backend close,
including coordinator death. Recovery never signals stored PIDs. Missing durable
proof quarantines admission even when local cleanup succeeded or locks became free.
Only an explicit validated operator disposition can close that uncertainty for
operational reuse; it never supplies the missing execution proof.

Every admitted row has immutable `cleanup_scope` and a validated `cleanup` state,
with no SQL defaults. Linux uses `linux_descendants_v1` / `retired`; macOS 26–27
on Apple Silicon with CGO uses `darwin_process_group_observation_v1` / `observed`.
`not_spawned` and `pending` exist in both scopes. Compiler/runtime phase evidence
is combined before finalization. Batch manifest copies are updated in the same
transaction as their run rows and remain authoritative after child-log eviction;
recovery compares retained rows and copies in one read snapshot.

Darwin observation completion permits normal reuse and retention under its
accepted residual-process limit; it does not prove host quiescence. Actual
observation, signal, drainage, reap or persistence failures keep pending evidence
and quarantine. Operators must establish that originating execution stopped before
offline recovery or explicit reset when old groups may remain. See the [cleanup contract](feat/done/macos-captured-execution/contracts.md),
[native process evidence](feat/done/macos-captured-execution/process-proof.md),
[lease evidence](feat/done/macos-captured-execution/lease-proof.md), and
[Linux supervisor evidence](feat/done/routine-command-capture/supervisor-proof.md).

Configured execution attachment automatically migrates schema 8→9→10 or 9→10
before admission, under selected-key authentication and exclusive lifecycle
ownership. The explicit offline `capy runs upgrade` uses the same separately
committed stages without submitting work, reconciliation or retention. Its
restricted quota-growth transaction precedes migration and can remain committed
if a later stage fails. Both paths preserve quarantine; execution can upgrade and
then refuse admission. Busy or failed migration refuses before admission/spawn.
Readers, helpers and diagnostics never migrate. Ordinary configured attachment
retains its post-migration reconciliation/maintenance; only the dedicated offline
path excludes that work.

The frozen schema-9 rebuild preserves the old Linux proof transformation. The
schema-10 rebuild copies row IDs and exact program/result bytes, keeps indexes/FKs,
and backfills required no-default `last_phase` as `unknown`. New admissions insert
`admitted`/`queued` explicitly; pending authorization records `authorized`, and
existing start callbacks record `compile`/`run` without extra output events.
Schema 10 provisions bounded incident, receipt,
disposition, membership, batch-resolution and separate disposed-index tables;
reconciliation now publishes bounded, independently charged incident records
with the quarantine markers and monotonic recovery epoch in one transaction.
Live quarantine passes bounded admitted identity and typed cause/stage into the
same transaction. An attribution savepoint allows a writable marker to commit
even if audit allocation or index recount fails; the service retains its refusal
latch and explicitly volatile context when attribution persistence is unconfirmed.
Any attribution error triggers one fresh bounded, idempotent marker-only attempt,
including whole-transaction rollback or deadline expiry. Its bound is longer than
the ordinary write deadline because an expired write discards the store's only
connection, so the attempt must first reopen it. If neither attempt can
commit, the store-wide marker may remain absent while the service latch blocks
its own work; pending evidence remains available for later reconciliation.
Attribution-capacity/write/epoch failure permits configured queries to
reattach read-only with a permanent admission refusal and no maintenance; helpers
never use that fallback.
Unresolved subjects deduplicate by historical identity; resolved episodes remain
immutable. Schema-10 inspection binds incident/receipt pages to that epoch and
samples run state separately, without publication or maintenance.
Public envelope/helper protocol 2 and cursor/redaction formats are unchanged.
See [upgrade and rollback](reference/runs.md#run-schema-upgrades).

### Offline administration and historical truth

`cmd/capy/runs_recover.go` exposes nonmutating planning and explicit CLI-only
application through `runstore.PlanRecovery` and `ApplyRecovery`. Both use the
dedicated administrative attachment in `recovery_admin.go`, not normal store or
execution-service attachment. It acquires the existing lifecycle, recovery and
owner-slot leases exclusively, authenticates the selected credential, and checks
physical file identities without creating replacement locks or an owner generation.
Database handles close before leases, without ordinary close-time maintenance.
Exclusive leases exclude cooperating users; they do not establish host quiescence.

`recovery_plan.go` and its inventory helpers share complete canonical validation
with apply. A plan binds physical owner/database/lock identities, store UUID,
schema/policy/recovery revisions and the ordered incident/run/batch/claim evidence.
Every preview page revalidates that complete inventory. Presentation limits and
timeouts do not change plan identity; changed evidence or moved/replaced storage
requires fresh review. Unsupported identity/proof/manifest inconsistencies refuse
the entire plan. An empty plan has no token or receipt. Both plan and apply use a
five-minute total budget, extendable with `--timeout`; interactive inspection
retains its independent two-second bound.

`recovery_apply.go` requires the exact plan, stopped-process confirmation, an
operator-established `groups_stopped` or `host_restarted` basis, and a bounded
sanitized explanation. Under one immediate transaction it validates the target
and evidence, funds audit metadata without retention, inserts the receipt,
memberships and required dispositions, derives batch closure/quarantine markers,
and advances the recovery epoch. Incident-only resolution preserves accepted
terminal proof and original expiry without allocating a run disposition. Exact
retained-plan/attestation retries return the same receipt and current blockers;
changed attestations conflict. Uncertain commit/delivery uses read-only receipt
lookup by plan hash. A missing receipt does not prove nonapplication after pruning.
The response layer budgets one captured administrative result and never repeats
the operation while formatting it.

`resolution.go` validates operational closure against the exact historical
store/run/generation, cleanup columns, terminal bit and byte-exact result snapshot
and digest. Operational closure accepts execution-terminal evidence or a valid
disposition; it does not replace `CleanupAccepted` or the execution-terminal
predicate. Owner reuse, reconciliation, query availability and retention use that
separate rule. Apply never signals PIDs, resumes work or retries an application
command. Service refusal latches and query-only attachments require restart.

Disposed `runs.result` remains immutable until payload eviction. Query projections
carry essential `recovery` metadata and label original states as last recorded.
Raw/projection reads keep existing IDs/cursors and execution-based `eof`;
`recovery.capture_closed` plus `end_of_available` ends polling without inventing
completion. Apply does not flush sanitizer tails. Fresh healthy indexing workers
validate their current lease/generation and work claim, index only persisted safe
projection, and write aggregate status to `run_search_state` alongside existing
per-stream progress. Returned views overlay that state; missing or inconsistent
evidence is an error, not permission to repair the frozen result.

Batch snapshots preserve original child proof/result/terminal copies and report
recovered children separately. A missing uncertain child requires an exact
disposition with durable `payload_state=evicted`; a receipt alone is insufficient.
`batch_resolution.go` records separate closure/expiry once every child is terminal
or disposed, both at apply and when later safe-sibling reconciliation completes.
It never manufactures original batch completion or renews the administrative clock.
Hooks observe execute/fetch only and reject any execute-envelope `recovery` field,
including null or malformed values; historical queries cannot create routing evidence.

### Retention and diagnostics

Store-authoritative TTL/quota/version/accounting policy can change only after
all handles/helpers release lifecycle ownership. Opens close/release and retry
under exclusive ownership, never upgrade a shared flock in place. Admission
records TTL/revision; terminal expiry is immutable. Expired and old completed
logs can be evicted in bounded work; active runs are protected. Accounting includes
raw/projection/metadata reservations and lazy FTS debit (dbstat or conservative
used-page accounting). Physical main/WAL sizes are distinct from quota.

An unresolved attributed run incident protects retained evidence even if terminal
proof arrives later. Resolving that incident resumes the original expiry.
Disposed uncertain output instead gets a fixed deadline from resolution time plus
its admission TTL, with normal subsequent quota eviction allowed sooner. Recovery
never renews unrelated deadlines or evicts history to fund itself. Bounded payload
deletion atomically records `evicting` and then `evicted`, retaining the payload
debit until final deletion and independently funded audit afterward. Batch manifests
have their own administrative expiry and can outlive child output or disappear first.
`recovery_retention.go` prunes receipt groups only after their deadlines and retained
run/manifest dependencies end, deleting the receipt/plan identity last. Epoch changes
invalidate affected inspection cursors; pruning summaries remain readable without
reconstructing removed members or creating another retention window.

`runstore.Inspect` and `InspectRuns` share read-only authentication and snapshots
with a two-second context. Active WAL stores use a shared lifecycle lease. A
closed store without a WAL uses a fresh nonblocking exclusive lease, verifies
WAL absence and refuses a nonempty rollback journal before an immutable read.
A dedicated SQLite VFS preserves encryption while refusing file creation/deletion;
read-only SHM access prevents sidecar creation during shared attachment races.
Inspection creates no store/locks, owner generation,
reconciliation, maintenance, policy revision or index. Shared platform formatting
serves CLI doctor, MCP doctor and MCP stats: safe path/capacity/policy/usage plus
at most eight recent status/scoped-cleanup/expiry/byte summaries. A separate
paginated inventory exposes older quarantine markers and pending observations;
CLI `runs inspect` and MCP `capy_runs(action="inspect")` use the same model.
The MCP adapter bypasses execution-service attachment and budgets a single
captured snapshot; inspection cannot apply recovery. Schema-8/9 inspection binds cursors to
store identity, registry/quarantine markers and a creation cutoff, without
inventing an audit epoch or treating pending observations as confirmed incidents.
Static backend
capability and authenticated schema compatibility are reported separately from
storage health and hook activation; neither starts a command or a proof probe.
No program, output or stored
error text is displayed. Saved unfinished rows are not liveness evidence;
`Service.WorkCounts` reports only the receiving MCP owner's reservations.

Run reset is CLI-only, keyless and explicitly destructive. It requires exclusive
lifecycle ownership and removes only the DB/known sidecars, retaining permanent
locks. `capy encrypt` rotates knowledge only and warns before/after: changing
the selected credential requires explicit per-owner run discard in v1.
There is no run-rekey preservation path. See the runnable
[operator workflow](reference/runs.md) and normative
[execution contracts](feat/done/routine-command-capture/contracts.md) and
[recovery contracts](feat/done/run-recovery/contracts.md).

Machine-verifiable recovery remains a [conditional future investigation](feat/done/run-recovery/design.md#conditional-future-improvement),
triggered by unreliable operator identification, guessed confirmations, unattended
recovery needs or demonstrated survivors after operator recovery. Any future
mechanism needs an explicit legacy policy for missing execution-origin provenance;
current host identity cannot be backfilled as historical proof. Finalization
reliability and the original incident reproduction remain separate follow-ups.
The [release evidence](feat/done/run-recovery/verification.md) records native
Linux/macOS and compatible-binary acceptance. Installed deployments still need
compatible attached binaries and the documented offline operator procedure.

## Knowledge ingestion

### File ingestion

`internal/knowledge.Indexer` owns file/directory path admission, descriptor-bound
stat/read and durable file-backed indexing. The MCP handler supplies the selected
project, prepared Read policy, effective size limit and existing store. Inline
content stays in the handler. Credentials and database selection remain with the
caller; an explicitly indexed external file does not select another database.
Default labels retain cleaned absolute paths, and the store owns sanitization,
hashes, deduplication (`IndexResult.AlreadyIndexed`), chunking and writes.

The dependency-free `internal/fileio.ReadAll` limits actual reads to
`max_source_bytes + 1`, rejecting growth after the stat check. Both initial
ingestion and stale refresh use it after nonblocking open and descriptor-bound
regular-file/size checks. Oversize and read-failure refreshes log a skip and keep
cached content. `FileResult` distinguishes bytes read (including probe/partial
bytes) from raw bytes submitted for indexing, allowing later traversal accounting
without counting rejected content as indexed. Policy checking still precedes
open; the atomic checked-file handoff remains deferred issue D2.

`IndexPath` dispatches files and directories after validating all traversal
controls. `directory.go` walks a canonical root in lexical order, preserving the
requested root spelling for descendant Read-policy checks too. Descendant
symlinks are skipped unless `follow_symlinks` is enabled; nested Git roots are
pruned even when ignores are disabled. Each directory
is incrementally enumerated within the 20,000-entry request allowance before
sorting; a directory that exhausts the allowance is not partly processed in
filesystem order. Maximum depth defaults to 5 (root depth 0) and file attempts to
200, with ceilings of 20 and 1,000. The 32 MiB raw-read allowance includes failed/unchanged reads and
detection bytes; partial content never reaches the store.

`patterns.go` validates extensions and whole relative-path selection globs, and
owns mandatory component/credential exclusions. `gitignore.go` discovers the
canonical root's worktree and evaluates ignores with bounded NUL-delimited
`git check-ignore --no-index --stdin -z` batches, including tracked files. Child
Git calls have deadlines, bounded output and cleared inherited `GIT_*` routing
variables. Empty `.git` directories are not discovery candidates; gitfiles or
directories containing `HEAD` are, and failed Git calls remain visible errors.
Worktree discovery never changes capy's selected project, credentials or store.

Opt-in following admits only targets inside the canonical ingestion root. The
walker checks mandatory exclusions and Read policy on aliases and targets,
including canonical ancestors that a link would otherwise jump over. Selection
patterns, labels and file-backed refresh paths use canonical targets. Git sees
the link entry under its physical parent and the canonical target, never a
descendant spelling through a directory symlink. Nested Git markers are checked
before Git queries. Both traversal depth and canonical depth obey the cap.
Request-local canonical path maps stop cycles and deduplicate file attempts;
directories denied through one alias can be retried through another admissible
path, within the shared entry allowance. Dangling/unresolvable links are visible
operational failures. D2's concurrent replacement limitation remains.

Directory sources use canonical absolute paths or `prefix:relative/path` labels.
The store's normal label/hash deduplication and stale-refresh scheduling apply;
there is no implicit deletion of vanished/excluded files. `DirectoryResult`
separates committed progress, raw reads, attempts, skips/denies, limits and bounded
failure details. Limits are incomplete successes; operational errors and
cancellation become tool errors while preserving committed files.

`cmd/capy/index.go` exposes the same ingester as `capy index <path>` without
constructing an MCP server. It validates options before loading storage,
uses `loadKnowledgeTarget`/`resolveKnowledgeKey`/`newKnowledgeStore`, and prepares
Read rules for the selected project. External inputs do not change key or DB
ownership. The command's context handles SIGINT/SIGTERM; deferred store close
joins checkpoint errors with the operation result. Directory limits produce
exit 0 with an incomplete summary; failures/cancellation produce exit 1 while
retaining committed files.

`cmd/capy/search.go` exposes `capy search <query...>` directly over the knowledge
store's context-aware retrieval entry point. It reuses the same target/key
helpers, installs a prepared Read-policy callback before stale refresh, and
closes/checkpoints after retrieval and access tracking. Default kinds are
explicitly durable-only; repeatable durable/ephemeral flags and literal source
selectors retain backend semantics, including explicit-source kind bypass.
The command validates limits (1–100) and code/prose chunk types before storage
access. It formats bounded sanitized UTF-8 prefix snippets and metadata, and
does not construct an MCP server or access the vault. With `--sections-of` the
command reads a [section page](#section-browsing) instead: it validates the
request before selecting the project or its key, prepares no Read policy, and
prints the page and its continuation command. CLI type selection does
not add an MCP schema parameter (ADR-012). It enables `SearchOptions.FailOnError`:
the corpus's optional concurrent error callback collects query/scan/iteration
failures per search, and the store returns the first after all layer workers join.
The MCP keyword tools use partial search instead (`SearchPartialContext`,
`SearchChunksPartial`): the first layer failure is shown beside the surviving
ranked rows, including rows a layer read before its iteration failed. Callers
without an error callback stay best-effort and drop a failed layer. Stale-file admission
failures remain nonfatal; cached content is retained.

### Bounded stale refresh

`internal/store/stale.go` selects at most 32 oldest-checked file-backed sources
through the partial `(file_check_seq, id)` index, then closes the metadata cursor
before filesystem work or writes. Migration 020 adds the scheduling column and
creates its index after column admission; putting that index in the pre-migration
schema script would break legacy database opens. Scheduling persists across new
store instances and encrypted reopen.

A store permits one active pass and retains its five-second start-to-start
cooldown. Each pass reserves a maximum file read plus its probe byte before open,
within `max(8 MiB, max_source_bytes + 1)`, and charges only actual bytes returned
by the reader, including partial/error/oversize reads. The 100 ms admission window
starts after metadata selection and always permits the first selected source
unless canceled. Operations already in progress may finish; this is not a total
search-latency or OS I/O deadline. Unattempted rows remain eligible.

Every attempted source, including denied/missing/unchanged files, receives a
sequence above the current indexed maximum. Allocation and update share one
short SQLite write transaction. Changed-content refresh also checks its original
source ID/hash/path/kind under the indexing write lock, so a source replaced or
removed during the file read cannot be overwritten or resurrected. Completion
updates only that incarnation or the replacement produced by this refresh.
Same-backing-path replacements preserve scheduling; changing an explicit backing
path resets it, including same-hash deduplication. A scheduling failure is logged
and stops the pass. Cached content remains available when refresh is skipped or
fails; a search does not certify that all backing files were just checked.

`SearchWithFallbackContext` carries request cancellation through refresh and
retrieval, and MCP search, batch and intent paths pass their context. The existing
contextless method remains a wrapper for library callers. Separate processes may
duplicate a bounded check; the active-pass guard is per store, not cross-process.
Directory ingestion and terminal knowledge search use these same bounds. See
[ADR-035](adr/035-fetch-validation-and-bounded-stale-checks.md) for the separate
validation, retention and scheduling clocks and downgrade behavior.

### Section browsing

`ContentStore.GetSectionPage` (`internal/store/inventory.go`) lists the stored
sections of one source in insertion order, for `capy search --sections-of` and for
`capy_search` with `sections_of`. It is a separate read from keyword retrieval: no
ranking, no vault pass, no stale-file refresh and no access tracking.

A source is named by its `sources.id`. A section is named by a
`SectionPosition`, written `p.<rowid>` for `chunks` and `t.<rowid>` for
`chunks_trigram`. The two FTS tables hold a source's sections in the same order
but allocate rowids independently, so a rowid identifies a section only inside its
own table. A ranked hit carries the table and rowid of the row whose body it
shows (`store.HitPosition`), and a page continues in that same table. This avoids
a lookup by title, which cannot tell repeated headings apart, and needs no
mapping between the tables. Replacing a source deletes its rows and inserts new
ones under a new source ID; the new rows can reuse the old rowids, so a position
is only meaningful with the source ID it was issued with.

One read transaction reads the source row, checks that a supplied position is a
row of that source in its own table, selects `limit + 1` rowids strictly after
it, and reads title and body for the first `limit`. The extra rowid decides
whether the page carries a continuation; its body is never read. Source and row
IDs are bound as integers, because `source_id` is an unindexed FTS column in which
an integer does not equal its decimal text. An absent source is reported as
`ErrSourceUnavailable` before position membership (`ErrPositionNotInSource`), and
neither sentinel is used for query or cancellation errors.
`TestGetSectionPageSnapshotDuringReplacement` commits a replacement inside the
read to pin the single-snapshot contract.

`terminal.SectionPageText` renders the page for both interfaces. Each stored
field is redacted whole, then escaped or framed, then shortened, so a cut cannot
hide the end of a secret from the redactor. Preview lines carry the `"  | "`
gutter (`terminal.Gutter`), as terminal keyword snippets do, because generated
commands share the output with stored text. Each interface appends its own
continuation, built only from the numeric ID, the typed position and a validated
limit. MCP hit passages and the single-URL fetch preview are not framed; the
[reference](reference/tools.md#limits) documents that limit.

`source_id` is `UNINDEXED`, so the rowid selection scans from the position and
tests every row. On a store of 50,016 sections of 300 bytes, the first page of a
source stored near the end, and the last page of a source stored near the start,
took 53–57 ms; a continuation inside a source took about 0.2 ms (one x86-64 Linux
laptop, warm cache, store already open; `section_workload_test.go`, opt-in via
`CAPY_SECTION_PAGE_WORKLOAD=1`). On that fixture the matching medians were within
about 2 ms of each other across the two tables, and across a store holding a
65 MB write-ahead log and a reopened, checkpointed one. Rendering an ordinary page
took under 0.2 ms. Rendering a page with one 1 MiB legacy section took
0.19–0.22 s. In a separate measurement, `sanitize.StripSecrets` alone took about
0.18 s on 1 MiB of similar prose. A lookup index on the source ID would need a
schema migration that every writer sharing the database supports.
[Design](feat/done/knowledge-source-browsing/design.md)

### Schema

```sql
sources          — one row per indexed document (label, kind, content_hash, timestamps, access_count)
chunks           — FTS5 virtual table (Porter tokenizer), one row per content chunk
chunks_trigram   — FTS5 virtual table (trigram tokenizer), mirrors chunks for substring search
vocabulary       — unique words extracted from indexed content, used for fuzzy correction
```

### Source Kinds

| Kind | Lifecycle | Default search visibility | Produced by |
|------|-----------|--------------------------|-------------|
| `durable` | Protected from general cleanup while durable | Included | `capy_index`, `capy_fetch_and_index(kind: "durable")` |
| `ephemeral` | Strict TTL (default 24h) | Excluded | `capy_execute`, `capy_execute_file`, `capy_batch_execute`, `capy_fetch_and_index` |
| `session` | Legacy tier — draining; no new writes (ADR-027) | Served from the vault via federation | The session **vault** (`vault_chunks`); knowledge.db no longer writes `session` rows — pre-existing ones reclaimed via `capy_cleanup purge_session` |

### Retention Scoring (Durable Sources)

```
score = salience × exp(-λ × daysSinceIndexed) + σ × recencyBoost
```

- **salience** = base (0.5 prose, 0.6 mixed, 0.7 code) + frequency bonus (min(0.2, accessCount × 0.02))
- **temporal decay** λ = 0.045
- **recency boost** = 1/(1 + daysSinceLastAccess) when accessCount > 0
- The hot (≥0.7), warm (≥0.4), cold (≥0.15), and lowest (<0.15) score tiers describe usage. General cleanup preserves durable sources in every tier.

### Content Deduplication

SHA-256 hash of content stored per source. On re-index with same label:
- Same hash → update access time only (no re-chunking)
- Different hash → delete old chunks, re-index

### Encryption

- Mandatory at rest via sqlite3mc (SQLCipher v4 compatible)
- Knowledge credentials selected in Go from project files or the launch environment ([ADR-032](adr/032-project-db-key-resolution.md))
- DSN uses URI-parameter encryption: `file:path?cipher=sqlcipher&legacy=4&key=<escaped>`
- Pool closed before the dedicated final WAL checkpoint ([ADR-016](adr/016-wal-mode-and-checkpoint-strategy.md))
- PRAGMA rekey incompatible with WAL mode — initial plaintext encryption switches to DELETE journal mode ([ADR-020](adr/020-wal-mode-incompatible-with-pragma-rekey.md)); encrypted key rotation uses `sqliteutil.Rekey`'s backup-copy, swap and verification path

### Knowledge credential flow

The command layer separates target selection, credential resolution, and lazy store construction. `loadKnowledgeTarget` in `cmd/capy/knowledge.go` selects the project, strictly loads its configuration, and computes the database path and owner. `Config.ResolveStoreKey` in `internal/config/keys.go` returns the secret separately from a safe `KeySource` containing only kind and source path. It neither opens the database nor changes the process environment.

```text
selected project + merged config
  -> DBProjectDir / ResolveDBPath
  -> ResolveStoreKey: key_file -> owner dotenv -> distinct main dotenv -> environment
  -> serve: WithKnowledgeCredentials -> lazy getStore -> WithEncryptionKey
     CLI:   newKnowledgeStore -> WithEncryptionKey
  -> ContentStore captured key -> pool, recovery, maintenance, checkpoint and close
```

For relative `store.path`, a linked worktree's database owner is the main checkout, so its own dotenv is ignored. Absolute/XDG modes retain the selected worktree as owner and try its dotenv before a distinct main-checkout fallback. Configuration remains that of the selected project; database symlinks do not redefine ownership. Relative `store.key_file` paths, including globally configured ones, are anchored to the owner without `~` or variable expansion. Omission inherits a lower config layer; explicit `key_file = ""` clears it.

Project files are repository content, so `Load` confines what they may select (`internal/config/store_location.go`). A `store.path` or `store.key_file` from `.capy/config.toml` or `.capy.toml` must be lexically local (`filepath.IsLocal`: relative, no `..` escape), checked per layer even when a higher layer overrides it. After merging, the deepest existing directory above the effective project-set path must resolve inside the resolved owner, so a committed directory symlink cannot redirect it. Missing directories below it are created by capy as plain directories. The final component may be a symlink (the database-repository layout); recovery renames such a link rather than its target. Only the global file may name absolute or outside locations. Without this, a cloned repository with `path = "../../.ssh/config"` made the first store use rename that small file aside as a corrupt database.

Key files must resolve to regular files and contain at most 4,096 raw bytes, including any terminal LF/CRLF. One final line ending is removed; other bytes are literal. Empty values, NULs, and remaining line endings fail. Optional dotenv files share regular-file admission with a 1 MiB bound. Missing dotenv or admitted content without an exact knowledge-key declaration permits fallback; access errors and invalid declarations do not. A valid explicit key file bypasses dotenv parsing.

Explicit key-file targets must have Unix mode `0400` or `0600` without special bits, checked before open and on the descriptor before reading. Project setup uses the same database-owner path resolution to repair existing unsafe targets to `0600`, preserving `0400` and credential contents. For a project-set key file it repairs only a target that resolves inside the owner; a target elsewhere (reachable through a committed symlink) fails setup unchanged. A globally configured key file is repaired wherever it resolves. Missing targets are skipped; other inspection/repair failures stop setup before platform artifacts are generated. Dotenv and the separate DB-repository setup mode retain their existing behavior. See the permission amendment in [ADR-032](adr/032-project-db-key-resolution.md).

**Whole-file dotenv compatibility break:** once a `CAPY_DB_KEY` declaration candidate exists, `dotenv.go` validates the entire file as blank lines, comments, and single-line assignments. Unsupported syntax before or after the declaration, duplicates, and empty values fail even under a correct inherited key. It executes no shell code and discards other variables. The [README format and migration guide](../README.md#project-credentials) explains literal quoting and moving an application dotenv credential to `store.key_file`.

`Server` and `ContentStore` capture their default environment key at construction; explicit options override that snapshot, including an empty value. Serve resolves once and supplies the snapshot explicitly. Every store connection uses it, including corruption recovery, rebuild/vacuum, standalone checkpoint, close, and reopening the same store after close. Empty keys fail under the store mutex before mkdir, marker writes, or database open; the dedicated connection path checks independently. A wrong nonempty key preserves the encrypted database and never triggers credential fallback. Startup preflight checks key presence and plaintext headers; only actual database access authenticates the key. Changing a file or environment requires a new instance.

`serve`, `dbsize`, `cleanup`, `checkpoint`, and CLI doctor share resolution. Missing-database checkpoint is a keyless no-op. `which` strictly loads the target without credentials. CLI doctor reports configuration/resolution errors, skips dependent knowledge checks, and continues independent checks without creating a missing database. Both doctors probe FTS5 in memory and distinguish safe source selection from database authentication. MCP doctor uses its captured source and can initialize an empty store lazily. Diagnostics omit secrets, assignment text, and DSNs.

MCP doctor also checks current explicit key-file metadata through `KeySource.CheckFilePermissions`. It reports permission or access failures separately while continuing database checks with the captured key; it never rereads the passphrase or repairs the file.

Wrappers only discover and dispatch the binary; they never source dotenv. Claude hook events keep zero-exit behavior without a knowledge credential, while Git checkpoint failures abort commits. Executor/security/session scope stays at the selected working project; the knowledge resolver exports no key. The vault still requires `CAPY_VAULT_KEY` in the actual launch environment. Forwarding passes an existing value; it cannot load a missing vault key. Both doctors explain the migration when the vault is disabled. See [upgrade and rollback](../README.md#upgrade-and-credential-migration).

`capy encrypt` strictly loads the target but bypasses normal-access credential resolution: it prompts for the old key and takes the new key from the environment or a confirmed prompt. Operators must stop all attached processes, rotate, update any project credential, then restart. The command does not enforce process quiescence, rewrite credential files, or alter vault credentials.

## Hook System

Hooks run as short-lived processes (`capy hook <event>`) invoked by the AI coding tool's hook system. Each invocation reads JSON from stdin, dispatches to the appropriate handler, and writes JSON to stdout.

Codex admits input before parsing, context selection or handler side effects.
Ordinary events require EOF within 2 seconds idle / 10 seconds total and 8 MiB;
SessionEnd uses 100 ms / 250 ms and 64 KiB. Positive reads reset only idle time.
`input.go` duplicates stdin, sets pipe nonblocking mode before constructing a
pollable file, verifies deadlines and closes the owned descriptor on return.
It creates no read goroutine. Regular-file redirection uses bounded reads and
deadline checks between them, without claiming to interrupt blocked kernel I/O.
Terminal/device input is rejected; Claude and MCP retain their separate readers.

Transport failures return a typed error before policy/state handling. Both CLI
entry paths map Codex PreToolUse input failures to exit 2 with bounded stderr
and empty stdout, while EOF-complete malformed JSON remains an exit-0 structured
denial. Other events fail diagnostically without fabricated pre-tool output.
These are read budgets after owner preflight/descriptor setup, not whole-process
deadlines; shorter host timeouts or blocked startup can still terminate first.

### Hook Events

| Event | Handler | Purpose |
|-------|---------|---------|
| `PreToolUse` | Route Bash, block curl/wget and git-platform WebFetch, inject subagent routing, security checks | Main routing logic |
| `PostToolUse` | Record successful child execute/fetch observations | One-use routing evidence |
| `PreCompact` | Stub | Future resume snapshot |
| `SessionStart` | Inject routing block | Teach LLM about capy on session start |
| `SubagentStart` (Codex) | Inject child routing block | Preserve native child arguments and type |
| `SessionEnd` | Clear its stable session's observation entries | No database access; WAL checkpoint remains in server Close() |
| `UserPromptSubmit` | Stub | Future user decision capture |

Claude setup registers six events (all above except SubagentStart). Codex setup
registers five (all except the PreCompact/UserPromptSubmit stubs). Codex startup
and child context are each capped at 4,096 UTF-8 bytes; generated handlers omit
`additionalContextLimit` and retain the host's default spill behavior.

Bash HTTP routing rejections use `FormatBlock`, carrying `permissionDecision:
"deny"` and guidance in `permissionDecisionReason`, without a replacement command.
Claude main-agent Bash HTTP redirects remain enforced. A Codex main session receives
advisory context while tool availability is unverified; one recent successful
`capy_execute` call permits one redirect within 60 seconds. Fetch, batch and
other tools cannot supply that evidence. Security denies and matched asks run
first, and existing silent/quiet file-download exceptions still apply.
`FormatModify` remains in use for Claude Agent/Task prompt injection.

Claude main-agent WebFetch is allowed with a once-per-session `FormatAllow`
advisory claimed through the `webfetch` guidance marker; it carries no
permission decision, so native permission rules still apply. Git platform
issue/PR/MR URLs remain denied with the platform CLI command. See
[ADR-037](adr/037-allow-main-agent-webfetch.md).

The adapter preserves `agent_id`, `agent_type` and payload `cwd`. Only a nonempty
agent ID selects child routing; a type alone does not. Children with unverified
capy tools receive `FormatAllow` advisory context for HTTP/WebFetch calls, leaving
native permission handling intact. Guidance suggests deferred schema discovery
once when supported, then native fallback if discovery or tools are unavailable.
Neither local agent definitions nor the Bash-to-general-purpose upgrade establish
the effective tool pool. A successful execute/fetch call can supply one-use
evidence for a suitable redirect. Each tool's timestamp expires independently at
60 seconds, and all alternatives for that child are consumed before a denial.
Arbitrary Bash HTTP requires execute evidence. HTTP(S) WebFetch accepts either
tool; Git issue/PR/MR comprehension keeps native advice without consumption.
Failed retries cannot renew evidence; state failures also preserve advisory
fallback. A child's first native call can therefore remain unblocked.

`observations.go` shares one transaction algorithm between two isolated scopes:
child evidence in `.capy/tool-observations.json`, and Codex main evidence in
`.capy/codex-main-observations.json`. Explicit platform and nonempty/empty child
identity select the scope; a synthetic agent name or session prefix never does.
Main records require an empty `agent` field and execute-only tools. Each scope
stores at most 128 entries in a file capped at 64 KiB (256 entries/128 KiB combined).
Only safe ID components, known tool names and timestamps
are stored; PID-fallback identities are excluded. Reads are bounded and reject
malformed, future-dated, oversized or non-regular state. Updates expire stale
observations before admission and evict oldest entries to enforce both limits.
A separate permanent lock per scope serializes read/modify/atomic replacement, using
nonblocking `flock` with at most 20 ms of contention waiting. The fixed staging
filename bounds leftovers after a killed writer. A failed consumption write
cannot authorize a redirect. Cleanup never unlinks or replaces either lock.
Main consumption uses the same 60-second expiry and commits removal before
returning a denial. An absent store creates no state on advisory fallback.

Root Codex SessionEnd best-effort removes its stable session from both scopes
in independent transactions, retaining sibling sessions. Failure in one cleanup
does not skip the other; locks are never nested. Child-labelled Codex end events
clear neither scope. Claude keeps its existing child-store cleanup. Expiry and
caps bound state if SessionEnd is missed. Hooks
judge success from host/MCP status flags, not prose inside the returned content;
this includes existing server results marked successful despite partial failures.
Tool input/output content and knowledge/vault database contents are not stored
in the observation file.

The Claude hook entry point resolves project identity before loading Bash or Read
policies: explicit flag, `CLAUDE_PROJECT_DIR`, payload-anchored discovery, then
process-cwd discovery. Relative explicit/environment paths are anchored to process
cwd; selected directories must exist. Invalid selections produce structured
PreToolUse denials, or errors without state mutation for other events. Invalid
payload cwd produces a diagnostic and fallback. Directory normalization resolves
symlinks before parent components; anchored Git probes set their own directory
and discard inherited `GIT_*` overrides without changing the parent process.

Read policy ownership remains the selected project while cwd-relative rules use
the validated payload directory (or selected project as fallback). Capy file
parameters remain project-relative regardless of rule cwd. Guidance state uses
the same selected project. Hooks do not resolve database keys or open a store.

### Guidance System

Read, Grep, Bash and Claude main-agent WebFetch advisories share an atomic
per-session claim across hook processes. After serializing an advisory, its
winner exclusively creates an empty 0600
`.capy/guidance-<session-component>-<type>.once` marker, where type is one of
`read`, `grep`, `bash` or `webfetch`. A valid empty regular marker suppresses later
advisories of that type. Concurrent types and sessions have independent markers.
The `.capy` directory and state files must not be symlinks; existing directory
permissions are preserved. Invalid or unavailable state produces a bounded
warning and the normal advisory without a new claim, never a permission denial.

Older `.capy/guidance-<session-component>.json` files are recognized read-only
when they are regular non-symlink files containing one complete boolean-map
object within 4 KiB. Known-key presence suppresses that type even when its value
is false; unrelated keys are ignored. Hook calls never rewrite or eagerly migrate
this older state. Restart affected launchers when changing binaries: older JSON
writers cannot coordinate with marker claims and do not recognize new markers.

Creation and reset share a stable component mapping: IDs of 1–128 ASCII letters,
digits, dots, underscores or hyphens keep that component unchanged; other
nonempty IDs use `sha256-` followed by the full hexadecimal SHA-256 digest.
Codex's `codex:` namespace is included before hashing. Missing project/session
identity does not persist state and continues to receive guidance on every call.

This guarantees at-most-once claiming with healthy local state, not delivery:
a process killed after claiming can leave its optional advisory suppressed.
SessionEnd does not remove guidance. `ResetGuidanceFile` is a quiescent test
helper that removes only the exact session's legacy file and four known markers,
preserving neighboring sessions and observation locks. No automatic retention
sweep is introduced; hostile concurrent directory replacement and network
filesystem coordination are outside this guarantee.

### Platform Adapter

`HookAdapter` separates host JSON parsing/formatting and explicit platform
identity from the shared router. `capy hook --platform claude-code|codex` defaults
to Claude Code. Codex accepts canonical Bash payloads (including native
`exec_command` and code-mode shell calls) and known capy MCP tool names under any
server alias. Hosted web/search calls are outside the generated matcher. Native
child launch arguments are untouched; Claude's Agent/Task mutation is unchanged.
Shared aliases for other platforms do not prove compatible host integration.

Codex preserves the host's session and child IDs, internally prefixing stable
session identity with `codex:`. It never derives identity from a transcript,
Claude environment or PID. Without stable identity, observation writes,
consumption and cleanup are skipped, and guidance remains advisory. Codex owner
selection is explicit `--project-dir`, validated payload cwd, then process-cwd
discovery; it ignores `CLAUDE_PROJECT_DIR`. Rule cwd remains separate from owner.

Policies use the existing optional Claude-format settings files in project-local,
project-shared and global precedence. Command decisions retain exact pattern and
source-file provenance. Denies/scanner errors take precedence over asks; a matched
ask returns a Codex denial explaining that hook-initiated approval is unavailable.
Unmatched default asks pass. No PermissionRequest bridge, bare permission grant,
input rewriting or native Codex permission emulation is added. Malformed Codex
PreToolUse input denies before state mutation; Claude behavior is unchanged.

### Codex installation and launch

`SetupCodex` merges only positively recognized owned handlers from the
`codexHookEvents` catalog into `.codex/hooks.json`. It preserves external groups,
mixed siblings and metadata, rejects malformed or mismatched bindings, and
collapses owned duplicates. It leaves inline/global/plugin hooks and host trust
records alone. Project-layer trust and review of the exact hook definitions are
separate activation gates. Setup preserves explicit feature overrides.

The committed `.codex/capy-owner` marker contains a version and random 128-bit ID.
Exclusive publication prevents partial-marker races; upgrades preserve the ID.
Both hook commands and MCP argv embed it with `capy-codex-launch-v2`. Hooks use
a compact Bash signal/failure supervisor; MCP directly invokes PATH `capy`.
Setup probes that candidate before writes, including Claude writes in a combined
setup: two-second timeout, 4 KiB combined output limit, exact protocol response.
An explicit `--binary` must identify the same executable. The metadata-only probe
never reads stdin or accesses project/configuration/database state. The launcher:

1. Inspects every physical cwd ancestor, beyond Git boundaries, using the shared
   `InspectCodexOwners` reader. Markers are bounded to 80 bytes; hook JSON and
   config TOML to 1 MiB. Malformed, unreadable, nonregular and symlink inputs fail.
2. Decodes hook, inline-hook and MCP bindings, validates each against the marker
   in its own directory, and counts installation directories, never just IDs.
   Missing live markers, copied-ID overlaps and stale marker-only commands fail
   before stdin, policy, observation or database access.
3. Validates the invoked owner's mode/event binding and selects the nearest
   installation. Distinct nested owners are supported: ancestor hooks exit
   successfully without handling the event, while ancestor MCP commands fail
   with a reload diagnostic. A missing nearest binding fails rather than falling
   back. The selected hook calls `hook.Run` with the Codex adapter; MCP calls
   `serveProject`. The owner selects policy and executor/storage scope, separately
   from process/event cwd. Hooks remain credential-free. See
   [ADR-036](adr/036-nested-codex-installations.md).

Codex does not generate, inspect or execute `.codex/scripts/capy.sh`. Claude
retains its wrapper and fallback search. Setup alone accepts the exact pre-owner
MCP registration (`capy` alias, `bash`, `.codex/scripts/capy.sh`, `serve`) in its
selected project and replaces it with the current generated block. This entry
has no owner ID to restore; other bindings still require their adjacent markers.
Ancestors, runtime and doctor retain strict validation until migration completes.
Obsolete versioned launch formats remain rejected. Owner IDs and external
handlers/trust metadata remain unchanged. See [upgrade migration](reference/operations.md#upgrades-and-compatibility).

Direct MCP uses the existing signal/parent lifecycle guard (30-second parent
polling). Signals, EOF and read/write failures cancel the serve context before
tool workers and the startup sweep are joined; shutdown then cleans executor
work and closes database handles. The guard handles SIGPIPE so a closed host
output cannot skip cleanup, and transport failures retain a diagnostic nonzero
exit. No second lifecycle guard is installed.

PreToolUse infrastructure failures exit exactly 2 with repair-oriented stderr;
successful structured policy denials exit 0. Other hooks fail diagnostically.
MCP keeps stdout for its protocol and preserves the started server's status.
Claude's legacy wrapper handling of a running binary's failure remains unchanged.

Root/subdirectory, move, spaces and sibling-worktree launches have subprocess
coverage. Copied owner IDs on the same ancestor chain remain ambiguous and are
rejected; distinct nested IDs are supported even across Git boundaries.
Command resolution outside Git works, but automatic non-Git host discovery
is unverified. Stop/reload affected sessions before moving/removing loaded
artifacts: entirely deleted origin files cannot be recovered from a cached command.
See [operator repair and rollback](../README.md#codex-hook-recovery).

### Registration diagnostics and verification

`CheckPlatformRegistrations` supplies both CLI and MCP doctor interfaces.
Platform-labelled checks derive configured platforms from capy artifacts, so a
Codex-only installation does not fail for missing Claude configuration. Codex
checks reuse the runtime owner inspector and event catalog for binding, marker,
matcher and duplicate validation. Unused Codex wrappers do not count as a
registration. Visible feature disabling and inline
overlap are reported, while effective trust and execution remain unverified.
Credential/vault diagnostics stay separate from registration.

Adapter/router tests, installed CLI/MCP tests and live host acceptance are
separate evidence levels in [v2 verification](feat/done/codex-hooks/verification-v2.md);
the [v1 record](feat/done/codex-hooks/verification.md) remains historical.
Static checks cannot establish host event delivery. Retained toolbox hooks can
duplicate startup guidance; capy does not mutate them or claim this integration
captures/budgets ordinary command output. No storage schema or CI/release pipeline
changes are required; existing FTS5 build, test and distribution conventions apply.

## Executor

The `PolyglotExecutor` runs code in supervised subprocesses (not an OS sandbox) supporting 11 languages: JavaScript, TypeScript, Python, Shell, Ruby, Go, Rust, PHP, Perl, R, Elixir.

Every runtime defaults to the executor's selected project as its process cwd.
`ExecRequest.Cwd` supplies a request-local override. `executor.ResolveCwd` anchors
relative values to the selected project, validates an existing directory and
resolves symlinks before parent components. Server `executionCwd` rejects
malformed supplied arguments and resolves one absolute directory before any
command or batch worker executes. The executor validates that directory for
direct callers too; it never changes its shared project field or process cwd.

Absolute script paths and `TMPDIR` stay in a per-call temporary workspace; Rust
compiles there and runs the resulting binary in the effective cwd. Elixir's
Mix detection and relative build-path discovery use that same cwd. Direct
executor `ExecuteFile` calls anchor relative input paths to the project; MCP
callers continue supplying the already-admitted absolute path.

Go retains `go run <temporary-script>` but now discovers project module/workspace,
replacement, vendor and toolchain settings from its cwd. `BuildSafeEnv` continues
stripping inherited `GOFLAGS`. Relative non-shell output files now persist in
the effective execution directory unless the snippet explicitly chooses a
temporary path. Cwd overrides do not change the selected project's database,
captured knowledge credential, policy anchors or vault search scope. They never
mutate the parent process cwd or environment.

[ADR-033](adr/033-execution-cwd-and-project-identity.md) records the execution
directory/project-identity split and its module-discovery compatibility cost.

### Execution Protections

Captured execution is not an OS sandbox, and a host agent's sandbox does not
apply to it. Codex starts local stdio MCP servers outside its sandbox (its
`LocalStdioServerLauncher` spawns them directly), so programs run through
`capy_execute`, `capy_execute_file` and `capy_batch_execute` are not confined by
`sandbox_mode`; Codex's guard is its per-call approval, which the execute
tools' destructive/open-world annotations request unless the operator
pre-approves them. The Codex routine gate redirects recognized routines to this
path. Codex offers an opt-in alternative, the experimental `codex/sandbox-state`
capability with `codex sandbox --sandbox-state-json`; capy does not implement it
yet ([follow-up](feat/wip/codex-sandbox-state/design.md)).

- **Process supervision** — Linux owns and retires descendants; Darwin owns a
  new session per phase and completes a bounded process-group observation policy.
  Escaped or racing Darwin descendants can survive successful observations.
- **Environment sanitization** — ~50 dangerous env vars stripped (LD_PRELOAD, NODE_OPTIONS, etc.)
- **capy's own keys withheld** — `BuildSafeEnv` also drops `CAPY_DB_KEY`, `CAPY_VAULT_KEY`, `CAPY_VAULT_MERGE_KEY` and names that extend them with `_`. The supervisor receives the run-store key on a pipe, so no executed program needs them. Other inherited credentials (cloud, git, registry tokens) pass through, because commands depend on them. A capy CLI started inside an executed program therefore resolves the knowledge key from `store.key_file` or a project `.env` only, and has no vault key.
- **Captured output** — bounded queues and per-run/store quotas; exhaustion marks capture incomplete and continues draining without killing execution
- **Timeout enforcement** — captured calls consume configured seconds (default 300) unless explicit per-call milliseconds override them
- **Shell-escape detection** — non-shell languages scanned for embedded shell commands
- **MCP continuation** — `wait_ms` yields while capture continues; legacy
  execute-only background uses timeout as initial wait without an execution
  deadline. Both remain owner-bound and are cancelled on shutdown. The historical
  direct executor API retains ADR-005 behavior for its remaining callers; public
  captured execution uses the supervisor stream path.

The captured executor owns stdout/stderr read ends and retains the direct leader
until the last group signal. Non-reaping `waitid` validates terminal status;
Darwin kqueue events are wakeups only. Darwin requires natural EOF on both pipes,
a bounded final sysctl inventory containing only the terminal leader, and exactly
one reap before reporting `observed`. It allows three seconds after cancellation
or terminal observation for cleanup and drainage. Closing readers at the deadline
is a failure, not EOF. At most one successful group SIGKILL is sent per phase;
a late visible member prevents completion. Signals never use persisted PID/PGID
metadata or run after leader reap. These observations cannot exclude an in-flight
creation or re-entry after the final inventory, and do not certify group retirement.

## Security

### Command Evaluation

Security policies loaded from `.claude/settings.json` (project and global). Three-tier evaluation:
1. **deny** — command blocked (deny always wins)
2. **ask** — prompt user for confirmation (hook only, not MCP)
3. **allow** — command permitted

One bounded scanner checks executable elements separated by newlines, `;`, pipes,
`&&`, `||`, and background `&`, including nested `$()` and backtick substitutions.
Quoted literals and quoted heredoc bodies remain data; unquoted heredocs and
arithmetic expressions are inspected for executable substitutions. Descriptor
redirection such as `2>&1` does not split a command. A `)` that closes no group
ends a case pattern list and splits too; the scanner counts open `case`
statements per context so that such a `)` does not end an enclosing `$()` or
subshell. Pattern lists are emitted as elements like commands.

Captured programs and Codex Bash requests (`routineInspector`) then derive
further policy candidates from each element, so that a rule matches its command
wherever the element runs it:

- behind the reserved words `if`, `then`, `elif`, `else`, `while`, `until`, `do`,
  `!`, the group opener `{` and `function NAME`, in their unquoted spelling;
- behind assignments, `env`, `command`, `mise exec --`, and the prefix commands
  `busybox`, `doas`, `exec`, `gtimeout`, `nice`, `nohup`, `setsid`, `stdbuf`,
  `sudo`, `time`, `timeout` and `xargs`, whose options are skipped using a table of
  the ones that take a value;
- in each `find -exec`, `-execdir`, `-ok` and `-okdir` command, and in `sh -c`
  and `eval` source, which is scanned as a nested program. The shell and its
  options up to `-c` must be literal; the script and `eval`'s arguments may be
  partly dynamic: each word's `source` keeps the quote-removed text with every
  expansion verbatim (`bash -c "rm -rf $dir"` scans `rm -rf $dir`), and a
  wholly dynamic script (`"$script"`) has no command to match;
- under the bare name of a quoted, escaped or path-qualified executable, with its
  arguments both as written and decoded.

The original element always remains a candidate, so these additions can only add
deny and ask matches. Routine recognition uses the same command position. Known
limits: a prefix command outside the table, a dynamic word in its option
position or before a shell's `-c`, the values of expansions inside nested
source, aliases, and commands run on
another host or in a container are not followed. The Claude Bash hook
(`EvaluateCommand`) matches whole elements only; it relies on Claude Code's own
permission checks for native Bash.

`security.ReadBashPolicies` loads the Bash rules from local, shared, user
(`DefaultUserSettingsPath`: `$CLAUDE_CONFIG_DIR/settings.json`, else
`~/.claude/settings.json`) and file-based managed settings
(`ManagedSettingsPaths`: `managed-settings.json`, then non-hidden
`managed-settings.d/*.json` in lexical order, in `/etc/claude-code` or
`/Library/Application Support/ClaudeCode`; no environment override, and MDM or
server-managed policy is not read). It shares `readFilePermissions` with the Read
loader, so a present file that is unreadable, not a JSON object or has malformed
permissions fails the whole load. Callers keep the error: the server
(`WithBashPolicyError`) refuses execute, execute-file and batch before spawning,
`capy execute` refuses, the hook denies Bash and capy execute tools, and both
doctors fail their security check. Claude Code skips a broken user or project
file after its Settings Error dialog, so continuing with fewer rules would leave
its denies unenforced. `LoadReadPolicy` reads the same sources; legacy `/` denies
in managed files anchor at the project.

Deny matches on any element win across settings. In the full hook evaluator, a
policy's explicit ask wins over its allows, and an allow must cover every element;
settings retain their order. An unmatched default ask still passes through the
hook. MCP enforces denies only. Pattern syntax remains case-sensitive
`Tool(glob)` with `*` wildcards and colon syntax for command prefixes.

Each command is limited to 1 MiB, 64 active scanner frames, 4,096 executable
elements, and `8 × input bytes + 4,096` aggregate visit steps. Limit errors return
no partial result and block hook/MCP execution before spawning, including batch
preflight and commands extracted from non-shell code. Malformed unterminated
quotes/substitutions also fail evaluation. ANSI-C/localized heredoc delimiters
(`$'EOF'`/`$"EOF"`) fail closed with guidance to use ordinary quoting; their
delimiter decoding is not implemented. These are static policy checks, not a
full shell interpreter or an OS sandbox; dynamic code and non-shell extraction
retain their existing limitations.

### File Path Evaluation

`security.LoadReadPolicy` prepares one immutable policy snapshot with the selected
project, rule cwd, home, and each rule's action/settings source/anchor. MCP direct
reads (`capy_execute_file`, `capy_index`) and the store's stale-refresh deny
callback share the server snapshot. Hooks prepare rules per invocation and
return structured blocks for policy errors. The legacy exported glob loader and
matcher remain for compatibility; production file consumers use the prepared
policy.

Anchors are parsed before path cleaning: `//` means filesystem root, `~/` means
home, `/` means the source anchor (project for local/shared settings; settings
parent for user settings), and unprefixed/`./` means rule cwd. MCP uses its
selected project as rule cwd. Bare `Read` matches every file; unprefixed
basename-only rules match at any depth under cwd. Supported syntax is `*`, `**`,
`?`, and escaped literals; unsupported patterns and invalid settings fail file
admission. Missing settings remain normal.

Denies match requested, lexical and physical paths, resolving symlinks before
`..`; literal deny prefixes also resolve physically so absolute callers cannot
bypass a deny expressed through an alias. Single-slash denies keep a conservative
union of settings-relative and legacy absolute meanings with a compatibility
warning. Explicit allows cover both normalized requested and physical paths
without that legacy union or alias-prefix expansion. Ask rules are validated and
retained but never grant MCP access.

`FilePolicy.ResolveExecuteFile` resolves the execute-file path parameter once
relative to the selected project, checks Read denies, and requires component-wise
lexical and physical containment. The selected project's lexical and canonical
spellings both count as local. An external path needs one explicit allow covering
both requested and physical candidates. Unresolvable projects/targets fail
before spawning; the executor receives the checked physical absolute path. It
passes that path as request-local child environment data, so runtime string
interpolation and language-specific escaping cannot change the admitted target.
`capy_index` retains its explicit absolute-file, deny-only admission contract.

The server does not reload settings mid-session. Denied or invalid-policy stale
reads are logged and skipped while preserving cached content. There remains a
check/open replacement race (feature audit D2); this is not an OS sandbox.
Hooks select the project before loading settings and use independently validated
payload cwd for cwd-relative rules. The prepared-policy and explicit-grant rationale is recorded in
[ADR-034](adr/034-prepared-read-rules-and-execute-file-admission.md).

### SSRF Protection

`capy_fetch_and_index` rejects non-HTTP(S) URLs, then resolves each host where it
dials (`internal/server/ssrf.go`) and connects only to an address that passes
classification, so redirects and DNS rebinding are checked on every connection.
Refused: current-network, loopback, link-local (cloud metadata), RFC 1918 and
ULA private, multicast, reserved and broadcast, and every other range the IANA
special-purpose registries mark as not globally reachable — shared address space
`100.64.0.0/10` (CGNAT, Tailscale, Alibaba metadata), `192.0.0.0/24`,
benchmarking, documentation, discard-only, segment-routing and deprecated
site-local `fec0::/10`. IPv4 embedded in mapped, IPv4-compatible, well-known
NAT64 and 6to4 addresses is classified as IPv4. Local-use NAT64
`64:ff9b:1::/48`, SIIT IPv4-translated `::ffff:0:0:0/96` and `2001::/23`
(including Teredo) are refused whole; the few globally reachable service
addresses inside `192.0.0.0/24` and `2001::/23` serve no web content.

The transport never uses a proxy. Through a proxy the dial goes to the proxy's
address, never the request host, so a public proxy would forward requests to
refused hosts and a loopback or private one would refuse every fetch. Checking
the target before handing it to a proxy would not hold: the proxy resolves the
name again (rebinding) and may resolve names the client cannot. On a network that
reaches the web only through a proxy, fetch fails; when `HTTP_PROXY` or
`HTTPS_PROXY` is set, a network failure says that fetch does not use it.

### Secret Sanitization

All indexed content passes through `sanitize.StripSecrets()` which redacts:
- Provider API keys (Anthropic, GitHub, Slack, AWS, Google, npm, GitLab, DigitalOcean)
- JWTs
- Generic key=value secrets
- Assignments and JSON/YAML members of capy's own key variables (`CAPY_DB_KEY=…`, `"CAPY_VAULT_KEY": "…"`), with a quoted value taken whole
- `<private>` tag blocks

The run projection's streaming redactor (`sanitize.Stream`) recognizes the same
capy key variables together with their `=`, `:` or `":` separator, so a mention
of a name stays readable. It redacts the value as a token: a passphrase with
spaces or punctuation is hidden only up to the first such byte. The stream's
modes and `StreamVersion` are part of the run store's policy and cursors, so a
whole-line mode would need a redaction-version migration.

## Session Indexing

Session transcripts are indexed **only by the vault** (ADR-027). The standalone
`internal/session` sweep that formerly wrote `session`-kind rows into `knowledge.db`
was removed once the vault became a searchable corpus — there is no longer a second
subsystem parsing the same JSONL. The vault's extraction pipeline — a per-platform
decoder feeding the `scanner.go` consumer, operating on stored blobs with no disk
dependency (see [Vault](#vault)) — produces two index layers from each archived
session:

1. **`vault_fts`** — one row per message, for per-line `capy vault search` snippets.
2. **`vault_chunks`** / **`vault_chunks_trigram`** — overlapping turn windows
   (window 4 / overlap 1, mirroring the retired `internal/session` chunk sizing) with
   a `first_line_index` anchor back into the raw JSONL, for semantic session search
   through the shared retrieval core. Produced by `chunker.go` off the scanner's
   per-message `ScanResult`s during import, reindex, and merge.

Both layers are (re)built in the same batched, WAL-checkpointed pass and versioned by
`currentIndexVersion` (see [Search index & `index_version`](#search-index--index_version)).

## Vault

The vault (`internal/vault/`) provides verbatim, cross-project session archival with full-text search for **Claude Code and Codex CLI** sessions. It operates a separate encrypted SQLite database (`vault.db`) independent of the per-project FTS knowledge store.

### Architecture

Five layers:

1. **Storage** (`store.go`) — SQLite connection lifecycle, schema, encryption via `CAPY_VAULT_KEY`, CRUD operations. Shares the open/recovery path with the knowledge store via `internal/sqliteutil/`
2. **Decoders** (`platform.go`, `transcript_model.go`, `claude_decoder.go`, `codex_decoder.go` + `codex_types.go`/`codex_patch.go`) — one per platform; turn archived bytes into the pre-policy transcript model (below). Everything below this seam is per-platform, everything above it is platform-blind
3. **Consumers** (`scanner.go` for FTS extraction, `render.go` for `show`, `transcript.go` for the TUI) — thin policy loops over the transcript model: secret stripping (`sanitize.StripSecrets()`), truncation, FTS exclusion, collapse thresholds, labels
4. **Discovery** (`discovery.go`) — a `Discoverer` per platform: `claudeDiscoverer` walks Claude Code project directories under `config.ClaudeProjectsDir()` for JSONL files and their sidecars (subagents, tool-results); `codexDiscoverer` walks `config.CodexHome()`'s rollout roots. `DiscoverAll` runs every root that exists
5. **CLI/TUI** (`cmd/capy/vault.go` + `internal/vault/tui/`) — cobra subcommand group with interactive bubbletea interface

### Transcript model & platform decoders

Turning archived bytes into something the vault can index or display happens at
exactly one seam. A **decoder** (the `Decoder` interface in `transcript_model.go`;
`DecoderFor(Platform)` selects one) reads a session's raw JSONL and returns a
`Transcript`: session-level `Meta` (platform, the platform's own session id
`PlatformID`, explicit title and untruncated `TitleFallback`, cwd, branch, start/end
time, `ParentUUID`, source) plus an ordered `[]Entry`. Entries are Human, Assistant,
ToolResult or System, each anchored to the physical 0-based `LineIndex` it came from
(the first snapshot's line for a merged Claude progressive snapshot), so
search-to-view anchors stay physical. An Assistant entry is an **ordered** `[]Part`,
each a text part or a `ToolCall` (`Name`, a platform `Summary` such as `Bash <cmd>`,
`exec_command <cmd>` or `apply_patch <files>`, raw `Input`, and an optional
`Launch{Label, ChildUUID}` for a sub-agent spawn). Part order is load-bearing: the
FTS row text and the `show` arrow lines interleave text and calls in block order. A
ToolResult carries the resolved `CallName`/`CallSummary` (decoders correlate call ids
themselves), the verbatim `Body`, and an optional unified `Diff`. A System entry may
be `SearchOnly` — indexed but never displayed, the pre-existing attachment asymmetry
kept deliberately.

Decoders are **pure and pre-policy**: no secret stripping, truncation, exclusion or
collapse. `claude_decoder.go` owns type inference from `message.role`,
progressive-snapshot merge by `message.id`, `queued_command` normalization,
`pr-link`/`away_summary` system text, `<system-reminder>` stripping and
`toolUseResult.structuredPatch` → `Diff`; `codex_decoder.go` is described under
[Codex sessions](#codex-sessions). Contract details consumers rely on: an empty
Human/Assistant/System entry is not emitted, a ToolResult with an empty body **is**;
the Claude title fallback is the plain-string-only rule, computed as
`Meta.TitleFallback` so the scanner never sees Claude content shapes. The stored
title is `sanitize(explicit)`, else `truncate(sanitize(fallback), 120)`. Malformed
physical lines are logged and skipped, with one narrow Claude recovery: when a
torn record is followed without a newline by a complete canonical
`{"parentUuid":...}` record, the decoder discards the torn prefix, keeps the valid
suffix at the same physical `LineIndex`, and logs the recovery. It never attempts
to reconstruct the incomplete prefix.

The three former readers are now thin **consumers** over `[]Entry` and own every
policy. `ScanTranscript` (`scanner.go`, behind `ScanSession(platform, r)`) applies
`ftsExcludedResult`, `sanitize.StripSecrets`, the call-summary prefix and the
head/tail bound, and composes an assistant row from its parts in order (a tool-only
assistant entry is still a row). `displayMessages` (`render.go`, behind
`RenderText(platform, raw)` / `RenderMarkdown`) renders verbatim, collapses
`excludedResultTools` results to a marker and skips `SearchOnly`. `transcriptMessages`
(`transcript.go`, behind `ParseTranscript(platform, raw, subagentIDs)`) adds the
collapse thresholds, diff markers and launch markers and marks a launch marker with a
`ChildUUID` as `Openable`. Both display consumers share `decodeForDisplay`; a
platform-dispatch failure there is logged at warn and yields empty output rather than
a silent Claude default. `ScanSubagent` stays Claude-only (sidecars are a Claude
concept). A new line type is therefore handled **once**, in its decoder — the old
"three parsers must stay in sync" convention is retired.

**Platform dispatch.** `Platform` (`platform.go`) is a string type over a closed
constant set (`PlatformClaudeCode` = `claude-code`, `PlatformCodex` = `codex`)
validated in Go by `ParsePlatform`; there is deliberately **no SQL `CHECK`**, so a
third platform is a constant, not a migration. Import stamps the platform the
discoverer walked into `vault_sessions.platform` and never sniffs; reindex, merge,
show, the TUI, restore and resume dispatch on the stored column.
`DetectFormat(firstLine)` is Codex-positive only (`type == "session_meta"` with an
object payload ⇒ Codex, any other JSON object ⇒ Claude, non-JSON ⇒
`ErrUndetectableFormat`) and is consulted in exactly one situation — a stored value
that is **present but unrecognized** (`resolveStoredPlatform`, shared by merge and
reindex): reindex rebuilds with the sniffed platform, warns, and does **not** rewrite
the column (the FTS-only path, ADR-025); merge stores the resolved value; an
undetectable blob is a per-session error, never Claude by default. An **absent**
column (a pre-0006 merge source) is Claude, unsniffed — 8.8 % of real Claude sessions
open with a `file-history-snapshot` line that a "Claude-shaped keys" test would
reject. The zero-value convention is asymmetric on purpose: an empty in-memory
`Platform` is Claude on both sides (`writePlatform` on write, `Platform.OrClaude()` at
display dispatch — every pre-0006 caller and fixture builds a `Session` without the
field), while `DecoderFor("")` fails with `ErrUnknownPlatform`. Never loosen the
decoder seam to absorb a zero value. `OrClaude` maps **only** the empty value: a
surface that acts on a row (`restore`, and `resume` through the same `restoreTarget`)
resolves the stored value with `ResolveSessionPlatform` — empty ⇒ Claude, recognized
⇒ itself, corrupted ⇒ the same sniff-with-warning, undetectable ⇒ an error before
anything is written — because defaulting a corrupted Codex row to Claude would
restore its rollout under the Claude projects tree.

"Any other JSON object is Claude" is safe only because **every new platform constant
is a reader-version bump** (see [Reader version](#reader-version-min_reader_version)):
a vault holding a third platform's rows is refused at open by a binary that lacks the
constant, so an unrecognized value can only be a corrupted or hand-edited row.
`platform_test.go` pairs each constant with its `readerVersion*` and fails on an
unpaired one. A third agent CLI is one `Discoverer`, one `Decoder`, one constant and
that bump.

**Refactor gate.** The Claude output of all four public readers is byte-identical to
the pre-model readers. `golden_test.go` pins one case per former `switch` arm
(`testdata/golden/`; regenerate only with `-update` in a deliberate commit),
`testdata/golden/DIVERGENCES.md` maps every behavioral divergence between the old
readers to a model field or a consumer policy, and `parity_canary_test.go` (gated on
`CAPY_VAULT_PARITY_BASELINE`) digests the real local corpus. `currentIndexVersion`
was **not** bumped — Claude extraction did not change.

Rationale and rejected alternatives: [ADR-031](adr/031-transcript-model-seam-and-multi-platform-vault.md).

### Schema

```sql
vault_sessions   — one row per session: metadata, raw JSONL blob, encoding
                   ('raw'|'zstd', NULL on legacy rows = raw); platform (NOT NULL,
                   DEFAULT 'claude-code'; allowed 'claude-code' | 'codex', validated
                   in Go, no CHECK) and
                   nullable parent_uuid (no FK; migration 0006 — see Codex sessions).
                   claude_project_dir is the platform LOCATION HINT: mangled project
                   dir for Claude, relative rollout path under $CODEX_HOME for Codex.
                   idx_sessions_parent lives in migration 0006 only, never schemaSQL
vault_files      — associated files (subagents, tool-results), CASCADE on session
                   delete; same encoding column
vault_fts        — FTS5 virtual table, one row per message, Porter tokenizer
                   (tool_result rows tagged with their call summary; Read/NotebookRead
                    and Edit/Write result bodies excluded — see scanner.go ftsExcludedResult)
vault_chunks     — FTS5 virtual table (Porter), one row per overlapping turn window;
                   title + content_text indexed, first_line_index UNINDEXED anchor
vault_chunks_trigram — FTS5 virtual table (trigram), mirrors vault_chunks for substring
                   search; both feed the shared retrieval core (migration 0004, ADR-028)
vault_session_names — capy-owned custom titles, one row per session ever renamed or
                   cleared: session_uuid PK → vault_sessions (CASCADE), custom_title
                   (NULL = clear tombstone, never empty), renamed_at_ns, machine_id
                   (migration 0005; see Session names below)
vault_session_projects — capy-owned project labels: session_uuid PK →
		   vault_sessions (CASCADE), custom_project (NULL = clear,
		   never empty), updated_at_ns, machine_id (migration 0007)
vault_session_deletions — retained (session_uuid, effective_project) pairs,
                   composite PK independent of vault_sessions (migration 0008)
vault_meta       — key-value store; holds min_reader_version (the forward-compat
                   marker: 2 = zstd blobs, 3 = non-Claude rows, 4 = deletion records)
vault_migrations — migration tracking (by-name); migration runner lives in migrations.go
```

### Blob compression & storage encoding

Session transcripts and sidecar files are stored zstd-compressed at the blob seam
(`codec.go`: one shared `*zstd.Encoder`/`*zstd.Decoder`, `EncodeAll`/`DecodeAll` —
thread-safe and reentrant). The per-row `encoding` column is **authoritative**:
`encodeBlob` returns `'zstd'` when compression shrinks the input, else `'raw'`;
`decodeBlob` switches on the stored column. There is **no magic-byte auto-detection**
— `vault_files.raw_content` holds arbitrary sidecar bytes (screenshots, build logs,
already-compressed files) that could collide with the zstd frame magic, so the
column, not the bytes, decides. Legacy rows (`encoding IS NULL`) read as raw.
Set `CAPY_VAULT_NO_COMPRESS` to force `'raw'` writes.

`content_hash`, `size_bytes`, and the FTS text are all computed on the
**uncompressed** bytes, so dedup, the larger-wins merge rule, and search are
byte-for-byte unchanged — compression is purely a storage encoding.

The first `'zstd'` write stamps `vault_meta.min_reader_version = "2"` (see
[Reader version](#reader-version-min_reader_version)). `capy vault compact` rewrites
legacy (`NULL`) rows through the codec and `VACUUM`s to reclaim the freed pages
(SQLite never shrinks the file on its own). Full rationale: the vault v2 design doc
and the `kk:arch-decisions` note (the explicit `encoding` column supersedes an
earlier magic-byte design).

### Reader version (`min_reader_version`)

`openDB` and `MergeFrom` refuse vaults requiring more than `supportedReaderVersion` (4). Each transaction raises `vault_meta.min_reader_version` only as far as its writes require. Later writes preserve the high-water mark.

| Milestone in `codec.go` | First write requiring it |
| --- | --- |
| `readerVersionZstd = 2` | A compressed blob, including one written by `compact`. |
| `readerVersionPlatform = 3` | A non-Claude session. Platform-blind readers would restore Codex rows under the Claude directory or decode them as Claude during merge. Each new platform requires its own reader milestone. |
| `readerVersionSessionDeletions = 4` | A locally recorded or received UUID/project deletion pair. Migration 0008 alone preserves the previous requirement. |

The version check runs on open. Upgrade and restart every writer attached to a shared vault before the first remembered deletion or merge carrying one. An already-open connection or a binary predating the gate can still perform incompatible writes. [Operator rollout](reference/vault.md#delete-a-session)

### Search index & `index_version`

`vault_fts` holds one row per message — `user` (human turns), `assistant`, `tool`
(tool_result output), and `system`. Tool-result rows are tagged with their
originating call summary (e.g. `Bash <cmd>`), correlated by `tool_use_id`. Result
bodies for tools matched by `scanner.go`'s `ftsExcludedResult` are **excluded from
the index**. That predicate is the union of two sets: `excludedResultTools` (`Read`,
`NotebookRead` — file/cell-content dumps) and `diffResultTools` (`Edit`, `Write`, and
Codex's `apply_patch` — whose body is just a one-line success string; the real change
is the diff — Claude's sibling `toolUseResult.structuredPatch`, Codex's
`*** Begin Patch` call input — never the indexable result body). Both are noise for
conversation search. Codex `exec_command` file dumps (`cat`, `sed -n`) have no
Read-analog exclusion: no tool name distinguishes a read from any other shell
command, so they are indexed like a large `Bash` output, bounded by the head/tail cap. The call itself stays
searchable on the assistant row, and `raw_jsonl` keeps the body for `show`/restore
(it is collapsed only in the *rendered* view — see
[Tool-result display](#tool-result-display-show-vs---tui)).

The extraction logic is **versioned**. `currentIndexVersion` (a constant in
`store.go`) stamps the indexer; every session row records the `index_version` it
was indexed at. Changing what `scanner.go` extracts (including the exclusion set)
makes existing rows stale, so:

- **Bump `currentIndexVersion`** when the change ships across a *released* boundary
  — a vault written by an older release must be detected as stale.
- **Redefine the version in place** (no bump) when the change is still unreleased
  and no shipped/durable vault holds that version yet — a single reindex already
  yields the complete result, so a bump would only force a redundant second pass.
- To stop indexing a tool's result body, add its name to `excludedResultTools`
  (also collapses it in every display) or `diffResultTools` (FTS-excluded but the
  display stays special — see [Tool-result display](#tool-result-display-show-vs---tui)).
  The same bump rule applies to either.

Version 5 adds the Claude torn-line suffix recovery above. Older indexes can lack
an otherwise complete trailing user turn, so this decoder-layer extraction change
also requires a rebuild even though `scanner.go` itself is unchanged.

Stale sessions are upgraded two ways, both rewriting **only** the FTS rows (never
the `raw_jsonl` blob): `capy vault reindex` rebuilds every session below
`currentIndexVersion` from the stored blob (so it reaches sessions already deleted
from disk), and a normal `capy vault import` opportunistically rebuilds an on-disk
session whose content is unchanged but whose index is stale. `capy vault stats`
prints the current version and how many sessions are still below it (the reindex
backlog).

Full rationale and the rejected alternatives: [ADR-025](adr/025-vault-index-version-and-reindex.md).

### Session brief

`capy vault brief` and the `capy_vault_brief` MCP tool share one reader
(`brief.go`, `VaultStore.ReadBrief`) and one renderer (`brief_render.go`,
`RenderBrief`). The reader bypasses `getDB`, which creates, migrates and may back
up a corrupt file. Each call stats the path (an absent vault stays absent), then
opens its own connection with `sqliteutil.EncryptedDSN` + `mode=ro` and a 50 ms
busy timeout through `OpenWithCanary`. Ordinary WAL locking (not `immutable=1`)
keeps committed WAL frames visible. The server handler (`tool_vault_brief.go`)
uses `getVault()` only for opt-in and the selected path, never the lazy writer.

Everything after the open happens in one read transaction under a two-second
deadline. The first statement reads `sqlite_master` to pin the snapshot. The
reader then checks `min_reader_version` and the required tables and columns,
using the migration ledger to tell an outdated predecessor from an inconsistent
layout. Lookup applies the project scope first, prefers an exact ID
(see `preferExactSession`, [ADR-038](adr/038-complete-session-id-wins-over-prefix.md)),
then takes at most two prefix matches to establish ambiguity without a count.
Metadata uses the same effective title and project precedence as the rest of
the vault. The exchange comes from one ordered scan of the session's
main-transcript `user`/`assistant` rows in `vault_fts`, folded with constant
state, then at most three body reads by rowid. Every displayed text field is
read only up to 64 KiB (`length(CAST(… AS BLOB))` guards in SQL) and omitted
whole beyond that, so the brief never redacts a value it clipped itself. Text
the indexer already shortened (for example long agent prompts) is redacted as
stored. An oversized or unrecognized stored platform is reported as an
incompatible archive. `TestReadBrief_OneSnapshotAcrossWriterCommit` commits a
writer change after resolution, before the metadata read, to pin the
single-snapshot contract.

`session_uuid` remains `UNINDEXED` in FTS5. To avoid scanning unrelated messages
([#176](https://github.com/serpro69/capy/issues/176)), `schemaSQL` creates a
partial B-tree index on the [FTS5 content table](https://sqlite.org/fts5.html#the_table_contents_content_table).
`idx_vault_fts_session` indexes `c1` (session ID) for rows with empty `c2`
(subagent ID) and a user or assistant role in `c6`. SQLite maintains it as
messages change. The reader checks those column positions, looks up candidate
rowids by session and verifies session, subagent and role on `vault_fts` itself.
An older vault still permits a read-only scan until the next ordinary open
builds the index. `TestReadBrief_SessionLookupPlan` checks both fresh and
upgraded vaults. Set `CAPY_VAULT_BRIEF_WORKLOAD=1` to time encrypted reads
of a 100,000-message vault in `TestBriefWorkload`.

The renderer redacts, escapes and then clips every field so the finished text, including
its final newline, fits in 4,096 bytes. Keyword-search vault hits
(`renderVaultHit`) offer the brief on eligible main-transcript hits with a fixed
instruction line. [Design](feat/done/vault-session-brief/design.md)

### Session names & the effective title

`vault_sessions.title` is **imported** metadata — derived by `scanner.go` from the
last `ai-title` record (else the first significant user prompt) and rewritten by the
same insert/replace path whenever a larger transcript arrives. A user-chosen name has
a different owner and lifecycle, so it lives in its own table, `vault_session_names`
(`session_name.go`; migration `0005_session_names`, whose DDL is shared with
`schemaSQL` so fresh and migrated vaults cannot drift). The rename feature never
writes `vault_sessions.title`, and import, `reindex`, `compact`, and `rekey` never
touch `vault_session_names` — a name row simply persists beside whatever the imported
title becomes. Deleting a session cascades its name row.

A row is *state*, not history: a non-NULL `custom_title` is the active override and
NULL is an explicit **clear tombstone**, so merge can tell "never named here" from
"deliberately cleared". The column is never the empty string — `NormalizeSessionName`
rejects an empty rename and merge normalizes an empty source value to a tombstone.

**Precedence lives in exactly one place**: `Session.EffectiveTitle()` (custom title
when present, else imported). Reads select both columns through one `LEFT JOIN`
fragment (`sessionMetaJoin`) and resolve in Go — deliberately no SQL-side `COALESCE`,
so the two layers cannot drift. `GetSession`, `ListSessions`, ambiguous-prefix
candidates, per-line `Search`, chunk `SearchChunks` (`SearchResult.Title`), the CLI,
the MCP result mapping, and every TUI model consume that one resolver. `MATCH`,
BM25/RRF, snippets, and the indexed columns are untouched, and `currentIndexVersion`
is **not** bumped — extraction and indexed content did not change.

**Normalization** (`NormalizeSessionName`, shared by CLI and TUI; strictly in this
order): trim → `sanitize.StripSecrets` → reject empty → reject invalid UTF-8 →
reject control characters → reject more than 120 code points (measured *after*
redaction, since redaction changes length). A name matching a credential pattern is
therefore stored redacted — the same invariant search snippets already keep.

**Local writes** (`RenameSession` → `renameSessionAt`) resolve the UUID prefix
(literally — `LIKE` metacharacters are escaped) and upsert inside one
`BeginImmediateContext` transaction, so a concurrent delete cannot orphan a row. The
stored timestamp is `max(now.UnixNano(), stored renamed_at_ns + 1)`: an explicit local
action is always newer than the state it edits, even across a backward clock step.
`machine_id` is `MachineID()`. This bump applies to local operations only — merge
writes a winning source tuple verbatim (see Archival Paths).

**Name lookup** (`ListOptions.Name` → `vault list --name`; the TUI `f` filter) is a
literal, case-insensitive substring over the *effective* title, folded in Go with
`ContainsFold` (`strings.ToLower` on both sides) because SQLite's `lower()`/`NOCASE`
fold ASCII only. The project predicate stays in SQL; the name predicate and `Limit`
are applied in Go **after** title resolution (a SQL `LIMIT` would pre-truncate the
candidates). Name terms are deliberately not part of transcript or chunk FTS.

Rationale and rejected alternatives: [ADR-030](adr/030-vault-session-names-and-latest-wins-merge.md).

### Session project assignments

`session_project.go` owns local project edits beside the imported
`vault_sessions.project_path`. `SetSessionProject` resolves a literal UUID prefix
and writes `vault_session_projects` within one immediate transaction. Its local
clock advances as `max(now, previous + 1)` with an explicit overflow error,
independently of title edits. Fresh schema and migration `0007_session_projects`
share the table DDL. No row means never edited; a NULL override is a clear
tombstone. Session deletion cascades either state.

`Session.ProjectOverride` travels through the shared metadata projection and
`EffectiveProject()` returns the override or latest imported path. Title and
project labels share normalization, with field-specific error messages. Local
set/clear preserves transcript bytes, sidecars, imported metadata, FTS/chunk rows
and index versions; it neither reindexes nor changes the reader-version marker.

`ListSessions` applies a shared effective-project SQL expression
(`COALESCE(p.custom_project, s.project_path)`) and an escaped, bound LIKE predicate
before LIMIT. SQL and Go precedence are tested together for absent, overridden,
path-equal and cleared state. With a title filter, the existing Go-side title
predicate still runs before the limit. These reads use the one-to-one metadata
join and never decode transcript blobs.

Per-line `Search` joins project metadata once and applies `projectScopePredicate`
before `ORDER BY rank LIMIT`. `SearchOptions.Project` selects the effective
project; `ProjectPath` selects only the imported path for implicit filesystem
scope. Supplying both is an error, including for an empty transcript query.
`SearchResult.Project` and `Session.EffectiveProject()` share the Go resolver;
`CustomProject` preserves display provenance, and `ProjectPath` stays imported.
Project words never enter MATCH; titles, snippets, ranking and navigation anchors
remain unchanged for equivalent candidate sets.

CLI browsing and per-line search display the effective project; override
provenance keeps custom labels literal even when they equal an imported path. Show/delete details retain
the original path separately when different. List/search JSON expose both `project`
(effective) and `project_path` (imported); raw show JSON is unchanged.

`SearchChunks` uses the same scope predicate in `CorpusConfig.FilterSQL` for both
porter and trigram queries, before their candidate limits. Its one-to-one project
join carries the nullable override through `chunkMeta`; the shared Go resolver
populates `SearchResult.Project` without changing imported `ProjectPath`, indexed
content, rank inputs, or navigation metadata.

Both MCP search handlers resolve request scope with `vaultProjectScope`: widening
(`all_projects` or exact `project: "*"`) first, then a non-empty explicit effective
project, otherwise the server directory as raw `ProjectPath`. The helper never
changes `Server.projectDir`. `renderVaultHit` displays the resolved project
literally for both MCP search tools.

Federated `capy_search` uses `HasSessionsInProject` for its empty-knowledge-store
preflight. This metadata-only `SELECT EXISTS` uses `projectScopePredicate`, with
the same effective/raw scope passed to `SearchChunks`. It neither reads transcript
blobs nor requires indexed chunks. Statistics remain the source of backlog hints,
but do not determine availability. A failed existence query is reported once
in-band and leaves both search passes enabled; only a definitive empty scope can
trigger the empty-KB guide. Knowledge scoping, source filters and kind selection
retain their existing behavior.

`Stats` preserves `VaultStats.ByProject` as the raw-path aggregation and adds
`ByEffectiveProject` with `EffectiveProjectStat.Project`/`Count`. The additional
metadata-only query joins project state once and groups by the shared effective
expression, ordered by count descending then exact project value. Case-distinct
values stay separate, and each session (including children) contributes once to
each breakdown. No transcript decoding or per-session query is involved.
Ordinary `vault stats` prints these effective groups literally. JSON retains
`projects` (`project_path`/`count`) and adds `project_groups` (`project`/`count`),
with empty arrays for an empty vault. Platform and child counts remain unchanged.

Merge feature-detects `vault_session_projects` without migrating the source.
Filtered source enumeration reads only UUID/path/override metadata, normalizes
foreign empty or whitespace-only overrides to clear, then uses an ASCII-only
literal substring matcher. It closes the cursor before loading any transcript.
Unfiltered enumeration stays UUID-only; legacy sources use imported paths.

Project reconciliation orders `(updated_at_ns, machine_id, value)` independently
of titles, with non-null values beating null at equal clock/writer tuples and
bytewise ordering between values. Winning tuples are stored verbatim. The
metadata-only branches reconcile both fields in one immediate transaction;
`SessionWrite.Project` carries project state alongside titles for new/replaced
transcripts. A failure rolls back both fields and any transcript write. Dry runs
project the same winners, and successful writes report committed metadata through
a metadata-only read. `ImportedSession.ProjectPath` remains imported;
`Project`/`CustomProject` carry the effective value and display provenance.
Disk-import discovery and reports retain physical paths.

TUI `Options.Project` carries the CLI list/search effective-project scope into
the initial read, every list refresh/child toggle and live search. The local `f`
finder uses `EffectiveProject()` alongside the existing Unicode-folded title/UUID
operands. List/search/viewer projections preserve literal labels; a differing
original path gets a separate viewer row with reserved height. Metadata rows are
bounded in terminal display cells.

The root TUI editor distinguishes title and project targets. `ctrl+g` routes
before list/search inputs but after an already open editor. Entry reads the
selected session's authoritative metadata, prefills only the override, and
reserves a separate original-path row. `SetSessionProject` runs as a Bubble Tea
command with the program context; the store owns normalization and length
validation, with no preceding input truncation. Pending writes consume duplicate
submissions. Failures retain the editor text; successful writes refresh viewer
metadata and independently refresh the scoped list and search. Search sequence
IDs invalidate older results, including when a list reload fails, and refresh
failures explicitly report that the write succeeded. Height-only viewer layout
changes preserve offsets within messages; suspended parent frames stay untouched.
Encrypted maintenance tests preserve override and tombstone tuples through a
larger disk import, forced reindex, legacy-blob compaction and backup-API rekey.
They independently verify title state, latest imported paths, archive/sidecar
bytes, hash and size. CLI regression coverage launches a stub Claude from the
imported directory even when a custom label names another existing directory.
Invalid compressed-blob fixtures prove list, stats, availability and both search
paths resolve metadata without decoding archive blobs. The repeatable
`BenchmarkSessionProjectMetadata` measures those public operations over 10,000
sessions with and without overrides; it adds no production query or index.

The [design](feat/done/vault-project-names/design.md) defines the complete contract;
[Task 10](feat/done/vault-project-names/tasks.md#task-10-maintenance-documentation-and-final-verification)
records maintenance, scale measurements and full-feature verification.

### Tool-result display (`show` vs `--tui`)

`raw_jsonl` is always stored verbatim, so `vault show --format json` and `restore`
are byte-faithful. Three **display/index surfaces** decide how a `tool_result` body
is *presented*. Two tool sets steer them (the readers live in different files, so the
coupling is non-obvious):

| Surface | Consumer | Dump tool (`excludedResultTools`: Read/NotebookRead) | Diff tool (`diffResultTools`: Edit/Write/apply_patch) | Large other (e.g. a big `Bash` log) |
|---------|----------|------------------------------------------------------|-------------------------------------------------------|-------------------------------------|
| FTS index | `scanner.go` `ScanTranscript` (via `ftsExcludedResult`) | body excluded | body excluded | indexed (head/tail truncated) |
| `vault show` (pager) | `render.go` `displayMessages` | one-line "output omitted" marker | **unchanged — verbatim success body** | full inline |
| `vault show --tui` (viewer) | `transcript.go` `transcriptMessages` / `viewerToolMessage` | collapse-then-open marker (raw body) | collapse-then-open marker (**reconstructed diff**) | collapse-then-open marker if over threshold |

`excludedResultTools` (Read/NotebookRead) drives all three surfaces identically —
their body is a file/cell dump, so it is dropped from search, collapsed to a
one-liner in `show`, and a collapsible marker in the TUI. `diffResultTools`
(Edit/Write/apply_patch) shares only the **FTS** column (both sets feed `ftsExcludedResult`);
its display is **deliberately decoupled** (vault v2 § Addenda A3): plain `show` keeps
the verbatim one-line success body (collapsing it would hide nothing useful), while
the TUI collapses to a marker that expands to a **colored unified diff**.

The diff isn't in the result body (which is the success string). The **decoder**
fills the result entry's `Diff`: the Claude decoder from the sibling top-level JSONL field
`toolUseResult.structuredPatch` via `diff.go`'s `diffBodyFromToolResult`, the Codex
decoder as a fallback from the matching `apply_patch` call's `*** Begin Patch`
input via `codex_patch.go`'s `codexPatchToDiff`, only with decoded success evidence
and no structured edit event superseding it. This is recorded outcome evidence,
not verification of the live filesystem. Both produce unified-diff *text*
(kept in package `vault`); `viewerToolMessage` (`transcript.go`) turns a `Diff` into
the marker (a `Diff` wins over an empty body), and the `tui` package owns the *color*
(`render.go` `renderDiffBody`: `+` green / `-` red / `@@` cyan), which bypasses the
`renderMarkdownBody`/glamour path so a diff is never markdown-mangled. The marker
shows a `(+a −b)` stat instead of a line count. A diff tool whose result carries no
diff falls back to the plain success body. To extend the diff-view to another tool
(e.g. `MultiEdit`), add it to `diffResultTools`. The FTS exclusion is versioned
(above); the two display paths are not.

The TUI adds one display-only behavior beyond the shared set (vault v2 § Addenda
A1): **any** large result collapses, not just excluded ones —
`overCollapseThreshold` (>20 lines or >2000 bytes; constants in `transcript.go`).
`vault show` and the FTS index ignore these viewer thresholds.

**Codex structured edits and inputs.** `codex_changes.go` normalizes legacy
`patch_apply_end` and paginated `item_completed/FileChange` into `EntryFileChange`
with a `FileChangeSet`. These independent event entries retain their physical
line and do not close the assistant call-attachment window. Adapters preserve
recorded content, optional destinations, stdout/stderr and diagnostics, sort paths
once, and validate unified-hunk ranges. Missing data differs from an explicit
empty file or zero-change move. Both scanner and export consumers explicitly
skip this entry kind; they also ignore `ToolCall.CodeText` and result associations.

Nonempty operation IDs deduplicate equal normalized evidence at its first line.
Conflicting duplicates become unconfirmed; empty IDs remain independent. Only
unique direct `apply_patch` call/result IDs equal to the event ID associate through
`Entry.FileChangeID`. Nested exec IDs are independent. Repeated response IDs or
contradictory explicit result exit codes make the edit unconfirmed. A recognized
failed/unconfirmed event cannot be bypassed by the successful input fallback.
Maps are built once; result composition does not rescan the transcript.

`transcript_changes.go` composes one collapsed `RoleTool` group per canonical
event, shortening paths lexically against archived `Meta.CWD`. Completed groups
show sorted add/delete/update/move sections and exact counts; partial groups say
`diff incomplete` without partial aggregate totals. Failed, declined and
unconfirmed groups show reported paths and diagnostics without candidate hunks.
An associated completed event plus `Entry.ReportedSuccess` forces a nonempty
result body into `apply_patch · output`, headed `Tool result`. Other results keep
their normal size-based policy. The [viewer guide](../README.md#codex-edits-and-executable-inputs)
lists exact state labels and headings.

`transcript_inputs.go` discloses Codex `ToolCall.CodeText` over the same strict
20-line/2,000-byte thresholds. Shared input and summary fields stay intact.
The assistant remains one body with ordered `→ exec · input` placeholders;
input and launch markers follow in call-part order. Exact response call IDs map
correlated results to `exec · output`. The complete input is a `RoleTool` body
headed `Tool input`, using the existing tool target/frame and Markdown bypass.
`TranscriptMessage.Heading` is honored by normal and find rendering.

Only the owning body receives `SourceAnchor`. Within the latest source-line
group at or before a global hit, `rowForLine` prefers that body; unmarked groups
keep the last-message rule. The group is found before filtering. A hidden one is
revealed if the line is its own. A record the viewer omits lands on an earlier group
and reveals nothing. Local find and return retain ordinal/byte identities,
and all composed bodies join the immutable find corpus once. Copy includes the
full selected body; raw view still opens the containing archive. Both build
variants use the same policy. No stored bytes, schema, reader/index version,
global FTS output or text/Markdown export changed, so reopening existing archives
needs no reimport/reindex. Frozen synthetic outputs and the real-corpus digest
gate establish this compatibility; see the [feature verification](feat/done/codex-vault-viewer/verification.md).

A collapsed result renders as a **focusable openable marker**, the same `]`/`[` +
`enter` mechanism subagent launch points use. Markers are *role-dispatched* at the
open seam: a subagent marker opens a sidecar transcript by id (`openSubagent`,
using files already loaded by the root), whereas a collapsed `tool_result` body is inline in `raw_jsonl`, so it
opens a distinct in-memory target (`openInlineContent`, rendering the body carried
on `TranscriptMessage.Body`); both return with `esc`/`q`. An Edit/Write diff uses
that **same** inline target — only the render differs: `TranscriptMessage.Diff`
routes it through `renderDiffBody` instead of the plain word-wrap. A sub-agent
marker whose `TranscriptMessage.ChildUUID` is set (a Codex child) names a *session*,
not a sidecar, and the viewer owns no store handle — so `openFocusedMarker` returns
`openChildAction(uuid)` and the root `Model` (`app.go`) loads the child through
`dataStore`, pushes the current viewer onto `viewerStack` as a `viewerFrame`, and pops
it on back navigation, restoring its search and reading position (an unarchived child is a transient status line, not an
error). To add a new openable kind, touch the marker branches of `layoutTranscript`
and `isMarker` (`render.go`), its place in the filter and in tool groups
(`readerPrefs.shows`, `isToolActivity` in `visibility.go`) and `openFocusedMarker`'s
role switch (`viewer.go`).
`transcriptMessages` is TUI-only and kept separate from `displayMessages` precisely so
a viewer-only change cannot perturb the static `show` output.

**Transcript text is untrusted on a terminal.** A transcript holds whatever the
session read: tool output, fetched pages, file contents, and titles derived from
them. lipgloss, the bubbles viewport and bubbletea's renderer all write escape
sequences in a view's content to the terminal unchanged, and so does a plain
`fmt.Print`. Two helpers in `internal/terminal` make control characters visible
instead: `EscapeText` for multi-line bodies (keeps newline and tab, drops a
carriage return that ends a line, writes ESC as `\x1b`) and `EscapeField` for
single-line metadata. Neither removes anything, so colour codes in tool output
show as text. They are applied where text becomes output, not in the model:

- TUI: `wrapBody` (every body and diff row), `renderMarkdownBody` (before
  glamour), `singleLine`
  (marker labels and headings), `oneLine` (titles, snippets, status),
  `shortID`, `displayPath` and the project helpers. The parsed messages keep the
  archived text, which copy and find use; find and the raw view escape in their
  own renderers (`findGlyph`, `rawDisplayText`).
- The Markdown renderer decodes character references after input
  escaping. `renderMarkdownBody` falls back to escaped source for
  control-producing numeric references, also one that the renderer would join
  from pieces inside a strikethrough (`joinsControl`). `safeMarkdownOutput` checks the complete styled result
  before splitting it into rows. Only numeric SGR codes, tabs and line breaks
  may accompany printable text. Clipboard writes go through `requestCopy`,
  which checks stderr independently of stdout before sending OSC-52.
- CLI: `renderShow` escapes the complete rendered text for both `text` and
  `markdown`; table cells and report lines go through `EscapeField`, mostly
  inside `shortUUID`, `displayPath`, `oneLine` and the project helpers.
  `show --format json` stays the verbatim export when stdout is a pipe or a
  file, and is escaped when stdout is a terminal.
- `vault.RenderText` / `RenderMarkdown` return control characters as archived;
  a new caller that writes their result to a terminal must escape it.

Restore skips a sidecar whose stored name contains a control character.

**Viewer invariant — one rendered row is exactly one window line.**
`layoutTranscript` builds a slice of rows, and the window (`readerViewport`) paints
the ones it holds. Scroll bounds, `msgRowStart`, `rowForMarker`, `rowForLine` and
`lineForRow` all count rows, so they hold only while no row carries a newline. Body
rows are safe: `wrapBody` and `renderDiffBody` split per line. A **marker** label can
contain newlines (a subagent launch label falls back to the multi-line Task
`prompt`), so marker rows are flattened through `singleLine` (`render.go`). A
multi-line row silently shifts every later row below its recorded position. The
symptom is `]`/`[` scrolling the focused marker off-screen (regressed once, June
2026). Any new producer of rows must emit single-line rows.

### Codex sessions

**Discovery.** `codexDiscoverer` (`discovery.go`) walks `$CODEX_HOME/sessions` and
then `$CODEX_HOME/archived_sessions` (`config.CodexHome()`, honoring `CODEX_HOME`,
default `~/.codex`; depth-bounded by `codexRolloutMaxDepth`) for regular files named
`rollout-<local ts>-<uuid>[_<rollout_id>].jsonl[.zst]` (`parseRolloutFilename`;
unparseable names warn and skip). Roots are visited in that fixed order and sorted
within each root only, so an active copy of a thread always precedes its archived
copy. Each survivor costs one bounded first-line read (`readRolloutFirstLine` — a
streaming zstd reader for `.zst`, never a whole-frame decode) to pick up
`session_meta.cwd` as the `ProjectPath` hint. `CodexDiscoverOptions.Skip` is
evaluated from directory metadata **before** the open, so the sweep's already-archived
predicate keeps unchanged files unopened. A `_<rollout_id>` **revert variant**
(Codex `thread/revert`) is recognized and skipped with a warning — v1 does not
archive them, divergent files are not orderable by size — and counted in
`DiscoveryReport.SkippedRevertVariants`, which `import` and the sweep log print.
`DiscoverAll(opts, only...)` walks every platform root that exists;
`DiscoverSessionsReport(root)` autodetects a Claude or Codex layout for `--source`.
`HasCodexRolloutRoot` is the existence probe the sweep and `doctor` share.

**Identity and location.** The row key is the **filename uuid** (what Codex's own
DB-less resume scans for); `session_meta.id` (`Meta.PlatformID`) is informational and
a mismatch logs a warning. `claude_project_dir` keeps its name and generalizes to
**the platform location hint**: the mangled project dir for Claude, the
slash-separated rollout path relative to `$CODEX_HOME` with `.zst` stripped for Codex
(the only faithful way to restore a local-time filename). Codex archive/unarchive is
a move, so the first same-hash sighting of a Codex uuid at a different path performs
a metadata-only `UpdateLocationHint` (its own immediate transaction, gated on
`PlatformCodex` — a Claude hint is never touched) and reports `updated` — **only if
nothing still exists at the stored hint** (`codexRolloutPresent` stats the plain file
and its `.zst` twin under `SessionFile.Root`, the home the walker was given). With
both copies on disk the file in hand is a lingering duplicate and is `skipped`,
whichever copy import happens to see: the sweep's skip predicate drops the copy at
the stored hint unopened, so discovery order alone would have flipped the hint on
every start. The hint follows the file once the old location is empty. Import keeps
an in-run map of every uuid it has seen so two files for one thread in one run never
collide on the primary key (`SessionDigest` sees only committed state). `.zst`
rollouts are decompressed before hashing: `raw_jsonl`, `content_hash` and
`size_bytes` are always the plain JSONL bytes. The zero-message exclusion is
unchanged — a rollout aborted before the model answered (`task_started` then
`turn_aborted`) reports `excluded`, at debug, like an empty Claude session.

**Sub-agents.** Codex writes each spawned agent as its own rollout, and the vault
mirrors that: a child is its own row with `parent_uuid` from its `session_meta`
(lifted `parent_thread_id` or `source.subagent.thread_spawn`). The link has no
foreign key, so a child may arrive before its parent and survive its deletion.
The zero value of `ListOptions` selects roots. `IncludeChildren` selects all rows
and `ChildrenOnly` selects rows with a parent UUID, including orphans. The store
and CLI reject both options together. Children are listed in the parent's
`show` header (`Children`) and opened from the parent's
launch markers in the TUI (see [Tool-result display](#tool-result-display-show-vs---tui)):
`Launch.ChildUUID` resolves from a `collab_agent_spawn_end` event (legacy) or a
`SubAgentActivity` item (paginated). A child from Codex ≥ 0.147 records no human
turn; its title falls back to `agent_nickname · agent_role`. A parent and its
children always share one platform.

**Decoder specifics.** Human turns come from the event stream (`user_message`
events, or paginated `item_completed` `UserMessage` items), falling back to
noise-filtered user `response_item`s only when events yield none (drop the
`developer` role and any text starting with `<` or `# AGENTS.md instructions`).
Assistant messages become Assistant entries; `function_call`, `custom_tool_call` and
`web_search_call` attach as `ToolCall` parts (`exec_command <cmd>`, `exec <first
line>`, `apply_patch <files>`, `spawn_agent <task> (<type>)`, `web_search <query>`,
bare MCP names). Results are correlated by `call_id`; the `exec_command` wrapper
header is stripped (`stripExecHeader`, keeping the `Process exited with code N`
status line as search signal). Structured patch events produce independent
`EntryFileChange` records; a successful direct `apply_patch` result gets an
input-derived `Diff` only when no corresponding structured event supersedes it
(see tool-result display above). `reasoning`,
`compacted`, `turn_context`, `token_count`, `world_state` and unknown types are
skipped (ADR-021) with a per-file debug fingerprint of unseen types; a non-subagent
file with assistant entries but no human turn logs one warning with `cli_version` and
`history_mode` (the Codex analog of the zero-turns signal). `codex_canary_test.go`
runs decoder, discovery and consumer assertions over the real local `$CODEX_HOME`
(skipped when absent).

**Restore and resume.** `RestoreSessionAt(uuid, mainRel, …)` writes the main file at
its stored relative path under the platform root (`$CODEX_HOME` for Codex),
byte-identical to the decompressed input, through the same path-safety validation as
sidecars (`validateSidecarRel` before the root is created); a `.jsonl.zst` twin at
that path is left untouched and reported in `RestoreResult.Notes`. `resume` refuses a
Codex row **before** any lookup or restore (`checkResumable`) with a message naming
`capy vault restore` and `codex resume <uuid>`; launching Codex is a recorded
follow-up.

**Stored identity is untrusted after a merge.** Import derives a session's ID and
location hint (`claude_project_dir`) from real file names, but `MergeFrom` copies
both from a vault file written elsewhere. Both become paths on restore, and the ID
is an argument of `claude --resume`. `ValidateSessionID` accepts exactly one path
component without control characters or a leading `-` (`--resume` takes an optional
value, so such an ID would be parsed as another option). `ValidateSessionLocation`
accepts one path component for Claude, and for Codex only this session's own
rollout file beneath `sessions/` or `archived_sessions/`, since the Codex root is
the whole Codex home, configuration and hooks included. Merge refuses a failing row
as a per-session error. Restore checks again (`restoreTarget`, and the ID inside
`RestoreSessionAt`) for rows merged before the checks existed; a Claude row with an
unusable hint can still be restored with `--output`, which does not use it. Sidecar
names are free within the session's own directory, so `resume` does not start
`claude` in a recorded project path that resolves inside the Claude projects
directory unless `--dir` names it. Any new consumer that turns one of these columns
into a path or an argument must apply the same validators.

**Display.** `Platform.ShortID` shows 12 characters for Codex ids (UUIDv7 prefixes
collide at 8) and 8 for Claude wherever the CLI or MCP prints a short id; the TUI
already truncates at 12. The viewer's header, the assistant headings of its plain
find view and those of `show` use `Platform.DisplayName()` (`Claude`/`Codex`); every other surface — `list`, the `show` header, `search`,
`--json`, MCP hit meta lines (`· <token>[ · child of <short id>]`, `renderVaultHit`),
`stats`, `doctor` — prints the **stored token** (`claude-code`/`codex`), the value
`--platform` accepts. `capy doctor` and
`capy_doctor` report each platform root's existence and archived count through
`vault.PlatformRoots` (the same `resolvePlatformRoots` the sweep uses) into the
strings-only `platform.CheckVaultPlatforms` — `internal/platform` must not import
`internal/vault`, pinned by a test.

### Archival Paths

**Local deletion.** The CLI passes literal UUID prefixes to `VaultStore.PrepareDelete`. The TUI passes exact marked UUIDs in accepted-list order. Both supply the invocation project's deletion policy. One metadata-only read transaction resolves and deduplicates explicit targets. By default it identifies direct children outside the selection. With descendant expansion enabled it walks indexed parent links across projects, tracking visited UUIDs to handle overlap and cycles. The resulting in-memory plan binds exact UUIDs, effective projects and policy to the open store. The read transaction ends before confirmation.

`ApplyDelete` takes an immediate write transaction and rechecks every exact UUID and effective project before mutating any rows. A missing or reassigned target invalidates the whole plan. Title edits and transcript growth preserve eligibility. Even a one-time deletion followed by reimport of the same UUID in the same effective project qualifies. The writer never reruns the selection, so a later child survives. Bounded SQL groups share one commit for all archive rows, sidecars, overrides, three search indexes and any deletion records and reader-version stamp. A failure in any group rolls back every group. A CLI output failure after commit reports the committed count.

The TUI reconciles marks against the accepted list across pages. It snapshots that membership on opening review, then uses it to label added descendants outside the list. Each toggle requests a fresh plan. A request sequence discards superseded replies, and confirmation waits until the current preview reaches terminal output. On a stale result, the viewer reloads and reconciles marks before another review. On commit it clears deleted rows and marks, invalidates old search replies and reruns an active query independently of the list reload. It retains the committed count and any refresh error until the renderer writes the complete status or the viewer reports it after terminal teardown. [Operator workflow](reference/vault.md#mark-and-delete-in-the-session-list)

**Remembered deletions.** By default the transaction records each reviewed UUID and its effective project. Any retained pair excludes that UUID from disk imports, startup sweeps and live merges. Import checks the UUID after discovery and selection, before reading the transcript or sidecars. Writers recheck in their transaction, including index rebuilds, location hints and metadata-only updates. A remembered UUID yields `excluded / deleted`. A planned update whose parent disappeared after a one-time local delete yields `skipped / session disappeared` before any child write. `vault.remember_deletions = false` affects only the creation of records by future local deletes.

**Minimum-size admission (issue #106).** `[vault] min_session_bytes` is an opt-in, non-negative byte limit, defaulting to zero (disabled). `ImportOptions.MinSessionBytes` and `MergeOptions.MinSessionBytes` gate only UUIDs absent from the destination, after its digest lookup and before scanning/queuing new records. Imports use the existing uncompressed transcript-plus-sidecar total; merges use the source's uncompressed `size_bytes`. Values strictly below the minimum report `excluded` with a reason; equality qualifies. There is no exclusion tombstone: later growth or a lowered limit permits admission. Existing archives still receive updates, index upgrades, location changes, and name reconciliation. The separate zero-message exclusion remains in force.

Both platform startup sweeps pass the server's loaded config to the importer. Manual import and merge load config for the invocation project (`--project-dir` or root detection), apply one policy across the run, and accept `--min-size-bytes` as an override, including zero. Pointer-based overlay detection preserves explicit zero overrides across config layers. Dry runs use the same admission rule. Filtering does not purge archived sessions or remove source files; it changes no schema, stored size/hash definition, or index format.

1. **MCP server startup** — background goroutine (`server.go` `vaultSweep`, opt-in via `CAPY_VAULT_KEY`) discovers **each platform independently** — a Claude failure or empty result never skips Codex. It imports the current project's Claude sessions, then the Codex rollouts whose first-line `cwd` equals the project dir (cleaned, symlink-resolved; a rollout with no cwd hint is unreachable by the sweep). Before Codex discovery it loads `CodexLocationSizes` once and hands the discoverer a `Skip` predicate — plain rollout: relative path **and** on-disk size match; `.zst`: path matches (rollouts are append-only, compressed ones immutable) — so an archived, unchanged file is never opened. Accepted bound, stated in the function comment: one bounded first-line read per rollout not archived at its current `(path, size)`, other projects' rollouts included, on every start, under the 30 s budget. Discovery honors that budget too — every `Discoverer.Discover` takes the sweep's context, the Codex walker checks it before each entry and hands back what it found with `ctx.Err()`, and the sweep drops a cancelled walk at debug (Import would refuse the partial list at its first session boundary anyway) so the next start resumes from what is archived and shutdown never waits on a walk. `CAPY_VAULT_SWEEP_ALL` widens both platforms. A missing `$CODEX_HOME` is a debug line; a Codex home with no rollout root does not even open the vault (`HasCodexRolloutRoot`)
2. **`capy vault import`** discovers every available platform root through `DiscoverAll`. Use `--platform` to restrict discovery or `--source <path>` to select a directory or one transcript. An explicit file bypasses the configured size minimum unless the caller supplies `--min-size-bytes`. A loose Codex rollout supplies a default restore path only for a new archive. A replacement preserves the current Codex path in its write transaction. All imports use the same hash and size reconciliation. The summary groups mixed imports by platform and counts revert variants skipped during directory discovery.
3. **`capy vault merge --from <path>`** checkpoints the writable source and reads its version, schema, deletion records, sessions, files and metadata from one snapshot. It applies selected deletion pairs first. `--project` uses literal ASCII case-insensitive substring matching against the source's effective project, captured at deletion for a pair. The destination matches archives by exact UUID and retains each selected source pair verbatim, even with local recording disabled. For live or first-remembered UUIDs, bounded batches clean all three indexes, including legacy orphan rows. Replaying a deletion for an already-marked absent UUID skips index cleanup. Preview counts distinct live removals and new or known pairs. Apply reports committed batches, including on partial failure.

   For surviving live UUIDs, merge adds distinct sessions, keeps the larger transcript on overlap and rebuilds FTS with the destination's decoder for the carried platform. A v1 source can lack `encoding`. A pre-0006 source without `platform` or `parent_uuid` contributes Claude sessions. An unrecognized stored platform triggers format detection and a warning (`resolveStoredPlatform`). Legacy sources without project overrides use the imported `project_path`. Sources below reader version 4 can lack the deletion table and contribute no pairs. A version-4 source missing that table fails before any destination writes. Destination writes tolerate a concurrent upgraded server sweep via busy-timeout retry.

   **Custom names reconcile on an independent track.** The source `vault_session_names` table is feature-detected (a pre-0005 source contributes none). For every source session whose UUID exists in the destination — *including* sessions the zero-message exclusion drops and transcripts skipped as same-hash or smaller — the source name state wins when its `(renamed_at_ns, machine_id)` tuple is greater; an absent destination row loses to any tuple; an equal tuple (machine IDs can collide via `CAPY_MACHINE_ID` or a synced dotfile) is broken by value — a non-NULL title beats a tombstone, two titles compare bytewise and the greater wins — so convergence never depends on unique machine IDs. A winning state is written **verbatim** (never re-stamped with the local `max(now, stored+1)` bump, which would break idempotence), a NULL title clears, and a new session plus its name commit in one transaction to satisfy the foreign key. Name-only changes report `updated`, identical/older states `skipped`, and dry-run reports the prospective effective title. Known non-destructive gap: an older binary merging *from* a newer vault reads no `vault_session_names` and carries no names; re-running with an upgraded binary carries them.

### CLI Commands

| Command | Description |
|---------|-------------|
| `capy vault import` | Archive discovered sessions or one transcript selected by `--source <path>`. Directories use layout autodetection. Use `--dry-run` to preview, `--platform claude-code\|codex` to restrict the platform, and `--project` to match the Claude project directory or Codex cwd hint. |
| `capy vault reindex` | Rebuild the FTS index for sessions on an older `index_version` (DB-driven; no disk dependency; batched + WAL-checkpointed; dispatches on the stored platform) |
| `capy vault list` | List roots by default, all sessions with `--include-children`, or children with `--children-only`. Project, platform and effective-title filters precede the limit. Results sort by descending end time and ascending UUID. Child titles show `↳ <parent id>`. JSON includes `platform` and `parent_uuid`. |
| `capy vault search` | Full-text search with snippets (PLATFORM column reads `codex (child)` for a child hit; JSON carries `platform`/`parent_uuid`) |
| `capy vault brief` | Print one session's opening indexed request and latest indexed exchange in at most 4,096 bytes, through a dedicated read-only connection (see [Session brief](#session-brief)) |
| `capy vault show` | Display full session (pager, `--format` for export). The header prints the platform, a child's parent and a parent's children; the assistant heading is `Claude`/`Codex` |
| `capy vault restore` | Write JSONL + session files back to disk — under the Claude projects dir as `<uuid>.jsonl` + sidecars, or under `$CODEX_HOME` at the stored relative rollout path (a `.zst` twin is left untouched and noted) |
| `capy vault resume` | Restore + launch `claude --resume` — Claude Code only; a Codex session fails loudly before anything is restored, naming `capy vault restore` and `codex resume <uuid>` |
| `capy vault delete <id> [<id> ...]` | Preview and atomically delete the reviewed UUIDs. `--with-descendants` adds archived descendants recursively. `--yes` skips the prompt and prints the preview. |
| `capy vault rename` | Set (`<name>`) or clear (`--clear`) the capy-owned name of a session; prints the resulting effective title. Writes only `vault_session_names` — never `raw_jsonl`, hashes, or FTS |
| `capy vault stats` | DB size, session count, per-project and per-platform breakdown, child count, index version + reindex backlog |
| `capy vault checkpoint` | Flush WAL (required before cross-machine copy) |
| `capy vault compact` | Recompress legacy (`encoding IS NULL`) blobs through the zstd codec + `VACUUM` to reclaim disk. No-op if nothing is uncompressed; aborts under `CAPY_VAULT_NO_COMPRESS` or a busy DB (stop the server first) |
| `capy vault merge --from <path>` | Apply selected deletions, then reconcile surviving sessions, titles and projects. Source key via `--key`/`CAPY_VAULT_MERGE_KEY`/`CAPY_VAULT_KEY`. Supports `--project` and `--dry-run`. |
| `capy vault rekey` | Rotate the encryption key to the current `CAPY_VAULT_KEY` via `sqliteutil.Rekey` (SQLite backup-API: open old → checkpoint → copy into a new file under the new key → swap+verify). Sidesteps the WAL/PRAGMA-rekey incompatibility (ADR-020) by writing a fresh file. Stop the server first; `--remove-backup` unlinks the old-key `.bak` |

`list`, `search`, and `show` support `--tui` for interactive browsing/search/viewing.
The TUI preserves platform and project filters in the session list and live
search. List queries also keep their launch name filter and cap. The list's
`s` and `S` keys change the child predicate with a fresh store query. The local
`f` finder then matches the effective title, project or UUID using `ContainsFold`.
Deletion review opens from the list inside any viewer launch. [Viewer controls](reference/vault.md#viewer-search-and-navigation)

Rename uses `e` in the list and viewer, and `ctrl+e` in search where the query
input has focus. Project edit uses `ctrl+g` in the list (including its finder),
search and viewer. Other keys include copy (`c`), restore (`r`) and resume
(`R`). After a successful rename, the TUI reloads the list and reapplies the
active filter, reruns search and refreshes the viewer metadata.

**Raw archive view** (`internal/vault/tui/raw.go`, key `v` in list/view mode)
displays the archived main JSONL or the currently open Claude subagent sidecar.
A Codex child uses its own session blob; an inline tool detail uses its containing
transcript, including a sidecar-owned tool's sidecar. It bypasses the platform decoders and Markdown renderer so unknown fields,
duplicate keys, and malformed records remain inspectable. `json.Indent` formats
each physical line independently; invalid lines retain their content with a
source-line diagnostic, and terminal controls/invalid UTF-8 display as escapes.
Formatting and viewport preparation run in a cancellable Bubble Tea command,
with a sequence guard rejecting stale results. The formatted content is kept only
while raw mode is open. The previous screen and child-session stack stay suspended;
return restores them, and lays the transcript out again only if the terminal
changed size.
Horizontal scrolling makes long strings accessible without altering JSON escapes.
The view reads existing `GetSession`/sidecar bytes and performs no archive writes.

**In-session search** is local to the already-open viewer. `/` opens a
case-sensitive literal editor; `enter` commits, and `n`/`N` wraps through every
occurrence, including overlaps. `ctrl+f` opens a scrollable fuzzy line picker:
case-insensitive ordered subsequences, literal spaces, deterministic bounded
scores, and one result per content line. Empty input browses nonempty lines.
Up/Down, `ctrl+p`/`ctrl+n` and PageUp/PageDown move selection; `enter` accepts.
Both inputs accept up to 256 Unicode code points, with no regex or multiline
syntax. A fuzzy choice replaces exact search; `n`/`N` then navigate markers.
Brackets and Tab/Shift+Tab remain marker keys outside input.

`find_text.go` builds immutable lines from parsed `TranscriptMessage.Body` and
separate collapsed `ToolSummary` fields, including full hidden bodies and diffs.
Identity is scope + message ordinal + field + original byte span; `SourceLine`
remains provenance for global FTS jumps. Role headings, metadata and decoder-omitted
content are outside this corpus. `find_fuzzy.go` implements Unicode simple folding
and leftmost subsequence alignment with bounded additive scores; it does not call
the transitive `sahilm/fuzzy` dependency. `find_picker.go` prepares cell-bounded
snippets from full-line matches and keeps the selected row reachable.

`find_render.go` maps original bytes through grapheme-aware wrapping and escaped
control text. Search bypasses glamour and labels the view “find · plain text” in
both rendering modes. Selected exact text has ASCII brackets on each affected row; a fuzzy
selection brackets its first-to-last matched span, and `>` marks the picker row.
The caches are immutable. The corpus belongs to its scope and outlives a change of width
or filter. A projection also depends on the width and the visibility. Highlighting
does not rewrap, and resize retains occurrence identity. Clearing returns to the
normal renderer at the containing message.

`viewer_targets.go` owns local target frames: main → sidecar → tool can return
one level at a time. Manual detail opens and root Codex child opens suspend the
parent's committed search and start independent scopes. A hidden search result
uses one replaceable detail frame while retaining its owner's corpus/query;
search does not recursively include unopened transcripts. `esc` cancels an
editor/picker transaction; after acceptance it clears search before going back.
Clearing a hidden result leaves the detail open and clears its saved owner too.
`q` goes back immediately, restoring a manually opened target's parent search or
clearing a search-opened detail's owner query. Copy reads the original Body;
rename refreshes metadata without replacing search identities.

`viewer_find.go` schedules one running command plus one replaceable pending
request. Workers build corpora, matches and projections from immutable snapshots;
only Bubble Tea Update applies them. Root epochs, query revisions and layout
revisions reject stale completions. Cancellation is checked during construction
and within long-line scans. Local/root/raw returns issue fresh epochs, restore
reading state and release discarded frame caches. Root key routing gives an
active query input priority over actions, with `ctrl+c` retaining quit behavior.
These paths use no store search, archive write, external process or persisted
query history, and need no reindex. Existing global FTS and raw JSONL modes keep
their separate contracts.

### Conversation reader

The viewer (`internal/vault/tui/`) shows a filtered conversation over the
complete list of canonical messages. Filters, groups, search, jumps and copy all
refer to canonical positions, never to rows. [User guide](reference/vault.md#read-a-conversation),
[feature design](feat/wip/vault-tui-reading-experience/design.md).

**Elements and visibility.** `TranscriptMessage.Parts` records the prose and calls
of an assistant body as byte spans. `reader_parts.go` turns messages and parts into
`displayElement`s in physical order: a Codex call stands at its own line, also
where an edit event separates two calls of one entry, and Claude keeps its merged
snapshot order. An element is an edit by `TranscriptMessage.Edit`, which the
decoders set from recorded evidence, never by a tool's name. `visibility`
records the filter a layout was built with: the root model's `readerPrefs`, the
frame's opened tool groups and at most one temporary `reveal`. A hidden element
keeps its place and has no row, so a hidden edit still separates two groups.
Search runs over every canonical message. It reveals the selected match or opens
its detail, and never changes a preference. Global results resolve their source
line before filtering.

**Drafts and final layouts.** `draftTranscript` runs on Update and uses the escaped
source in place of Markdown, so the first frame never waits for the renderer and
never shows hidden text. `ensureLayout` (`reflow.go`) compares the rows on screen
with those the frame wants, by width, visibility and mode, and queues a final
layout. That runs on the frame's one worker, which the in-session search shares
(`viewer_find.go`): one job running and one replaceable job waiting. Only Update
installs a result, at the element and row the reader has reached by then
(`land`). Filters apply on their key. Where rows must wait for the worker, as in a
committed search, those just hidden are left out of the frame, focus and copy
(`concealed`, `windowRows`).

**Rows.** An element has one set of rows at a time. `bodyForm` says whether they are
text no mode changes, escaped source, rendered, or the source of a failed
rendering, and so which layouts can reuse them. A hidden element keeps
its rows for as long as they would serve: until the width changes, and for prose
until the mode does. Trailing padding is removed from rendered rows.
The rows hold the text an element owns, and rows of structure such as headings and a
prompt's top and bottom border. `paintRow` (`conversation.go`) adds what stands
beside the text for the visible window only: a prompt's side borders, the `●` / `·`
cues, the times of assistant messages and the focus. User and assistant prose leaves the first two cells
blank for them (`proseGutter`). `arrange` decides which elements have a heading, a
cue, a time or a blank row after them. Copy reads the archived text of the top
row's owner, so nothing painted is ever copied. The plain find view has a heading
for every message instead, which uses `Platform.DisplayName()`.

**Markdown.** [glamour](https://github.com/charmbracelet/glamour)
(`renderMarkdownBody` in `render_glamour.go`) renders user and assistant prose in
the reader's own styles. `m` switches to the plain source. The standard build links
the renderer, which adds about 10 MB and 9 ms of package initialization to every
start, hooks included. `make build-glamour` is an alias of `make build`. A CI step
asserts the linkage. `planMarkdown` (`markdown_blocks.go`) parses the document
first and cuts it into prose, which goes to glamour, and code blocks and tables,
which never do. `codeRows` keeps one row for each line of code and highlights blocks of
up to 1,024 lines and 64 KiB (`highlightedRows`). `tableRows` draws aligned
tables with the inline markup of their cells. It stores the blanks between cells as
a length (`gap`), so a wide column costs no padding. A message with HTML outside
code and tables is shown as its escaped source, since glamour drops the tags. A
document whose tables could take more than 65,536 cells below their headers is not
parsed and is shown as its escaped source (`maxTableCells`): the parser makes a cell
for every declared column of every row, so a few kilobytes could otherwise take
gigabytes. Some prose, such as a very long word, still costs the renderer far more
than its size. That runs in the worker and cannot be interrupted.

**Wide regions.** Code blocks and tables are recorded with the layout as
`wideSpan`s. Each has a horizontal offset that belongs to the frame's rows and is
dropped with them. `h` and `l` move every region in the window within its own
bounds (`pan.go`).

**Jumps.** `navIndex` lists the prompts and edits of a transcript once, when it is
opened. A jump sets the frame's `goal`, and `landOnGoal` puts it on the first row
whenever rows are installed or the height changes, so a target the last page clamps
is still the start of the next jump. The reader's own scroll gives the goal up. A
jump from a committed search puts the normal rows back on its key (`leaveFind`).

**Overlays.** The prompt list (`outline.go`) and the help (`overlay.go`) stand over
the frame, take every key and change nothing behind them, so closing one restores
nothing. Mouse reporting is off: selection stays with the terminal.

The opt-in latency and memory checks run with `CAPY_FIND_BENCH=1`
(`reader_bench_test.go`, `reader_large_bench_test.go`, `find_bench_test.go`,
`find_lifecycle_bench_test.go`). Every
interaction has a limit of 100 ms on a transcript of 10,000 lines.

## Configuration

Three-level precedence (lowest to highest):
1. `~/.config/capy/config.toml` (global/XDG)
2. `.capy/config.toml` (project)
3. `.capy.toml` (project root)

See [CONTRIBUTING.md](../CONTRIBUTING.md#configuration-reference) for the full config reference, including `store.key_file`. Knowledge commands reject invalid configuration instead of falling back to a default target; independent doctor checks still run.

**DB path resolution** (`config.ResolveDBPath`): an absolute `store.path` (global
config only) is used verbatim; a relative `store.path` is resolved against the
project directory, and when set by a project file must stay inside it; an
empty `store.path` falls back to the XDG default
`~/.local/share/capy/<project-hash>/knowledge.db`. For a relative (project-scoped)
`store.path`, a session running inside a linked **git worktree** resolves the DB
against the repository's **main worktree** so all worktrees share one committed DB
(`config.MainWorktreeDir` / `config.DBProjectDir`; submodules excluded). See
[ADR-026](adr/026-worktree-shared-knowledge-db.md).

## CLI Commands

| Command | Description |
|---------|-------------|
| `capy` / `capy serve` | Start MCP server (stdio transport) |
| `capy setup` | Configure capy for current project (Claude Code or Codex) |
| `capy doctor` | Run diagnostics |
| `capy execute` | Attached command execution with encrypted run capture |
| `capy runs status/read/list/search` | Bounded recovery by run/batch identity |
| `capy runs inspect` | Read-only blockers, historical subjects and retained receipt lookup |
| `capy runs upgrade` | Exclusive offline schema upgrade/quota growth without admission or retention |
| `capy runs recover` / `recover --apply` | Complete offline plan / explicit operator resolution preserving execution evidence |
| `capy runs reset --discard` | Explicit keyless run-cache discard after operator quiescence |
| `capy which` | Print knowledge base path |
| `capy cleanup` | Remove stale entries; `--vacuum` reclaims freelist pages, `--optimize` rebuilds FTS indexes + VACUUM to reclaim FTS tombstone bloat (ADR-029) |
| `capy index <path>` | Index a file or bounded directory into the selected project's durable knowledge store |
| `capy search <query...>` | Search the selected project's knowledge with source/type/kind filters and bounded snippets; `--sections-of <id>` lists one source's sections |
| `capy checkpoint` | Flush WAL into main DB file |
| `capy encrypt` | Encrypt DB or rotate key |
| `capy dbsize` | Show DB disk usage |
| `capy hook <event>` | Handle hook event (called by AI tool) |
| `capy vault <cmd>` | Session vault (import, list, search, show, restore, resume, delete, stats, checkpoint) |

## Benchmarks

The benchmark suite validates capy's two core claims — context reduction effectiveness and retrieval quality — and tracks performance regressions.

### Tracks

| Track | What it measures | Tool | Output |
|-------|-----------------|------|--------|
| **Retrieval Quality** | R@K, NDCG, MRR, match-layer accuracy, rank ceiling | `testing.T` (quality) | JSON report |
| **Context Reduction (NIAH)** | Compression ratio, context recall, perfect recall, effective compression | `testing.T` (quality) | JSON report |
| **Performance** | Index throughput, search latency, executor overhead, 5000-byte threshold | `testing.B` (perf) | benchstat-compatible text |

### Fixture-Driven Design

Five content types (`markdown`, `json`, `plaintext`, `transcript`, `curated`) with JSONL fixtures in `internal/store/testdata/bench/`. Each fixture defines haystacks (content to index), queries, needles (information that must survive reduction), expected match layers, and rank ceilings.

### Running

```bash
make bench                                   # runs both perf and quality
make bench BENCH_COUNT=1 BENCH_TIME=1x         # one-sample performance smoke + full quality
make bench-perf                              # testing.B benchmarks → bench-results/{branch}.txt
make bench-quality                           # quality benchmarks → bench-results/{branch}.json
make bench-compare BASE=main TARGET=feature  # benchstat + qualstat side by side
```

Quality benchmarks skip under `go test ./...` (gated by `CAPY_BENCH_RESULTS` env var).
Performance defaults remain six samples with a one-second benchmark duration.
Single-iteration smoke results do not establish statistically significant timing
changes; use repeated focused samples for comparisons.

### qualstat

`cmd/qualstat/` — stdlib-only CLI for viewing and comparing quality reports. Mirrors `benchstat` UX: single-file mode for absolute metrics, two-file mode for delta comparison with regression markers and configurable warning thresholds.

### Further Reading

- [benchmark/RESULTS.md](../benchmark/RESULTS.md) — current numbers, methodology, known limitations
- [benchmark/COMPARISON.md](../benchmark/COMPARISON.md) — cross-tool comparison
- [benchmark/FIXTURES.md](../benchmark/FIXTURES.md) — fixture schema and authoring guide

## ADRs

All Architecture Decision Records are in [docs/adr/](adr/). See the directory listing for the complete set.
