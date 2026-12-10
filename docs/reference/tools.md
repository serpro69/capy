# Tool and knowledge reference

Use the [README](../../README.md#everyday-use) for the normal workflow. This page covers arguments, limits, and failure behavior for agents and scripts using MCP or the knowledge CLI.

## Argument validation

MCP boolean arguments accept JSON booleans and trimmed, case-insensitive `"true"` / `"false"` strings. Omission preserves defaults: `dry_run` defaults to true; `background`, `force`, cleanup action flags, and `all_projects` default to false. Null, numbers, collections, and other strings fail before work starts.

**String booleans take effect:** `dry_run: "false"` performs requested eviction. Older callers that relied on strings being ignored must use explicit booleans. Numeric and abbreviated `all_projects` values such as `1` or `"t"` are rejected.

A keyword `capy_search` call rejects malformed arrays, blank queries, non-string selectors, and nonpositive or fractional limits before consuming the shared server budget. Serialized JSON string arrays and positive integral numeric strings remain accepted. Valid empty, partial, and blocked responses count toward the budget and report its admission-time limits/reset. A requested smaller limit is honored. See [search admission and ranking](../architecture.md#tool-execution-capy_execute--capy_batch_execute). A call that carries `sections_of` lists a source's sections and follows [its own argument rules](#arguments).

`capy_vault_search` now applies the same array and member-type checks to a supplied `queries` value, before opening the vault or recording usage. A `null` value, a string that is not a JSON array, and any non-string member are rejected even when `query` is also supplied. Unlike `capy_search`, it still accepts a blank query, which reports a miss. A disabled vault reports that it is disabled before `after`/`before` dates are checked. Earlier versions dropped non-string members of a native array, which shifted every later query number; read a serialized `null` member as a blank query; and fell back to `query` when the string did not parse. Native and serialized string arrays still work, and an absent or empty array still falls back to `query`. Invalid `after`/`before` dates are quoted in the error after redaction, shortened to 128 bytes.

## Execution and background processes

`capy_execute`, `capy_execute_file`, and `capy_batch_execute` run from the selected project unless `cwd` names another existing directory. Relative overrides resolve from the project; absolute external directories are accepted. Supplied empty, null, non-string, or invalid directories fail before execution. A batch uses one cwd for every worker.

Relative code reads and writes use that directory. Script files and `TMPDIR` stay in a temporary workspace; Rust compiles there before running from the requested cwd. Go discovers the execution directory's module/workspace, local imports, replace directives, vendor mode, and toolchain requirements; inherited `GOFLAGS` is stripped. Elixir's Mix discovery uses the same cwd. A relative `capy_execute_file(path)` remains project-relative, independent of cwd, storage, credentials, and policy.

Non-shell snippets no longer default to a disposable directory. Use an explicit temporary path for outputs you do not intend to leave in the project. Per-call MCP `timeout` uses milliseconds; the TOML executor timeout uses seconds.

All execution adapters capture into encrypted owner-local run storage before
returning bounded version-1 results. The configured deadline defaults to 300
seconds; `wait_ms` defaults to 25,000 ms and can yield earlier without cancelling
execution. Recover retained output using `capy_runs` or `capy runs`, independently
of the knowledge-search budget. CLI execution stays attached.

With legacy execute-only `background: true`, `timeout` becomes the initial wait
and execution has no deadline; output continues to be captured. It cannot be
combined with `wait_ms`. Server shutdown cancels its jobs; logs survive restart,
jobs do not. [Run operations](runs.md) describe cancellation, paging, raw reads,
retention and the Linux supervisor boundary.

## Batches

Commands run as submitted, including multiline commands and heredocs. The entire
inventory is validated before spawn. Each child has a unique run ID and ordinal;
exact stdout/stderr bytes are stored separately, with merged observation order.
Serial deadlines include queue time. Parallel children have dispatch-time
deadlines and an admission-time cutoff for undispatched work. All share owner
active/pending capacity.

Omit `queries` or supply `[]` to capture without indexing/searching. Supplied
queries must be string arrays; serialized arrays also work.

| `query_scope` | Corpus |
| --- | --- |
| `"batch"` (default) | Available captured output of this batch's child run IDs. |
| `"global"` | Batch run hits plus separately labelled durable/ephemeral knowledge; no vault sessions. |

Run hits carry stream/raw anchors and read cursors. Recover all ordinals with
`capy_runs(action=list,batch_id=...)`, then read each run. A manifest retains child
terminal status independently of log eviction until its own expiry. Duplicate
labels are display metadata and do not replace other runs.

The complete result defaults to 8,192 serialized bytes, including structured
content, fallback text, metadata and escaping. State and recovery IDs remain
available when optional content is omitted. `capy_runs` status/read/search are
successful queries even when the nested command failed. See the
[public contract](../feat/done/routine-command-capture/contracts.md) for selectors,
error states and bounds.

## File and directory indexing

CLI examples:

```bash
capy index README.md
capy index docs --source project-docs --include '**/*.md'
capy index src --extensions go,md --exclude '**/*_test.go' --max-files 500
capy index docs --project-dir /path/to/project --follow-symlinks
```

The equivalent MCP directory call uses `path: "docs", source: "project-docs", include: ["**/*.md"]`. Inputs resolve from the selected project. External inputs still use that project's database, credentials, and Read policy. CLI writes are available to an MCP server using the same database/key.

Indexing one file, or inline `content`, returns a receipt for the source that the write stored or kept. Its second line is the source ID, with the request that [lists the source's sections](#browse-a-source-by-section):

```text
$ capy index numbat-manual.md --source numbat-manual
Indexed "numbat-manual": 7 retained sections; 800 bytes read
Source ID: 1 (list sections: capy search --sections-of 1)
```

```text
Indexed 7 sections (0 with code) from: "numbat-manual"
Source ID: 1 (list sections: capy_search({"sections_of":"1"}))
Use search(queries: ["..."]) to query this content. Use source: "numbat-manual" to scope results.
```

Indexing unchanged content keeps the source and its ID. The terminal receipt then starts with `Unchanged`, and the MCP receipt with `Unchanged: 7 sections retained from: "numbat-manual"`. The count is the number of sections stored for that ID, which can differ from what the current chunker would produce for the same text. Earlier versions printed `Indexed 0 sections (0 with code)` for an unchanged MCP index and did not quote the label.

The label on a receipt is display text: quoted, redacted, and shortened to 512 bytes including its quotes and any ellipsis. The MCP receipt suggests `source: "<label>"` only when the quoted text, read as a JSON string, is exactly the stored label. Otherwise it says `The label is shown shortened or altered, so it does not work as a source: filter.` The source ID line is always present and does not depend on the label. A directory scan prints its aggregate report without source IDs; a keyword hit on one of its files gives that file's ID.

| MCP argument | CLI flag | Meaning/default |
| --- | --- | --- |
| `max_depth` | `--max-depth` | 0–20, default 5; root depth is 0. |
| `max_files` | `--max-files` | 1–1,000 eligible open/read attempts, default 200. |
| `extensions` | `--extensions` | Nonempty list replaces defaults; case-insensitive, optional leading dots. |
| `include` / `exclude` | `--include` / `--exclude` | Whole root-relative path patterns; repeatable CLI flags. |
| `respect_gitignore` | `--respect-gitignore` | True; disable with `--respect-gitignore=false`. |
| `follow_symlinks` | `--follow-symlinks` | False; opt-in following stays inside the canonical root. |

Default extensions are `md, mdx, txt, json, yaml, yml, toml, ts, tsx, js, jsx, py, rs, go, sh`. CLI extensions accept comma-separated or repeated values; include/exclude flags retain literal commas. Quote globs in the shell.

Patterns support `/`, `*`, `?`, and `**`; `**/` also matches zero directories. Absolute paths, `..` components, bracket/brace patterns, and negation are rejected. These recursive controls apply to directories, not explicitly named files.

Scans always exclude these directory components:

```text
.git .hg .svn .capy .aws .ssh node_modules vendor dist build .next
coverage .venv venv __pycache__ target .cache
```

Credential names `.env`, `.env.*`, `*.pem`, `*.key`, `id_rsa`, `id_ed25519`, and `credentials` are also excluded. Includes cannot override mandatory exclusions. Nested Git repositories, worktrees, and submodules are always skipped.

Git ignores come from the ingestion root's worktree, including rules matching tracked files. Non-Git scans report that ignores were not applied; Git lookup failures are errors. An explicit root may be a symlink, subject to Read checks on requested and canonical paths. Following descendant links checks aliases and targets against exclusions and policy, uses canonical target-relative paths for selection/labels, and checks both Git link entries and targets. Cycles/duplicates are skipped; links cannot cross nested Git roots or bypass depth limits. Dangling links produce partial errors.

Directory labels are canonical absolute paths or `prefix:relative/path`. Repeating the same label and sanitized content deduplicates. Changing the prefix creates separate sources; sharing one across roots can replace matching relative paths. Removed/excluded files require explicit cleanup.

### Admission and partial progress

Only regular files are read. Raw reads enforce `store.max_source_bytes` (default 2 MiB), including files that grow after the size check, using at most one extra detection byte. Oversized or partial content is not indexed.

Each directory scan admits at most 20,000 entries and reads at most 32 MiB, including failed/unchanged reads and oversize probes. A directory must fit the remaining entry allowance before lexical processing. Summaries report limits, committed progress, and at most ten individual failures.

- Empty, filtered, denied-only, or limit-stopped scans are successful; limits are explicitly **incomplete**.
- Operational failures and cancellation report **partial error**, retaining files already committed.
- CLI indexing exits 0 for success/incomplete scans and 1 for invalid input, credential/policy/storage failures, cancellation, or output/close errors.

Search refresh is bounded: at most 32 backing files per pass, a five-second per-store cooldown, a raw-read budget of `max(8 MiB, store.max_source_bytes + 1)`, and a 100 ms admission window. An already-started operation can finish. Check order persists across restarts. Failed, denied, or deferred refreshes retain cached searchable content; a search result does not certify that its backing file was just checked. See [file ingestion](../architecture.md#file-ingestion) and [refresh scheduling](../architecture.md#bounded-stale-refresh).

## Keyword search replies

`capy_search` and `capy_vault_search` return one text reply of at most 40,960 bytes of valid UTF-8, counted after JSON decoding. The bound covers headings, entries, references, errors, notices and the `capy_search` budget footer. Argument errors, blocked searches and a disabled vault are bounded too.

### Layout

Each query that runs gets a group headed `## N. <query>`, where N is its position in the input, counting from 1. Below the heading, a group shows one of:

| Outcome | Group status |
| --- | --- |
| Hits returned | No status line; the entries follow. |
| Every pass completed with zero hits | `No results found.` |
| A corpus or FTS layer failed with surviving hits | `⚠ partial results (<corpus>: <cause>)`, then the surviving entries in rank order. |
| A failure left zero hits | `Error: <corpus>: <cause>`. |

Entries appear in rank order; `capy_search` places knowledge before the vault on a federated tie. The first time a reply shows a passage, its entry is numbered `[n]`. A later hit with the same corpus, location, selected window, passage text and attribution appears as `↑ same passage as [n]` and counts as shown. A different window into the same chunk gets its own entry. So does identical text that a knowledge search reached through the other FTS layer, and a hit whose stored location is unknown. Vault passages bracket the query's matched terms, so a later query usually needs the same matched terms in that chunk to cite it; knowledge passages add no brackets. Numbers last for one reply only.

A knowledge entry is a `--- [<source label>] ---` header, a `### <title>` line, a `Source ID:` line and the passage. A label that begins with `session:` is shown as `--- [session:…] (knowledge) ---`, keeping it distinct from vault hits. The `Source ID:` line reads `Source ID: 42 · Sections after this result: capy_search({"sections_of":"42","after_section":"t.905"})`. That call [lists the sections](#browse-a-source-by-section) stored after the one the passage comes from. A hit whose stored row is unknown shows `List sections: capy_search({"sections_of":"42"})` there instead. In a genuine entry it is the last line of the heading block: the lines from the numbered `--- [<source label>] ---` header to the first blank line. The passage after that blank line is stored text, redacted and shortened but not framed. It can imitate a header, a title, this line or a whole numbered entry, so neither the shape of a line nor its place in the reply proves that capy generated it; see [limits](#limits). Vault entries have no source ID. A vault entry is a `--- [session:<uuid>] ---` header, a `### <title>` line, a metadata line and the passage. The metadata line holds the project and end date when known, `chunk starts at line N` (the zero-based raw-JSONL line index where the chunk starts), then `main transcript` or `sidecar <id>` for the transcript holding that line. It ends with the platform and, for a sub-agent session, `child of <parent>`. A main-transcript entry whose complete session ID is at least eight bytes long and is shown intact, both here and in the brief's header, adds `Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.` The brief shows that session's latest indexed exchange, not the matched passage. Sidecar entries and shortened or redacted ID previews carry no such line.

### Shortened fields

Every field is redacted on its complete value before it is shortened. Metadata and query echoes stay on one line, with control characters escaped. Omitted text is marked with `…`, which counts toward the limit; a passage can be shortened at either end:

| Field | Limit (UTF-8 bytes) |
| --- | ---: |
| Query in a group heading | 256 |
| Each failure cause (up to two per group) | 192 |
| Passage, line breaks kept | 1,500 |
| Knowledge source label / title | 512 / 256 |
| Vault session ID / title / project / sidecar ID | 128 / 256 / 512 / 256 |

When the sidecar ID is redacted or shortened, the entry says so and adds the session-wide chunk index when it is known. Literal STX/ETX bytes stored in a passage appear as `�` (U+FFFD). Limits apply to display only: retrieval always uses the complete query and selectors. A shortened field still counts as shown and does not stop the batch.

### Interrupted batches and retries

Before running each query, the reply reserves room for that query's group heading and status. Hits are then added whole. If an entry does not fit, the batch stops without running later queries, and a completion notice names the first unfinished query:

- `Query N showed S of R hit(s) returned at limit L/query` — query N ran, and S of its R ranked hits fit (S can be 0).
- `Query N was not searched` — no room remained to run query N.

Then the notice counts the following queries that were not searched and gives the retry range. Retry from query N **inclusive** through the last query, with the original selectors and requested limit. The retry is a fresh search: numbering and references restart at 1, ranks start from the top, and the corpus may have changed. A shortened field alone never triggers this notice.

On `capy_search`, the limit defaults to 2 and is capped at 2, then at 1 after the shared budget tapers. Each valid call consumes one admission from that budget, so the retry can have a lower effective limit. When the boundary query returned more than one hit, its notice adds: `If your next call's effective limit is below R, retry after the reset time below to see the omitted ranks.` With defaults, calls 1–3 show two hits per query and calls 4–8 show one. A blocked call reports the reset time. `capy_vault_search` takes no admission and has no footer. Its limit defaults to 3 and is capped at 10. A query's complete group of ten maximum-size hits fits a fresh reply.

### Walkthrough

This `capy_vault_search` batch uses `limit: 5`. It has a reworded query that cites earlier passages, a later window into an already shown chunk, a layer failure and an interrupted final group. `TestVaultSearchReply_DocumentedWalkthrough` produces it from archived test sessions with real retrieval, snippets and coordinates. The test pins the temporary project path to `/src/capy` and injects query 4's failure. This batch fits 40,960 bytes, so the test also runs it under a reduced reply budget to interrupt the last group:

```text
## 1. wal checkpoint

[1] --- [session:0b6c2f4e-1111-4c1d-9a51-5e0c3f1d2a01] ---
### Why does capy checkpoint the WAL on close? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

Why does capy [checkpoint] the [WAL] on close? (turn 1)

ContentStore.Close closes its own connection pool, then r…

[2] --- [session:7d9e1a3b-2222-4f0e-8c62-6a1d4e2b3c02] ---
### How does vault rekey avoid PRAGMA rekey? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

How does vault rekey avoid PRAGMA rekey? (turn 1)

PRAGMA rekey is incompatible with the [WAL] journal mode, so sqliteutil.Rekey writes a fresh new-key file instead: open the old database, …

---

## 2. checkpoint wal

↑ same passage as [1]

↑ same passage as [2]

---

## 3. readers completing

[3] --- [session:0b6c2f4e-1111-4c1d-9a51-5e0c3f1d2a01] ---
### Why does capy checkpoint the WAL on close? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

…uns a TRUNCATE checkpoint on a fresh connection to fold the write-ahead log back into the database. [Readers] using the WAL can keep a TRUNCATE checkpoint from [completing]. Details for turn 1 with en…

---

## 4. rekey journal

⚠ partial results (vault: search query: no such table: vault_chunks_trigram)

[4] --- [session:7d9e1a3b-2222-4f0e-8c62-6a1d4e2b3c02] ---
### How does vault rekey avoid PRAGMA rekey? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

How does vault [rekey] avoid PRAGMA [rekey]? (turn 1)

PRAGMA [rekey] is incompatible with the WAL [journal] mode, …

---

## 5. backup copy

[5] --- [session:2b4d6f8a-6666-4a1c-8e3b-5d7f9a1c3e06] ---
### Why rekey through a backup copy instead of in place? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

Why rekey through a [backup] [copy] instead of in place? (turn 1)

The new-key [backup] [copy] is built in a separate fi…

[6] --- [session:3f5a7c9e-3333-4b2d-8e4f-6a8c0e2f4a03] ---
### Which commands share the backup copy rekey path? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

Which commands share the [backup] [copy] rekey path? (turn 1)

When rotating an existing key, both capy vault rekey and capy …

[7] --- [session:5e7a9c1b-4444-4d6f-8a2c-4e6a8c0e2a04] ---
### Does a backup copy rekey keep the original database? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

Does a [backup] [copy] rekey keep the original database? (turn 1)

SwapAndVerify renames the original to a …

[8] --- [session:9c1e3a5f-5555-4f8b-9c4d-2e4a6c8e0a05] ---
### Can a failed backup copy swap need manual recovery? (turn 1)
/src/capy · 2026-04-05 · chunk starts at line 0 · main transcript · claude-code
Latest exchange: call capy_vault_brief with this session ID and the same project/all_projects arguments.

Can a failed [backup] [copy] swap need manual recovery? (turn 1)

If verification fails and the rollback also fai…

⚠ Reply budget reached. Query 5 showed 4 of 5 hit(s) returned at limit 5/query. To continue, retry query 5 (inclusive) with the same selectors and requested limit; numbering restarts at 1 and the retry searches current data from the first rank.
```

Query 2 matches the same terms as query 1, so both of its hits are references. Query 3 matches later terms in the first session's chunk; that window is a new entry. Query 4's surviving hit appears beside the injected trigram-layer failure. The advertised retry is `queries: ["backup copy"], limit: 5`. It returns `## 1. backup copy` with ranks `[1]` to `[5]`, including the hit that query 5 omitted. A `capy_search` reply uses the same layout with knowledge entries and ends with the budget footer.

### Guidance and recovery

Request-wide guidance appears at most once per reply. After a clean miss with knowledge in scope, the reply names `capy_runs` for new captured command output. When ephemeral sources are excluded and exist, it also names both ways to include them: `include_kinds: ["durable","ephemeral"]` and `source: "<label>"`. The per-kind miss statement, such as `3 durable, 2 session source(s) indexed.`, appears only when every query ran, every pass succeeded and none returned a hit. If the queries that ran returned no hit, the reply can still report a disabled vault or a reindex backlog, even after a partial batch.

## Session brief

`capy_vault_brief` returns the same text as [`capy vault brief`](vault.md#session-brief): one archived session's metadata, its opening indexed request and its latest indexed exchange, in at most 4,096 bytes. "Latest" is the latest exchange in the vault's index, which can lag a live session. A session whose stored index version is below the current one is served with a `capy vault reindex` hint.

```json
{"session": "48285c38-32fd-46f3-b18f-121cba7471ce", "project": "billing"}
```

The tool accepts only `session`, `project` and `all_projects`. `session` is required: a complete session ID or a literal prefix, at least eight bytes long, in which `%` and `_` are ordinary characters. Any other argument is rejected before the vault is opened, including `through_line`; the brief has no historical cutoff. Use `capy vault show` for earlier messages.

Scope follows `capy_vault_search`. By default the lookup matches the current project's directory in the imported path, even after reassignment. A server started without a project directory needs an explicit selector. `project` matches a literal substring of the effective project, and exact `"*"` or `all_projects: true` widens to all projects. Scope applies before the prefix is resolved. An ambiguous prefix asks for a longer ID, and a miss names neither out-of-scope candidates nor a count. To follow a hit that offers the brief action, pass its full session ID with the same `project`/`all_projects` arguments as the search. Then check that the brief's `Session` line shows that complete ID; hits offer the action only for IDs the brief can show in full. On a direct call, a `Session ID preview` line cannot confirm the match. If a legacy filename-derived session was deleted after the search, its ID can resolve as a prefix of a longer surviving ID.

A brief, including one that reports no indexed entries, is a success. Invalid arguments, an ambiguous prefix, a scoped miss, a disabled vault, a missing or incompatible vault, an authentication or storage failure and the two-second read limit all return `isError`. A storage or compatibility diagnostic is shortened to 1,024 bytes after its `Error: ` prefix. Each call reads one committed snapshot through its own read-only connection, independent of the server's vault writer.

## Knowledge search from the terminal

```bash
capy search handler --type code
capy search build --include-kind durable --include-kind ephemeral
capy search timeout --source 'project-docs:' --limit 10
capy search migrations --project-dir /path/to/project
```

Positional words join with spaces. Defaults are durable knowledge only and three results. Repeated `--include-kind` values replace the default and accept durable/ephemeral. `--source` is a literal label substring, including literal percent, underscore, and backslash characters, and bypasses kind filtering. `--type code|prose` is CLI-only. Limits are 1–100.

Each result prints five parts in this order:

```text
$ capy search exponential backoff
1. Source: "numbat-manual"
Title: "Numbat client manual > Retries"
Source ID: 1 (list sections: capy search --sections-of 1)
Sections after this result: capy search --sections-of 1 --after-section p.3
  | A failed call is retried three times with exponential backoff starting at 200 ms. Only idempotent calls are retried.
```

`Source:` and `Title:` quote the label and title, shortened to 512 and 256 bytes before quoting. The two commands [list the source's sections](#browse-a-source-by-section) from the start and from the section after this result. The second says where to resume and does not promise a later section: after a hit on the last section it prints an empty page and exits 0. Both commands repeat an explicit `--project-dir`. When its path cannot be printed safely, the two lines give the arguments in a sentence and say to add the same `--project-dir`; see [the same database](#the-same-database).

The snippet is stored text. Every line of it starts with `  | `, so a stored line cannot pose as a command or as another result. A snippet holds at most 1,500 UTF-8 bytes of stored text, with an ellipsis when shortened; the `  | ` prefixes are not counted. Recognized secrets are redacted before shortening. Invalid UTF-8, control characters other than newline and tab, bidirectional controls, and the line and paragraph separators U+2028 and U+2029 are shown as `�` (U+FFFD); they are replaced, not removed. Earlier versions printed the snippet without the prefix and without the two command lines.

No matches is exit 0; argument, credential, policy, storage, cancellation, output, and close failures are exit 1. The command closes/checkpoints its store and does not use the MCP throttle or vault; use `capy vault search` for conversations.

## Browse a source by section

Keyword search needs a term that matches. Browsing does not: it lists the sections of one stored source in the order they were indexed. Use it to open a manual at its first section, or to read the section after a keyword hit without guessing its title. `capy search --sections-of <id>` and `capy_search` with `sections_of` read the same page.

### Start from a source ID

A source ID is a decimal number that names one stored source in one knowledge database. These replies print it:

| Reply | Where the ID appears |
| --- | --- |
| `capy index <file>` | Second line: `Source ID: 1 (list sections: capy search --sections-of 1)` |
| `capy_index` with `content` or one file | Second line: `Source ID: 1 (list sections: capy_search({"sections_of":"1"}))` |
| `capy_fetch_and_index` with one URL | Second line, on a fresh fetch, an unchanged revalidation and a cache hit |
| `capy search` result | `Source ID:` line and `Sections after this result:` line, above the snippet |
| `capy_search` knowledge hit | `Source ID:` line at the end of the entry's heading block, before the first blank line |

Directory indexing and multi-URL fetches report totals without IDs, and there is no command that lists every source. To get the ID of a source you know only by label, run a keyword search that hits it, for example with `--source` or `source` set to the label.

```text
$ capy search --sections-of 1
Source 1 "numbat-manual" (durable): 7 stored sections

- "Numbat client manual" (85 bytes)
  | This manual describes the numbat client: how it connects, retries and reports errors.

- "Numbat client manual > Connecting" (97 bytes)
  | Create one client per process. The client keeps a pool of four connections and opens them lazily.

- "Numbat client manual > Retries" (116 bytes)
  | A failed call is retried three times with exponential backoff starting at 200 ms. Only idempotent calls are retried.

Next page: capy search --sections-of 1 --after-section p.3
```

### Continue after a hit or a page

A position such as `p.3` or `t.905` names one stored section. Pass it as `--after-section` or `after_section` to list the sections strictly after it. Copy it unchanged from a search result or a `Next page:` line, together with the source ID printed beside it. The letter names the search index the position was read from, and its number has no meaning in the other index or with another source ID.

This manual has two sections titled "Retries". A search for `exponential backoff` returns the first of them with `--after-section p.3`, and that position continues after the section the search showed, whatever its title:

```text
$ capy search --sections-of 1 --after-section p.3
Source 1 "numbat-manual" (durable): 7 stored sections

- "Numbat client manual > Timeouts" (110 bytes)
  | Each attempt has a five second timeout. The total deadline covers all attempts and defaults to thirty seconds.

- "Numbat client manual > Errors" (105 bytes)
  | Errors carry a stable code. Codes below 100 are transport failures; the rest are returned by the service.

- "Numbat client manual > Retries" (101 bytes)
  | Retries of streaming calls resume from the last acknowledged offset instead of restarting the stream.

Next page: capy search --sections-of 1 --after-section p.6
```

A `Next page:` line appears only when the source held another section after the last one shown. A page without that line is the last. A position at the last section is valid and returns an empty page:

```text
$ capy search --sections-of 1 --after-section p.7
Source 1 "numbat-manual" (durable): 7 stored sections

No sections after this position.
```

### What a page shows

The first line gives the source ID, its label, its kind and the number of sections stored for it. A fetched page is stored under its `source` label, a `|` and its URL, so its page reads `Source 42 "numbat-api|https://…"` where the receipt showed `"numbat-api"`. A transcript kept in the knowledge database from before the vault owned sessions is labelled `legacy session knowledge`; it is not a vault session. Each entry gives the section's title, the stored length of its body in bytes, and a preview of at most 500 UTF-8 bytes from the start of the body. Preview lines start with `  | `, which is not counted in the 500 bytes. The label is quoted within 512 bytes and a title within 160 bytes, counting quotes, escapes and any ellipsis. Secrets are redacted in the complete stored value before anything is shortened, and previews replace the same characters as terminal snippets do. A page shows previews only: there is no command that prints a complete section.

A page is one snapshot of stored content. Reading it does not refresh a backing file, revalidate a fetched page, renew retention or count as an access.

### Arguments

| CLI | MCP | Accepted values |
| --- | --- | --- |
| `--sections-of` | `sections_of` | The source ID as decimal digits, from 1 to 9223372036854775807, without sign, spaces or leading zeros. MCP takes a string, `"42"`; a JSON number is rejected. |
| `--after-section` | `after_section` | `p.<number>` or `t.<number>`, with the number in the same form. Requires the source ID. |
| `--limit` | `limit` | Sections per page, 1–8; the default is 3. MCP also accepts the strings `"1"` to `"8"`. |

Besides the terminal's global `--project-dir`, a browse request takes nothing else. A query word, `--source`, `--type`, `--include-kind`, or any other `capy_search` argument is rejected, even when empty or at its default, such as `queries: []` or `all_projects: false`. A position without a source ID is rejected in both modes. Invalid requests fail before the database is opened and before the MCP budget is charged.

The terminal serves the page size you ask for. `capy_search` serves at most two sections per page, then one after its shared budget tapers, whatever `limit` asks for. A `Next page:` line repeats an explicit limit and leaves out the default.

### Outcomes and recovery

| Outcome | Terminal | MCP | What to do |
| --- | --- | --- | --- |
| A page, an empty source, or a position at the last section | Exit 0 | Success | Follow `Next page:` when it is present. |
| The source ID is not stored | Exit 1 | `isError` | Get the current ID from a new receipt or a keyword hit. |
| The position is not a section of that source | Exit 1 | `isError` | Start again from the source ID alone. |
| The shared search budget is exhausted | Not applicable | `isError`, `BLOCKED` | Send the same arguments after the reset time in the reply. |
| Invalid arguments | Exit 1 | `isError`, not charged | Correct the named argument. |
| Storage failure or cancellation | Exit 1 | `isError` | Retry once the cause is resolved. |

A source ID stops working when its source is replaced by changed content or removed by cleanup. Indexing the changed file again stores a new source with a new ID:

```text
$ capy index numbat-manual.md --source numbat-manual
Indexed "numbat-manual": 8 retained sections; 849 bytes read
Source ID: 2 (list sections: capy search --sections-of 2)

$ capy search --sections-of 1
Error: source 1 is not stored in this knowledge database; it may have been replaced or removed. Get the current ID from a new capy index receipt or search result
```

The new source can reuse the old one's position numbers, so always send a position with the source ID it was printed with. The ID is checked first.

Every valid `capy_search` browse request counts once against the [shared search budget](#interrupted-batches-and-retries), together with keyword calls. That includes requests that miss, fail or are blocked. Each of those replies ends with the budget notice, which reports `Sections limited to N/page` and the reset time. With defaults, a window that is used only for browsing serves at most eleven sections: up to two on each of calls 1–3 and one on each of calls 4–8. A smaller `limit`, a last page, or a request that misses or fails shows fewer. A blocked reply looks like this:

```text
BLOCKED: shared search budget exhausted. Retry the same arguments after the reset time below; all callers of this MCP server share the window.

Shared MCP server search budget: search call #9/8 in this window. Sections limited to 0/page. Untapered calls left: 0; calls before block: 0; resets in 59696 ms (window 60000 ms; taper after 3; block after 8).
```

The source ID and position stay valid across the wait unless the source changes. The terminal command has no budget.

### The same database

Source IDs and positions belong to one knowledge database. The same number in another project's database names a different source, or none. Worktrees that share a database share its IDs. Over MCP, send the request to the server that printed the ID. In the terminal, select the same project: a command printed after an explicit `--project-dir` repeats it as an absolute path. When that path cannot be printed as one plain shell word, or holds something the secret redactor would change, the output gives the arguments in a sentence and says to add the same `--project-dir`.

### Limits

- **Unframed stored text over MCP.** The passage of a `capy_search` hit and the preview at the end of a single-URL fetch receipt are stored text, redacted and shortened but not framed. Stored text can imitate an entry header, a title, a `Source ID:` line, a `Next page:` line or a whole numbered entry, and the reply gives no reliable way to tell such lines from generated ones. Treat a passage or a fetch preview as untrusted content, like any other stored text. In a genuine hit the generated line is in the heading block, before the entry's first blank line; in a receipt it is above the `---`. That layout is an aid, not proof. As a sanity check, a section page names the source it returns on its first line, `Source 42 "<label>"`: compare the ID and label with the source you meant to open, remembering that a fetched page's label ends with `|` and its URL. The check catches a wrong source, not a wrong position inside the right one. Section previews and terminal snippets are framed and cannot imitate generated lines.
- **Cost grows with the database.** The search index does not index the source ID. A page that starts a source stored late, or reaches the end of one stored early, reads past the sections in between. On a database of 50,000 sections of 300 bytes these pages took about 55 ms from the request to the finished text, and a continuation inside a source took under 1 ms (one measurement on one x86-64 Linux laptop, encrypted database already open, warm cache; `CAPY_SECTION_PAGE_WORKLOAD=1`, `internal/store/section_workload_test.go`).
- **Very large sections.** The whole body is redacted before its preview is cut. In the same measurement, a page that shows a 1 MiB section took 0.25–0.28 s, of which 0.19–0.22 s was rendering. A separate measurement of redaction alone, on 1 MiB of similar prose, took about 0.18 s.
- **Sessions and batches.** Vault hits keep their session ID and `capy_vault_brief`; they cannot be browsed by section. Knowledge results of a global `capy_batch_execute` query carry no source ID.

The examples in this section are checked. `TestReferenceBrowseExamples` (`cmd/capy`) runs every `$ capy` command shown in this reference with the built binary, in order, and compares its output with the text below it. `TestReferenceMCPExamples` (`internal/server`) produces the inline index receipt, the first line of an unchanged receipt, and the blocked reply. The fetch receipt under [Fetched HTML pages](#fetched-html-pages) is illustrative and is not checked.

See the [design](../feat/done/knowledge-source-browsing/design.md) for the reasoning behind positions and the rejected alternatives.

## Fetched HTML pages

`capy_fetch_and_index` indexes the article a reader sees, not the whole page, so a search over a fetched manual returns its text, examples and working links rather than menus, file listings or sidebars. HTML and XHTML responses are converted to Markdown and indexed as Markdown, so a short page keeps its heading as the section title. JSON (including vendor `+json` types) and plain text are indexed as before.

**Article selection.** Capy picks the first visible, nonempty `<main>` in document order, otherwise the visible `<body>`. Inside it, a sole top-level visible, nonempty `<article>` wins; with several articles the whole `<main>` or body is kept. A repository page whose `<main>` holds a file listing next to the rendered README therefore indexes only the README. Selection and conversion ignore hidden content, navigation (`nav`, `role="navigation"`), scripts, templates, form controls, embedded frames and objects, page headers outside an article, and every `<footer>`, including one inside the article. Visibility comes from markup only: the `hidden` attribute, `aria-hidden="true"` and inline `display:none`, `visibility:hidden` or `visibility:collapse`. Content hidden by a stylesheet is indexed. `hidden="until-found"` and inactive tab panels (`role="tabpanel"`) stay, because documentation sites use them for per-language examples. `role="main"` is not treated as `<main>`; Sphinx and Read the Docs pages keep their whole body. The document title becomes the first heading when the selected article has none.

**Character sets.** The body is decoded from its byte-order mark, then the Content-Type charset, then a `<meta>` charset, defaulting to UTF-8. A header charset wins over a body that is valid UTF-8, as in browsers, so a wrong legacy header produces garbled text. A declared charset capy cannot decode fails conversion.

**Links and images.** Relative links resolve against the final URL after redirects; a `<base>` element is ignored. The requested URL remains the cache identity. A same-page fragment such as `#examples` becomes the final page URL with that fragment, so it still works in a search result. Only `http` and `https` destinations with a host and without credentials stay links. Other links render their visible text only, and a link without visible text renders nothing. Images render their alt text, never a URL or data URI. Query fields holding a recognized secret are replaced by a placeholder. A secret in a destination's path or fragment, or a `<private>` region anywhere in its decoded form, renders the link as text. Conversion never fetches the resources or pages it links to. Every request, including each redirect, sends `Accept: text/html, application/xhtml+xml;q=0.9, application/json;q=0.8, text/plain;q=0.7, */*;q=0.1`, so a URL that offers both HTML and JSON returns the HTML page.

Tables and resolved link destinations share a budget of `store.max_source_bytes`: they are the main ways the output outgrows the response body. Other parser and renderer costs are not bounded yet (see Limitations). After link destinations, every table except `role="presentation"` is charged for its grid, whether or not it ends up drawn as a Markdown table: 4 bytes per cell and 2 per row, for its own rows plus the header and delimiter rows, times its widest row. `rowspan` and `colspan` are first expanded into empty cells following the HTML table model: span values are read as HTML reads them (`"2x"` is 2), a `rowspan` ends with its row group, `rowspan="0"` fills the group, and other spans are clamped as browsers clamp them (1000 columns, 65534 rows). The renderer fills every row to the widest one, so a few bytes of markup can describe a very large grid; a page over the budget fails conversion. Tables render with single spaces around cell text rather than columns padded to a common width. Table parts outside an ordinary table structure (inside SVG or MathML, nested in a cell, or a cell outside a row) are not treated as table parts. Blockquotes and lists nested more than eight levels deep keep their text as plain blocks, because each level prefixes every line it contains. Link titles are not indexed, and an ordered list's start number is ignored when it is longer than four characters, sign included. Each kept destination costs its resolved length; the renderer may percent-encode some characters further, so a rendered destination can be up to three times its charge. The store's size check still decides admission. A path-relative link (`next.html`, `../next`) costs at least the length of the final URL's directory, kept or dropped, so a page with very many `../` links under a long directory can be refused even though the same links written root-relative (`/docs/next`) fit.

**Redaction and size.** Each `<private>` region is replaced by a `[REDACTED]` marker before parsing. A page whose `<private>` boundaries are ambiguous (no end tag, a stray end tag, or markup the HTML parser and the redaction pass read differently) is refused, as is a page that combines `<private>` markup with any CDATA section. Recognized secrets are redacted in the parsed text and attributes, and again after rendering with Markdown escapes ignored. The second pass catches a token split across inline elements, which renders as `ghp\_…`, and removes the rest of a split token whose first part was already redacted. Placeholders appear escaped (`\[REDACTED\_SECRET]`, or `\[REDACTED\_SECRET\]` when inserted after rendering), so they never form a Markdown link with nearby text. The preview and the stored text are the same sanitized Markdown. For HTML, `max_source_bytes` therefore measures the redacted Markdown: a page over the limit only because of private regions or secrets is admitted ([ADR-022](../adr/022-source-size-guard-and-db-bloat-prevention.md)).

**Failures keep the last good copy.** A page with no visible text after selection, typically a client-rendered application shell, is reported and indexes nothing. The previous copy and its validation time stay, and the attempt counts as a cache miss. A one-sentence page, or one whose only visible text is a placeholder such as “Loading…”, counts as content and replaces the source. Charset, `<private>`, parse and table or link budget failures behave the same way. In a batch, the failed URL gets a `✗` line and the other URLs still index.

```text
Fetched and indexed **3 sections** (1.2KB) from: "numbat-api"
Source ID: 42 (list sections: capy_search({"sections_of":"42"}))
Indexed as **durable**
Fetch freshness: 86400000 ms. Use force: true to re-fetch. General cleanup preserves this source while it is durable.
Use search(queries: [...], source: "numbat-api") for specific lookups.

---

# Numbat API

The client exposes two calls.
…
```

The second line of a single-URL receipt is the stored page's source ID. It appears on a fresh fetch, on an unchanged revalidation (`Revalidated, unchanged — retained **3 sections**`) and on a cache hit, and it [lists the page's sections](#browse-a-source-by-section). Two URLs fetched under one `source` label are separate sources with separate IDs. The label after `from:` is quoted display text, as on an [index receipt](#file-and-directory-indexing). When it cannot serve as a `source:` filter, the receipt for an ephemeral page names `include_kinds: ["durable","ephemeral"]` instead. The page text below `---` is stored text and is not framed; see [limits](#limits). A multi-URL fetch reports one line per URL without source IDs.

```text
No readable content in https://app.example.com/docs: the page has no visible text after article selection (possibly a client-rendered shell); any previously indexed copy and its validation time are unchanged.
Index error: converting fetched HTML: rendered tables and resolved link destinations exceed the 4096-byte source limit (configure store.max_source_bytes to adjust)
Index error: converting fetched HTML: ambiguous <private> region boundary
✗ https://app.example.com/docs — no readable content: the page has no visible text after article selection (possibly a client-rendered shell); any previously indexed copy and its validation time are unchanged
```

**Limitations.** Capy does not run JavaScript, so a page that renders its text client-side has no readable content. A secret split by formatting markup (`<b>ghp_</b>…`, rendered `**ghp\_**…`) is not recognized. Documentation examples that look like credentials, such as `api_key=` followed by 20 or more letters and digits, are redacted with their key name, as in other indexed sources, so a search for that example finds nothing. Fragment links copy the final URL's query, including capability parameters the sanitizer does not recognize (`sig`, `X-Amz-*`) when a docs URL redirects to a signed URL. A page whose only content is an image counts as having no readable content. SVG labels shown only through `<use>` are dropped. A page whose only content is one heading is stored with the section title `Content` instead of that heading. Links on a page whose final URL has an IPv6-literal host are stored with percent-encoded brackets (`http://%5B2001:db8::1%5D/…`) and do not work. An XHTML page that declares a legacy encoding only in its `<?xml … encoding=…?>` declaration is decoded as UTF-8. Conversion has no deadline: the renderer rescans the rest of a line for every `[`, so a line with tens of thousands of them takes seconds to convert, growing quadratically. Script text that contains both literal `<private>` and `<![CDATA[` strings refuses the page.

## Fetch freshness and statistics

Freshness starts at the last successful remote validation. Unchanged successful fetches report “revalidated, unchanged,” renew freshness, and preserve the section count. Hits and searches do not renew it. Failed fetching, conversion, or indexing leaves the previous entry intact; an HTML conversion failure is an error rather than a raw-HTML cache entry.

`ttl` uses milliseconds; omitted uses configured fetch hours, and zero or `force: true` bypasses cache. One top-level TTL applies to all URLs in a batch, including serialized `requests`, without being persisted. Accepted values are integral numbers or trimmed decimal digit strings from 0 through 9,223,372,036,854. Null, negatives, fractions, nonfinite/overflow values, and string signs, decimal points, or exponents fail before work. A 500 ms entry expires at exactly 500 ms.

Freshness does not extend retention. An old ephemeral source can expire after a successful unchanged validation; choose durable storage for lasting references.

Fetch connects only to public addresses: loopback, private, link-local (cloud metadata), CGNAT shared space and the other ranges listed under [SSRF protection](../architecture.md#ssrf-protection) are refused, including after a redirect. It connects directly and does not use `HTTP_PROXY` or `HTTPS_PROXY`, because a proxy would carry requests past that check. On a network that reaches the web only through a proxy, fetch fails, and the error says that it does not use the proxy.

Typed temporary DNS failures, uncanceled network timeouts, and unreachable-network errors may suggest one retry. There is no automatic retry. Cancellation, SSRF blocks, missing DNS names, certificate/permission failures, and HTTP/body/index errors do not get that hint.

Statistics count cache hits and attempted misses, including failures and force/zero-TTL bypasses. Malformed URLs, SSRF blocks, platform redirects, and cancellation before dispatch count as neither. Hit rate is `n/a` with no eligible outcomes; displayed default freshness is configuration, not remaining session time. Byte savings are estimates. Percentages use one decimal and remain below 100% if any bytes returned. A successful `purge_all` resets counters while preserving uptime. See [fetch implementation](../architecture.md#fetch-and-index-capy_fetch_and_index).

## Cleanup and older chunks

General cleanup previews expired or oversized ephemeral and legacy knowledge-session sources. Cleanup preserves a durable source at every age and size, including after a reduction in `store.max_source_bytes`. Reindexing or refetching the label as ephemeral makes its indexing age and size eligible for cleanup again. To delete one, use its exact label with `capy cleanup --source <label> --force` or MCP `source` and `dry_run: false`. Vault archives have a separate lifecycle.

The CLI or MCP server running cleanup enforces this policy. Older binaries sharing the same knowledge database can still evict durable sources under their earlier rules.

- `capy cleanup --force` or MCP `dry_run: false` applies requested eviction.
- MCP `purge_ephemeral: true` restricts eviction to **expired** ephemeral sources; it does not clear all recent scratch output. CLI `--kind ephemeral` has the same TTL restriction.
- `source` selects an **exact** label for eviction, unlike search's substring selector.
- MCP `purge_all: true` resets the selected knowledge database when paired with `dry_run: false`.
- `vacuum` reclaims freelist space; `optimize` rebuilds FTS indexes and vacuums to reclaim index bloat.

Standalone `capy cleanup --optimize` / `--vacuum`, or equivalent MCP flags without an eviction mode, run immediately despite the default dry-run value. Combined with eviction, reclamation follows it and is skipped on dry runs. See [reclamation rationale](../adr/029-fts-tombstone-bloat-reclamation.md).

New or changed plaintext sources, including malformed-JSON fallback, use chunks of at most 4,096 bytes. Markdown and structured JSON may exceed that limit. Same-hash content keeps its older chunks. To repair an oversized legacy plaintext source, first retain its original content, evict its exact label using `capy_cleanup` with `dry_run: false`, then index the original content/path under the same label. See [chunk limits](../adr/022-source-size-guard-and-db-bloat-prevention.md).
