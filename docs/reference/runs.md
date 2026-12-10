# Captured commands and run recovery

Run tests, builds and installs once, then recover their output by ID. Capture
starts before the submitted program can spawn. Both stdout and stderr are stored
as exact bytes in the selected owner's encrypted `.capy/runs/runs.db`; responses
and default reads use a sanitized projection. Search is built lazily from that
projection. New run output does not become knowledge or vault content.

The captured execution supervisor supports Linux and macOS 26–27 on Apple
Silicon with CGO. Other macOS majors, Intel Macs and other platforms fail before spawn.
Commands inherit the caller's OS confinement; capy does not grant filesystem or
network permissions. They inherit its environment without capy's own key
variables; see [operations](operations.md#doctor-and-integration-diagnostics).

For a `cleanup_unverified` refusal, follow [Recover a blocked store](#recover-a-blocked-store).
That offline procedure preserves retained history and records an operator action;
it does not replay the failed command or turn uncertain cleanup into execution proof.

Native lifecycle verification is reproducible with `make test-integration` and
`make test-integration-race`, after setting synthetic `CAPY_DB_KEY` and
`CAPY_VAULT_KEY` values as shown in the repository build instructions. Both use
CGO, `fts5,integration`, uncached execution, serial package scheduling, and a
20-minute package timeout for `internal/executor` and `internal/execution`.
Tests use isolated fixture roots. CI retains the full ordinary FTS5/race/vet
checks and adds these lifecycle suites; macOS proof runs on the explicit
`macos-26` arm64 runner. Release builds verify capture and restart recovery with
the actual binary before packaging, including both streams and a nonzero exit.

macOS 27 support has only been verified locally; CI does not run on 27. GitHub
offers no hosted `macos-27` arm64 image yet, so release binaries are built and
tested on 26 with deployment target 26.0. On 2026-11-14, on macOS 27.2.1
(26B131), Darwin 27.2.0 arm64, Go 1.27.2, SDK 27.2, deployment target 26.0, all of
the following passed: both integration targets, the run-store race suite, the
compiled mode tests, vet, the release-binary capture smoke test and all 55
required native proof fixtures. Add a 27 runner to the CI proof job once
GitHub publishes one.

## Execute and recover

From a project with its existing knowledge credential configured:

```bash
capy execute --code 'go test -tags fts5 ./...' --timeout-ms 600000 --json
capy runs list --limit 16 --json
```

Copy the returned ID into `RUN_ID`, then recover without rerunning:

```bash
RUN_ID='paste-returned-run-id'
capy runs status --run-id "$RUN_ID" --json
capy runs read --run-id "$RUN_ID" --stream stderr --max-bytes 4096 --json
capy runs search --run-id "$RUN_ID" --query 'FAIL' --query 'panic' --json
```

Pass the returned `next_cursor` to the same operation with `--cursor`. For a
known raw line number, use `--stream stdout --start-line 120` without a cursor.
`end_of_available` means no more current bytes; `eof` also requires terminal
execution and finalized projection. Merged output follows capy's observation
order; only each individual stream has exact program-byte order.

For explicit **unsanitized**, byte-exact output:

```bash
capy runs read --run-id "$RUN_ID" --stream stdout --raw --encoding base64 --json
```

Decode and concatenate the returned fragments, following every cursor. Raw reads
can reveal secrets. They never feed automatic previews or search. A projection
failure makes default reads unavailable even when raw capture is complete.

Use `--language` for a supported non-shell runtime, or `--code-file program.sh`
instead of `--code`. Code files are checked inputs, at most 1 MiB. CLI execution
stays attached; interrupt that CLI process to cancel it. It has no `--background`
or `--wait-ms` option. CLI preserves the child exit code; wrapper failures include
124 for deadline, 126/127 for start failure and 74 for successful execution with
incomplete capture. The result separately reports actual child status.

MCP `capy_execute` and `capy_execute_file` return the same version-2 run contract.
`timeout` is the execution deadline in milliseconds; `wait_ms` (0–30,000) controls
only how long the response waits. A yielded run remains owned by that MCP server,
and `capy_runs(action=status|read|list|search)` recovers it. Cancel through that
same server with `capy_runs(action=cancel,run_id=...)`, then poll for completion.
Another MCP owner cannot cancel it. Server shutdown cancels owned jobs; retained
logs survive restart, but jobs are not persistent.

Legacy MCP `background=true` is execute-only: `timeout` becomes the initial wait
and execution has no deadline. Capture continues after return. It cannot be
combined with `wait_ms`; prefer an explicit deadline plus `wait_ms`.

An admission rejection has a null run ID and means the command did not start.
An admitted ID with `start_failed`, a lost response, or incomplete capture requires
status/list recovery before retrying. In particular, capture failure after spawn
does not kill a command that may already have modified the project.

Linux and macOS startup verify acquired lease continuity before authorizing a command.
A helper stalled before authorization is terminated and reaped before its slot
can be reused. If reaping cannot be confirmed, ownership and capacity remain held
and new execution is refused. Once authorization may have been sent, cancellation
uses the helper's cooperative cleanup path. Compiler phases count as execution:
a completed compiler followed by runtime spawn failure retains its scope's
completed cleanup state while reporting `start_failed` and preserving the
compiler's captured output.

Version-2 responses expose durable `cleanup: {scope, state}` alongside capture.
Linux uses scope `linux_descendants_v1` and completed state `retired`. The
Darwin scope `darwin_process_group_observation_v1` uses `observed`: completion of
a bounded observation policy, which does not prove all processes are gone.
Escaped descendants or processes racing the final group observation can survive;
normal reuse and retention accept this limitation. Required observation, signal,
drainage or reap failures still leave cleanup pending and preserve quarantine.
Both scopes also support `not_spawned` and `pending`. Pending proof remains
pending when final persistence fails, even if local cleanup completed; actual
exit or signal information is reported separately. A rejection without an
admitted run and a query error without a loaded subject carry `cleanup: null`.

Status/cancel wrappers and read pages carry proof in their nested run or batch.
Lists carry it in each entry; search carries the selected subject's proof, with
per-child proof on batch coverage entries. Batch aggregates use one homogeneous
scope and retain child proof after log eviction. Response shortening preserves
proof on every returned object. Cursor and redaction versions remain unchanged,
so existing cursors can still recover retained bytes. Hooks accept healthy v1
responses and validate scoped v2 evidence explicitly; this evidence does not
grant permissions or establish host quiescence.

Standalone status and list views carry optional `recovery` metadata for an
unresolved incident or operator resolution. A historical `state: "running"`
is the last recorded state, not a liveness assertion. Operator resolution keeps
the original exit, completion, persistence flag and cleanup evidence; uncertain
capture is shown as incomplete. `recovery.receipt_id` identifies the operator
action, while `recovery.disposition_id`, when present, is the run ID that keys its
disposition. `blocks_admission` describes this concern, not other blockers.

A disposition exposes its separate `retention_expires_at`, `capture_closed` and
`operationally_closed` fields. Status/list availability uses that deadline;
original execution expiry is preserved and quota can remove output sooner.
Resolving an incident on an execution-terminal run creates no new payload
deadline. At a tight response budget, `metadata_omitted=true` can indicate omitted
projection/index coverage cursors or shortened list labels and error text. Status retains the raw committed boundary;
compact reads can omit that nested status field while retaining their own
`next_cursor` and byte coordinates. Original execution facts and recovery
identifiers remain; stored cursor coordinates do not change. Healthy results omit
`recovery` entirely. Hooks reject execute
envelopes containing that field, including null or malformed values; printed
output and fetch responses keep their existing behavior. Recovery application is
an explicit offline CLI operation; MCP exposes inspection only.

Reads of disposed output preserve the original execution-based `eof`. When
`recovery.capture_closed=true`, stop polling at `end_of_available=true` even if
`eof=false`: no more capture will arrive. Recovery never flushes an unfinished
sanitizer checkpoint. Withheld secret or UTF-8 tails stay withheld; explicit raw
base64 reads remain independent, with the same retained byte coordinates.

A fresh healthy owner can lazily index disposed output using only its existing
safe projection. Search, status, reads and retained list entries show the current
index state from separate metadata; the original execution result and disposition
snapshot stay unchanged. `index.state=partial` with closed capture means indexing
has reached the available safe prefix but cannot cover withheld output. Repeating
search can resume bounded indexing; it cannot finish that sanitizer state. Index
capacity failures leave retained reads available. Missing required index metadata
returns `recovery_inconsistent` instead of rebuilding from the frozen result.
Batch search carries recovery context per returned child, marks expired or evicted
output unavailable, and reports partial coverage rather than authoritative zero
matches. `coverage_omitted` means some child coverage was omitted by the time or
response budget; retrieve a child's status/read/search directly for its detail.

## Batches and capacity

`capy_batch_execute` validates every command before any can run. Each child has
an ordinal and run ID, even when queued, skipped or cancelled. Recover a batch:

```bash
BATCH_ID='paste-returned-batch-id'
capy runs status --batch-id "$BATCH_ID" --json
capy runs list --batch-id "$BATCH_ID" --limit 16 --json
capy runs search --batch-id "$BATCH_ID" --query 'failure' --json
```

Read a child's output by its run ID. A retained manifest can still list terminal
child status after its log is gone (`output_available=false`). `query_scope=batch`
searches child logs; `global` adds separately labelled knowledge results. Omit
queries during execution to avoid indexing. Later batch search can reuse the
original nonempty query array.

Batch history also distinguishes operator-disposed children from execution-terminal
children. `recovered_count` counts dispositions separately; historical state counts,
cleanup and original completion/expiry remain unchanged. `current_concurrency`
excludes closed history, accepted-cleanup backlog and uncertain children carrying
incident or owner warnings. Zero therefore does not prove old execution stopped.
A mixed batch can retain
`state: "running"` and pending cleanup while `recovery.operationally_closed=true`;
human output labels that state “last recorded.”

`recovery.closed_at` and `recovery.retention_expires_at` are separate batch clocks.
They are recorded once every child is execution-terminal or validly disposed,
including when a safe queued sibling is finalized by later reconciliation. The
receipt identifies the disposition supplying closure provenance; individual child
summaries retain their own receipts. Missing uncertain child output is accepted
only with its exact surviving disposition marked `evicted`; a missing retained or
evicting payload remains an inconsistency. Disposed payload uses its fixed deadline
from recovery time and its admission-recorded TTL; later quota pressure can evict
it sooner, ordered by recovery time. Deletion resumes in bounded batches after
interruption, keeping the full payload debit until the parent row is deleted.
Independently charged recovery evidence survives that deletion. Closed batch
manifests use their administrative deadline and can also be evicted under quota
pressure; terminal batches retain their original expiry. An unresolved child
prevents manifest eviction. Child output and manifests have independent clocks,
so either can disappear first.

Ordinary maintenance prunes recovery audit only after the entire receipt group's
deadline has passed and no retained run or manifest depends on it. It deletes
bounded groups of records, releases each charge once and keeps the receipt's plan
identity until the last dependent record is gone. Interrupted pruning resumes
after restart. Inspection still shows a pruning receipt's immutable summary,
with incomplete detail; changed audit membership invalidates inspection cursors.
Retries cannot recreate pruned evidence or renew retention.

An unresolved run incident protects retained output even when terminal proof
arrives later. Status, reads and lists expose that evidence without extending its
original expiry. Resolving such an incident creates no run disposition or new
output window: the original expiry applies again, including when already past.
Once disposed output is unavailable, use `capy runs inspect --run-id` with the
same run ID and owner to inspect retained recovery evidence; this cannot restore
evicted bytes.

The default owner allows four active runs and 64 pending batch children.
Standalone work rejects when full; queries and cancellation remain available.
Batch concurrency is 1–8, bounded by the same owner capacity; eligible batches
share slots fairly. A serial batch's deadline includes queue time. Parallel
children receive their timeout at dispatch, while undispatched children are
skipped at the admission-time cutoff. `completed` means every child is terminal,
not that all commands succeeded.

## Storage, policy and diagnostics

Implicit CLI selection validates the full physical Codex ancestor chain and uses
the nearest installation. Without Codex artifacts, ordinary project discovery
applies. `--project-dir` explicitly selects a project. `--cwd` changes execution
only. Nested owners and linked worktrees have separate run stores even when
their relative `store.path` shares a knowledge database. The run key follows the
selected knowledge credential resolver; vault credentials are separate.

The selected owner must be writable inside the host sandbox. If it is excluded,
stop and repair writable-root/project selection with the operator. Capy never
silently relocates logs or grants a native execution escape. Setup ignores
`.capy/**` while keeping `.capy/AGENTS.md` tracked.

Defaults are in [operations](operations.md#configuration-defaults). The configured
executor timeout now takes effect: 300 seconds replaces the old MCP hardcoded
30-second execute/file and 60-second batch defaults. Responses default to 8,192
serialized bytes, including metadata and escaping. `executor.max_output_bytes`
is a deprecated preview limit; it does not limit stored capture.

Store policy records TTL (24 hours), per-run raw capture (64 MiB), retained quota
(512 MiB), schema/redaction versions and accounting mode. TTL is recorded at
admission and expiry at completion; reads and later policy edits do not renew it.
Quota can evict completed output before TTL. Active runs are protected. Accounting
includes reservations, raw/projection metadata and FTS debit; physical SQLite/WAL
allocation can exceed it. Optional indexing can be quota-blocked while reads work.

For a policy change, stop all MCP owners, attached CLI work, readers and remaining
supervisors for that owner. Merge the desired `[runs]` settings into its TOML,
restart matching MCP configurations, and admit new work. A normal run operation
publishes a revision only under exclusive lifecycle ownership. A live old-config
owner causes `policy_mismatch`; diagnostic inspection never publishes policy.
Lower quotas may evict completed logs; existing expiry timestamps stay unchanged.

```bash
capy doctor --project-dir .
```

CLI doctor, MCP doctor and MCP stats share the run-store checks: host/build
execution capability and its cleanup scope, safe path,
configured capacity, authoritative policy, accounted/physical usage, retained and
unfinished counts, and at most eight recent run states/scoped cleanup/expiry/byte counts. An
unfinished record is not proof of a live process. Only the receiving MCP owner
reports its actual active/pending reservations. Inspection has a two-second
budget, does not create a run store or locks, and neither reconciles, indexes nor
cleans up. A readable store does not prove sandbox writability or hook activation.
Capability checks launch no command and perform no cleanup proof probe. Darwin
`observed` never proves host quiescence: escaped or racing descendants may survive.
Each retained run's cleanup scope comes from its authoritative row, so historical
Linux `retired` rows remain distinguishable from Darwin observations. Authenticated
stored/supported schema versions are reported separately from executable capability.

`capy runs inspect` and MCP `capy_runs(action="inspect")` report durable incidents, recorded quarantine markers and unfinished observations
independently of those eight recent runs. It supports schema 8, 9 and 10 without
migration. Pending work without recorded quarantine is an unattributed observation,
not a confirmed incident, a live-process claim or a guarantee of healthy admission.

```bash
capy runs inspect --project-dir . --limit 16 --json
capy runs inspect --project-dir . --run-id RUN_UUID
capy runs inspect --project-dir . --cursor CURSOR --json
```

For MCP, omit selectors for the blocker inventory, or pass exactly one of
`run_id`, `receipt_id`, or `plan`. Use `limit` (1–64, default 16) and the returned
`cursor` to continue with the same selector. Omit unused selectors; supplied
selectors must be nonempty. Inspection uses the server's selected
physical owner and captured credential without attaching an execution owner.
Each response comes from one read-only snapshot, even when its configured response
budget shortens the page. Restart an existing MCP server on the updated binary to
load the new action schema. Recovery application and confirmation arguments are
not accepted over MCP.

Execution refusals carry `error.recovery_hint`: an explicit `no_admission`,
store-wide or owner-local scope, a repair action and a next inspection step.
Known incident counts and a bounded subject are optional; `detail_unavailable`
means attribution could not be retrieved or persisted. A cached subject labeled
`volatile` is not durable evidence. Even the minimum response budget preserves
the refusal and same-owner inspection instruction. Safe paths also get a quoted
`inspect_command`; otherwise select the same owner explicitly. No refused
standalone/file/batch submission gets a new run or batch ID or starts a command.

Restore the selected matching credential for credential failures. Stop attached
store users for held leases; address the reported schema-upgrade cause before
using a compatible binary and offline `runs upgrade`. Malformed or inconsistent
history requires separate repair rather than repeated upgrades, and a stale
plan requires fresh review. These hints never recommend discard, bypassing
capture or blindly repeating the original command. Apply is available through
the explicit offline CLI workflow below; MCP provides read-only inspection.

Lifecycle contention now uses `storage_busy`. Empty credentials rejected by
runstore attachment and credential failures from execute/inspect/upgrade use
`credential_unavailable`; ordinary CLI status/read/list/search credential
resolution retains `storage_unavailable`. Envelope version 2 is unchanged.
Search that cannot claim an
indexing owner preserves the same repair hint. Optional `error.detail` retains
safe credential-source diagnostics and migration cause/capacity information;
response budgeting shortens it before the essential next action.

Schema 10 records incident UUIDs, historical subjects, causes, detection stages
and the last durable phase during live-owner failure handling and normal reconciliation. Reobserving the same
unresolved episode preserves its first detection time; later material evidence
revises it. A later incident after resolution gets a new UUID. Legacy markers
with no known causal run retain explicit unattributed metadata and no invented
detection time. Live owners record startup uncertainty, helper loss, unpersisted
finalization or pending cleanup with the admitted run/generation and detection
stage. Reconciliation observations remain labeled as inferred. The last durable
phase advances through `admitted`/`queued`, `authorized`, and `compile`/`run`
in existing state writes; it is separate from where a failure was detected.

Keep the same owner and selector when continuing a page. Schema-10 incident and
receipt membership is bound to the recovery epoch; a membership/marker change
invalidates its continuation. Legacy schema-8/9 cursors bind registry markers and
a creation cutoff instead. Pending/run observations are current to each page,
separate from stable incident membership. Response shortening preserves a cursor
after the last displayed subject. Only allowlisted metadata is returned, without
commands, output or raw stored errors. Identity/proof/manifest inconsistencies
remain diagnostic blockers that operator confirmation cannot override.

Reconciliation commits incident publication, quarantine markers, accounting and
epoch changes together. Live quarantine commits attribution with its safety
marker when possible. If attribution allocation/write/recount fails, its changes
roll back while a writable safety marker can still commit independently of audit
capacity. The live service always keeps its refusal latch and one bounded failure
context; subsequent refusals label that context volatile when persistence is
unconfirmed. After any attribution error, the service makes one fresh bounded
marker-only attempt; an already committed marker makes that attempt a no-op.
This does not retry the command or its finalization and does not make attribution
durable. If neither attempt can commit, the store-wide marker may remain absent
while this owner's in-memory latch continues to refuse execution.
Restarted diagnostics rely on retained evidence, not that lost context.
Capacity or attribution-write failures refuse new execution without partial
attribution. Configured status/read/list queries can attach in SQLite read-only
mode to recover retained history when attribution cannot be committed; this
attachment performs no maintenance and can never claim an execution owner. A
service that used this fallback remains query-only: after repairing the store,
restart it before executing new work. Supported recovery and offline quota growth
require stopping all store users first. Helpers do not use that fallback. Epoch exhaustion refuses new admission even while the
affected execution owner still holds its lease.
Unchanged observations and read-only inspection do not advance the epoch.

Inspection uses a shared lifecycle lease for active WAL stores. For a closed
store without a WAL it takes a fresh nonblocking exclusive lifecycle lease,
rechecks WAL absence and rejects a nonempty rollback journal before an immutable
read. If the lease is busy, stop attached store users and retry inspection.
While that brief exclusive snapshot runs, a concurrent ordinary attachment can
also return `storage_busy` with “run store lifecycle is busy”; retry
attachment after inspection finishes rather than repairing or discarding storage. Both
paths prevent creation of missing WAL/SHM files and perform no maintenance.

History-preserving recovery requires explicit offline application; upgrading alone
does not clear quarantine.
`--receipt-id` (MCP `receipt_id`) accepts a recovery receipt UUID, never an incident UUID; `--plan` (MCP `plan`)
looks up a retained applied receipt, not an unapplied plan. Schema 8/9 has no
receipts and returns `receipt_unavailable`; absence never proves nonapplication.
Schema 10 looks up retained receipts by exact UUID or plan hash, even after their
audit deadline. A pruning receipt retains its summary with incomplete detail;
lookup never reconstructs or validates an unapplied plan.
Copyable inspection commands appear separately from explanatory next-step text.
Inspection does not apply recovery or retry the original command. CLI inspection
returns 0 on success, 2 for invalid arguments, 1 for storage/lookup failures and
74 if output delivery fails. `--json` uses the configured run response budget.
MCP inspection returns a successful diagnostic result even when admission is
recorded as blocked. Invalid arguments and storage/lookup failures return tool
errors. The complete MCP result uses that same configured response budget.

Session run byte totals are posted once at each owner completion, including late
output after handoff and each batch child. In-progress bytes remain available in
run status. Observed, captured and serialized response bytes are distinct:
discarded output is observed but not captured; captured totals are historical,
not current retention. Unknown bytes after helper loss are not invented. A
session-stat reset clears counters; runs completing afterward contribute their
whole known outcome. Doctor/stats do not include programs, output, keys or stored
error text in run diagnostics.

## Recover a blocked store

Use this procedure when retained cleanup evidence blocks new captured work.
Keep the selected credential unchanged and use compatible, disposition-aware
CLI and MCP binaries throughout. Schema 10 alone does not establish compatibility
with early development builds. Recovery affects only the selected physical
owner's run store, even when other worktrees share its knowledge database.

1. **Inspect and save needed output.** In an ordinary terminal, select the owner
   named by the refusal, not the command's execution cwd. Replace the example path:

   ```bash
   OWNER='/absolute/path/to/selected-owner'
   capy runs inspect --project-dir "$OWNER" --limit 16 --json
   ```

   Follow inspection cursors with the same owner and selector. While sessions are
   still attached, MCP `capy_runs(action="inspect")` provides the same diagnostics.
   Use known run IDs with `runs read` to save needed retained output when ordinary
   reads are available. Inspection is nonmutating; ordinary status/read/list/search
   attachment can reconcile and maintain history, and search can write indexes.
   Schema 8/9 supports inspection but needs upgrade before ordinary reads. For those
   stores, continue offline recovery and retrieve output after restart. If export
   must precede apply, upgrade first, finish and close those readers before planning,
   and account for ordinary attachment maintenance, including expired-log deletion.

2. **Take that owner offline and establish cleanup.** Stop every MCP session using
   it, attached CLI execution, readers/searches and remaining capture helpers.
   Stop the originating execution groups through the application or service that
   launched them, using verified origin information. Closing an MCP session,
   finding a free lease or failing to find a PID does not prove descendants stopped.
   Do not signal guessed or merely stored PIDs. For `host_restarted`, establish
   that the originating host actually restarted; restarting a different host after
   copying a store is insufficient. If cleanup remains unknown, stay blocked and
   investigate. Keep those users stopped through planning and application.

3. **Check schema and plan from the ordinary terminal.** Administrative commands
   must run outside `capy_execute`, `capy_batch_execute` and `capy execute`, whose
   capture holds the lifecycle lease administration needs exclusively.

   ```bash
   capy runs inspect --project-dir "$OWNER" --json
   # Only if inspection reports supported schema 8/9 needing upgrade:
   capy runs upgrade --project-dir "$OWNER" --json
   # After a successful upgrade, or directly on schema 10:
   capy runs recover --project-dir "$OWNER" --timeout 15m --json
   ```

   Run each command separately and resolve a refusal before proceeding. A prior
   refused execute may already have migrated the schema without clearing quarantine.
   Inspect reports the current schema; upgrade never clears the incident. Review
   every plan page using its `next_command`, or `recover --cursor` with the same
   owner and timeout. Require a complete applicable plan and review its affected
   subjects and retention consequences. `no_recovery_needed` supplies no token:
   proceed to restart/verification if cleanup is established, without inventing an
   acknowledgement. Proven-safe reconciliation backlog is separate from incidents.

4. **Apply the reviewed plan.** Set `PLAN` to the returned token. Use a truthful
   reason describing the cleanup you established; the example assumes you stopped
   the originating groups. Use `host_restarted` only for that established basis.

   ```bash
   PLAN='paste-reviewed-plan-token'
   REASON='Stopped the originating execution groups'
   capy runs recover --project-dir "$OWNER" --apply --plan "$PLAN" \
     --confirm-stopped --cleanup-basis groups_stopped --reason "$REASON" \
     --timeout 15m --json
   capy runs inspect --project-dir "$OWNER" --plan "$PLAN" --json
   ```

   Planning and apply each default to five minutes; these examples give each a
   longer budget without changing validation. Apply covers the entire reviewed
   inventory atomically. Save `recovery.receipt_id` and inspect any reported later
   blockers. If delivery or commit is uncertain, use receipt lookup before retrying
   the administrative action, as described below. Never infer success from silence.

5. **Restart, then verify new capture.** Reload all affected MCP sessions on the
   compatible binary and matching configuration/credential; existing refusal
   latches and query-only attachments are not cleared in place. Inspect again in
   each affected session. Deliberately submit one harmless captured command, such
   as MCP `capy_execute(language="shell", code="printf 'recovery verified\\n'")`,
   then recover its returned run ID with `capy_runs(action="read", run_id=...)`.
   The CLI equivalent is:

   ```bash
   capy runs inspect --project-dir "$OWNER" --json
   capy execute --project-dir "$OWNER" --code "printf 'recovery verified\\n'" --json
   RUN_ID='paste-new-verification-run-id'
   capy runs read --project-dir "$OWNER" --run-id "$RUN_ID" --json
   ```

   Confirm the new run succeeded with complete capture and accepted scoped cleanup;
   a readable receipt or empty inspection alone does not prove admission works.
   Check retained sibling output using its existing IDs/cursors. Recovery has not
   retried the original application command; decide separately whether to do so.

### Refusals and next actions

Use the same `--project-dir "$OWNER"` for every command below. Preserve diagnostic
output when seeking repair; do not edit SQLite, remove permanent locks, disable
capture or discard logs to bypass a refusal.

| Result or condition | Meaning and next action |
| --- | --- |
| `cleanup_unverified` before admission | No command was admitted. Run `capy runs inspect --project-dir "$OWNER" --json`, then follow the shutdown and planning steps above. An admitted run with incomplete capture needs status/read recovery before any execution retry. |
| `upgrade_required` / `schema_mismatch` | Inspect the actual schema, stop users and run `capy runs upgrade --project-dir "$OWNER" --json` for supported schema 8/9. An unsupported schema needs a compatible binary; repeated upgrades cannot repair it. |
| `credential_unavailable` / `wrong_key` | Restore the selected matching credential privately and reload processes that captured it. Credential selection is `store.key_file` → database-owner `.env` → distinct main-worktree `.env` → inherited `CAPY_DB_KEY`; invalid selected credentials do not fall back. Recovery cannot decrypt with a replacement key. |
| `storage_busy` / `schema_upgrade_busy` | A cooperating user holds a required lease. Let a brief inspection finish; for offline administration, stop remaining sessions/readers/helpers and retry the same administrative command. Never delete a lock to force access. |
| `inspection_stale` / `recovery_plan_stale` | Restart inspection without its cursor, then obtain and review a fresh offline plan. Evidence, policy or physical target changed; an old confirmation must not cover the new set. |
| `recovery_inventory_incomplete` | No applicable token. If the cause is a scan deadline, keep users stopped and use the returned longer-budget `next_command`, or the same owner/cursor with `next_timeout`. After the walkthrough's 15-minute scan, for example, use `capy runs recover --project-dir "$OWNER" --timeout 45m --json`; preserve a continuation cursor when retrying a page. Fix other stated read/metadata limits separately. |
| `recovery_timeout` | No new disposition was committed by that attempt. If a receipt is present, inspect its prior application first. Otherwise repeat the exact apply command above with the same token, basis and reason and a larger `--timeout`; an earlier caller deadline must also be raised. |
| `recovery_capacity` / `schema_upgrade_capacity` | Check the reported quota and filesystem requirements. For quota, increase only `runs.max_retained_bytes`, then run offline `runs upgrade` and obtain a fresh plan. For filesystem shortage, provide space outside retained run history. Upgrade may retain a quota increase even if migration later fails; inspect schema/policy before retrying. No administrative operation evicts history to fund itself. |
| `recovery_inconsistent` | Preserve diagnostics and seek separate repair of the named identity/proof/manifest problem. A damaged list page fails as a whole; try inspection and `runs read --run-id` for known unaffected IDs. Those reads may also fail if the inconsistency prevents attachment. Acknowledgement cannot repair structural damage, and discard is not the default remedy. |
| Cleanup cannot be established | Remain blocked and investigate the originating execution. Neither more time, a free lease nor a guessed attestation supplies cleanup evidence. |
| `recovery_outcome_unknown` or lost apply response | Run `capy runs inspect --project-dir "$OWNER" --plan "$PLAN" --json`. A returned receipt records application; current blockers may still be unknown. With a receipt in the error, commit succeeded but close failed; without one, commit may be uncertain. After lookup, an exact retained-token/attestation retry of `recover --apply` is idempotent. Never rerun the original captured command to recover the response. |
| `run_unavailable` | If the store is missing, verify `--project-dir` names the selected owner; offline administration creates nothing. If a particular run's payload is unavailable, inspect its retained audit by run or receipt ID. Audit cannot restore evicted output. |
| `receipt_unavailable` | No retained receipt matches; this does not prove nonapplication because audit can be pruned. Inspect current blockers, then obtain/review a fresh offline plan if needed. `inspect --plan` never validates an unapplied plan. |
| `recovery_receipt_conflict` | Inspect the returned receipt with `runs inspect --receipt-id RECEIPT_UUID`. The retained action has a different normalized basis/reason; it cannot be overwritten. An exact retained-token/attestation retry is idempotent and still reports later blockers. |

Retrieve retained audit with `capy runs inspect --project-dir "$OWNER" --receipt-id
RECEIPT_UUID --json`, or use `--run-id` for a particular historical subject. MCP uses
`capy_runs(action="inspect", receipt_id=...)` or `run_id`. Receipt IDs are distinct
from incident IDs. Output still uses `runs read/search` and the original run ID.
Disposed output gets its admission-recorded TTL from resolution time; unrelated
completed output keeps its old expiry, and quota may evict either sooner. Receipts
survive their deadlines while retained runs/manifests depend on them, then ordinary
bounded maintenance can prune them. Neither recovery nor audit lookup restores
evicted bytes or promises permanent history. See [batch retention](#batches-and-capacity)
and the read-prefix rules above.

## Run schema upgrades

Run schema 10 supports fresh storage and encrypted upgrades from schema 8 or 9.
Normal authenticated, configured execution attachment automatically attempts the
upgrade before admission. Readers, helpers, inspection, doctor and stats never migrate.
An execute refused for quarantine may already have upgraded the database; inspect
the actual schema instead of assuming it remained unchanged.

For an upgrade without submitting any application command, stop all run owners,
readers and supervisors for the selected owner, then use an ordinary terminal:

```bash
capy runs inspect --project-dir . --json
capy runs upgrade --project-dir . --json
```

Do not run the administrative command inside `capy_execute`: that capture holds
the lifecycle lease the upgrade needs exclusively. `runs upgrade` never creates a
missing store, claims a generation, performs retention or clears quarantine.
Normal execution attachment retains its ordinary post-migration maintenance,
including expiry of history already beyond its recorded TTL.

The stages commit separately: 8→9 adds Linux cleanup scope and normalizes batch
proof as before; 9→10 preserves original result/program/output bytes and adds
required phase metadata with explicit legacy `unknown`. Both preserve run/batch
IDs, row IDs, cursors, expiry, retained proof and quarantine. Schema 10 also
provisions bounded recovery metadata. The public
envelope and helper protocol remain version 2. No old job is restarted.

Migration needs free filesystem space for the encrypted table copy and WAL,
separately from retained-log quota. Preflight conservatively requires three
database images plus 2 MiB; this is not a disk reservation. Capacity/write failure
rolls back the current stage without eviction. A committed earlier stage remains
valid and can be resumed with the same command. `schema_upgrade_busy` means stop
remaining attached users; `schema_upgrade_capacity` identifies disk or quota limits.

If retained quota is insufficient, increase only `runs.max_retained_bytes` in the
selected configuration, keeping TTL and per-run limits unchanged, then run
`capy runs upgrade`. The command authenticates the existing schema and commits the
quota increase **before** migration checks. It rejects decreases and TTL/per-run
changes, including on schema 10, and works while quarantined. Its result reports
schema and policy revision. A later migration failure can leave that quota
increase committed; the output reports it explicitly. Automatic execution
migration uses the stored quota and never silently applies this administrative
increase. No failure evicts logs or recreates the store.

Upgrade returns 0 on success, 2 for invalid arguments, 1 for failure and 74 for
output-delivery failure. A lost response does not establish rollback: inspect
current schema/policy before retrying. Response budgeting formats one captured
operation result and never repeats the upgrade.

## Recovery plan and application reference

After stopping the selected owner's sessions, readers, helpers and old execution
groups, preview recovery from an ordinary terminal:

```bash
capy runs recover --project-dir . --json
capy runs recover --project-dir . --cursor CURSOR --limit 16 --json
capy runs recover --project-dir . --timeout 15m --json
```

Without `--apply`, this command is **preview-only**. It never admits a command,
creates an owner generation, changes policy, runs retention or writes audit
records. Exclusive
lifecycle, registry and owner-slot leases exclude cooperating store users; they
do not prove that old execution groups stopped. Run it outside `capy_execute`.
Schema 8/9 requires the separate offline upgrade first. Missing, held or unsafe
leases refuse planning without creating replacement files.

Every preview and cursor page inventories the whole store before producing a
token. The token binds the physical owner path, database/permanent-lock inodes,
store UUID, schema/policy/recovery revisions and ordered incident, owner, claim,
batch, run outcome and capture-prefix evidence. Changing the evidence, moving or
copying the store, or replacing a database/lock requires a fresh plan. Unchanged
evidence gives the same token despite different page sizes, timeouts or preview
clocks. Inferred subjects have stable keys, not invented incident UUIDs or dates.
Use the returned `next_command`/`next_cursor` to review omitted subjects;
continuation commands preserve the selected timeout. New plan tokens separately
bind their physical target and inventory digest so applied-receipt retries
can validate the original target without reconstructing old evidence.
At the smallest response budget, or when the owner path cannot be safely shown,
the full shell command may be omitted. Select the same physical owner explicitly
with `--project-dir`, then use the returned `next_cursor` and `next_timeout`.
Omitted count fields mean zero; `complete=false` still marks an incomplete scan.
`inspect --plan` remains a lookup for an already applied receipt, not a way to
validate or page an unapplied plan.

The plan distinguishes uncertain runs needing disposition, terminal runs needing
only incident resolution, owner/store concerns, and proven-safe reconciliation
backlog. It refuses unsupported proof, generation, claim or manifest
inconsistencies. `no_recovery_needed` has no token or audit allocation. TTLs and
estimated output/audit deadlines describe the proposed consequences; planning
does not start those clocks or renew unrelated expiry. Quota can evict output
sooner after eventual recovery. Capacity numbers are samples, not reservations;
application must recheck actual accounting and filesystem headroom without
evicting history to succeed.
Insufficient sampled capacity withholds an applicable token but keeps the complete
inventory pageable, with a capacity-specific repair step. Obtain a fresh plan
after an offline quota change. Cancellation is reported separately from timeout
and does not imply that the scan needs a longer budget.

The default total offline budget is five minutes. `--timeout` accepts a positive
finite Go duration, with any earlier caller deadline taking precedence. A timeout
returns `recovery_inventory_incomplete`, no token, the effective budget and a
same-owner longer-timeout command. Raise an earlier caller deadline too. Invalid
zero, negative, malformed or overflowing durations fail before storage work.
Interactive inspection retains its separate two-second budget. The existing CLI
configuration, encryption, exit-status and CI conventions are unchanged;
the recovery CLI uses the existing configuration in `internal/config`, command
conventions in `cmd/capy`, and build/test settings in the Makefile and
`.github/workflows`. No new configuration or CI pipeline is required.

After reviewing every plan page and establishing that originating execution has
stopped, apply from the same ordinary terminal:

```bash
PLAN='paste-reviewed-plan-token'
capy runs recover --project-dir . --apply --plan "$PLAN" \
  --confirm-stopped --cleanup-basis groups_stopped \
  --reason 'Stopped the originating execution groups' --json
```

The alternative basis is `host_restarted`. Both are operator attestations; Capy
does not verify historical host identity or descendant quiescence. Establish
cleanup on the originating machine even if the store moved. If cleanup is
unknown, remain blocked and investigate. All confirmation fields are required;
`--cursor` and `--limit` are preview-only. The reason is normalized and redacted,
then must contain 1–1,024 UTF-8 bytes. Apply also accepts a positive `--timeout`,
defaulting to five minutes for validation and the transaction together.

Apply preserves original results, cleanup uncertainty, payload and unrelated
expiry. Its `recovery.receipt_id` identifies the committed operator action.
`admission` reports the current cleanup gate when known, not a guarantee that
future work will pass every admission check. Inspect the receipt for individual
disposed-output deadlines; normal quota pressure can evict output sooner:

```bash
capy runs inspect --project-dir . --plan "$PLAN" --json
capy runs inspect --project-dir . --receipt-id RECEIPT_UUID --json
```

If output delivery fails or `recovery_outcome_unknown` is returned, look up the
receipt by the same plan before retrying. Absence does not prove nonapplication.
An exact retained-plan retry returns `already_applied` with unchanged receipt,
timestamps and charges, while still reporting later blockers. A changed basis or
normalized reason returns `recovery_receipt_conflict` with the retained receipt
ID. A stale plan requires a fresh review. `recovery_timeout` makes no new
disposition in that attempt; an existing receipt still records prior application.
When a refusal carries a receipt, inspect it and current blockers instead of
inferring healthy admission. `recovery_outcome_unknown` with a receipt means the
commit succeeded but administrative close failed; without a receipt the commit
itself may be uncertain. Otherwise retry with the same token/attestation and the longer timeout
reported in the response. At small response budgets, use `plan` and
`next_timeout` with the same physical `--project-dir` if full command text is
omitted. Invalid arguments exit 2, runtime refusals exit 1, successful apply or
exact retry exits 0, and failed output delivery exits 74.

Capacity refusals include the preflight `capacity_sample` when available, with
required and available metadata bytes and filesystem space. This sample can
precede a later transactional capacity failure; it is not reserved headroom.

After apply, restart affected sessions using compatible binaries, inspect
readiness and deliberately run a harmless captured verification command.
Recovery never resubmits the original application command. Decide separately
whether that work should be retried. Keep every attached binary disposition-aware;
early development builds with schema 10 alone are not compatible recovery readers.

Reload compatible CLI/MCP binaries after upgrade. Older binaries refuse schema
10; there is no reverse migration. Retained history requires a compatible reader.
Explicit `capy runs reset --discard` remains a separate destructive option after
stopping all store users and establishing quiescence of old execution groups. It
permanently removes **all** retained run/batch logs for that owner, including
protected history. Knowledge, vault data and permanent locks remain intact.

## Key rotation and explicit data loss

`capy encrypt` rotates **knowledge only**. Run caches are not rekeyed; there is
no `capy runs rekey` or log-preserving rotation workflow.

1. Stop knowledge users, all affected run owners/readers/supervisors, and old
   execution groups. Include separate worktrees sharing the same credential.
2. From the knowledge project, run `capy encrypt`; provide the old passphrase and
   the new environment/prompted passphrase as described in the README.
3. Update each selected credential file/environment privately. It is not rewritten
   by `encrypt`. Existing run logs now need explicit discard.
4. For **each affected owner**, from that owner's directory, run:

   ```bash
   capy runs reset --discard --project-dir .
   ```

   This permanently deletes its run DB and known SQLite sidecars. No old key is
   required. It preserves permanent locks, settings, knowledge and vault data.
5. Restart owners and check `capy doctor`. The next execution creates a fresh
   encrypted cache; old cursors are stale.

If the original credential was selected accidentally, restore it instead of
resetting. Nothing is deleted automatically on wrong-key or corrupt storage.
`cleanup_unverified` additionally requires verifying that old execution groups
have stopped; an unlocked store does not prove noncooperating descendants exited.
Reset is an operator recovery action, never an automatic agent retry.

## Rollout and rollback

The Codex routine gate requires capture for recognized tests/builds/installs,
including mixed HTTP/routine requests, for root and child callers regardless of
availability evidence. Whole-request security is checked first. Claude receives
routine guidance only. `[routing.routine] enabled=false` disables this output
policy; `native_allow` supplies explicit `Bash(pattern)` exceptions per routine
element. Neither setting bypasses security, and HTTP-only routing stays separate.

For a recognized routine, the hook denies the native call before execution. Its
reason can include a ready-to-use `capy_execute` argument object with the whole
original program and the validated physical working directory. Use it for an
authorized local shell request after checking that the displayed directory is
the intended target. Codex may report the host directory for a remote tool.
Missing or invalid directories, additional tool-input fields and nested captures
receive generic capture guidance. The hook also withholds suggestions for
commands containing `=` or `://`, text the run sanitizer would redact, and
suggestions longer than 4,096 bytes.
If execution may already have started, recover its run before retrying.

Automatic shell rewriting is deferred for [#134](https://github.com/serpro69/capy/issues/134).
Codex 0.171.0 evaluates native command policy after applying the rewrite. When
multiple hooks propose rewrites, the last one to complete wins. A denial
preserves the routine capture gate across those hooks. Revisit automatic routing
when the host can enforce the original command's policy and the final capture
command together. [Codex tool dispatch](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/core/src/tools/registry.rs#L896)
and [hook resolution](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/hooks/src/events/pre_tool_use.rs#L116).

Before upgrading loaded hooks, stop affected sessions and owners. Put the
compatible binary on PATH, run `capy setup --platform codex --project-dir .`
(and the existing Claude setup variant where used), then restart and review/trust
the generated hooks. Preserve owner IDs and external handlers. Verify that the
reloaded MCP exposes `capy_runs` and `wait_ms`, then run one harmless captured
command and recover it. Registration and doctor cannot prove host activation.

Before downgrading, disable the routine gate in the current project configuration:

```toml
[routing.routine]
enabled = false
```

Stop owners and sessions, then restore a matching older binary and its generated
bindings using that binary's setup. Keep credentials stable. Do not pair new
strict hooks with an old MCP server. Older binaries may not understand run
storage; keep the current binary available to recover logs, or explicitly discard
them after quiescence if needed. Do not change encryption merely to downgrade.
Older nested-installation limitations still apply.

The original installed-routing acceptance is recorded in
[Task 17](../feat/done/routine-command-capture/tasks.md#task-17-verify-installed-acceptance-and-release-readiness).
Native macOS capture, schema-8 preservation and Linux regression evidence are
tracked in the [native execution release record](../feat/done/macos-captured-execution/release-proof.md).
