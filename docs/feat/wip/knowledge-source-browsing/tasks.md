# Knowledge source browsing tasks

> [Design](design.md) · [Implementation plan](implementation.md) · [Design review](review-design-2026-11-23.md)
>
> **Status** Pending · **Created** 2026-11-23
>
> **Not Doing** Full-body export, source catalog, rank pagination, vault or run envelope changes.

## Task 1. Open an indexed source in the terminal

- **Status:** done
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Terminal page](implementation.md#terminal-page) · [Index receipt](implementation.md#index-receipt)

### Execution context

- **2026-12-01 · observed** Baseline `d107e25` (master, clean worktree). `cmd/capy/search.go` requires at least one positional argument and has no source-ID output. `cmd/capy/index.go` re-reads an unchanged source by label after commit, as does `internal/knowledge/directory.go` (`indexFile`). `stmtFindSourceByLabel` is used only by the index transaction.
- **2026-12-01 · observed** `chunkContent` always returns at least one chunk, so a zero-section source can only come from `IndexChunked` with no chunks or from historical data. The empty-source fixture uses `IndexChunked`, which also produces a legacy `session` row.
- **2026-12-01 · inferred** Task 1 covers the terminal page and the CLI index receipt. MCP receipts, MCP ranked-hit positions and the fetch receipt stay with Tasks 2–3, so `internal/server` formatters are unchanged here.
- **2026-12-01 · observed** Where things live, for Tasks 2–3: ID and position parsing, the page read, limits and display budgets are in `internal/store/inventory.go` (`ParseSourceID`, `ParseSectionPosition`, `SectionPosition.String`, `GetSectionPage`, `ErrSourceUnavailable`, `ErrPositionNotInSource`). Parse errors never echo input and carry no field name, so a caller prefixes its own. Display helpers shared by CLI and MCP are in `internal/terminal/display.go` (`BoundedText`, moved unchanged from the CLI; `PreviewLines`; `QuotedField`, which bounds the finished quoted text). Page rendering itself is in `cmd/capy/search.go` and is not shared yet.
- **2026-12-01 · observed** `IndexResult.RetainedChunks` is set on both index outcomes. `TotalChunks`/`CodeChunks` keep their earlier meaning (zero on ordinary same-hash indexing), so `internal/server/tool_index.go` still prints zero counts for an unchanged inline or file index until Task 3.3 switches it.
- **2026-12-01 · observed** Printed browse commands (receipt, page continuation, foreign-position error) go through `projectHint.searchCommand` in `cmd/capy/knowledge.go`. An explicit `--project-dir` is repeated as an absolute path when it is a plain shell word that the secret redactor leaves unchanged; otherwise the output gives the arguments in a sentence that cannot be pasted as a command. This came out of review: source IDs repeat across databases, so a pasted command without the flag could open another project's source with exit 0. [Design: user contract](design.md#user-contract)
- **2026-12-01 · observed** `ContentStore.afterSectionSourceRead` is a test-only seam (nil in production) called inside the page's read transaction. `TestGetSectionPageSnapshotDuringReplacement` uses it to commit a replacement mid-read. Without the transaction both subtests fail.
- **2026-12-01 · observed** The test suite fails in `internal/config`, `internal/hook`, `internal/security`, `internal/vault`, `internal/knowledge` (`TestDirectoryFollowSymlinksIdentity`, `TestIndexDirectoryRootAdmission`) and `cmd/capy` (`TestGeneratedLaunchVaultMigration`, `TestVaultCodex_RestoreDefaultRootIsCodexHome`) when the temp directory is reached through a symlink, which is the macOS default (`/var/folders/…`, `/tmp`). All of them pass on this tree with `TMPDIR` set to a canonical path such as `/private/tmp/<dir>`. Not checked: whether the identical set fails at `d107e25` under a symlinked temp path.
- **2026-12-01 · review** `/kk:review-code` isolated, four rounds. Reviewers: internal `code-reviewer`, and codex through PAL clink (OpenAI, provider assumed from the shipped client name; `claude` excluded as the authoring provider, `agy` not installed, `gemini` retired). Both raised the missing project selection on printed commands and bidirectional controls in previews; both are fixed. Also fixed: project path echoed without a redaction check, a snapshot test that did not prove a mid-read replacement, a receipt test that only covered the layer below the command, and CLI fixtures that depended on the temp root's characters or on an enclosing Git checkout. Final outcomes: internal reviewer APPROVE for Task 1 code (round 3; it did not see the round-4 test-only delta); codex COMMENT (round 4) with two low-severity notes, both applied afterwards (`--respect-gitignore=false` in the directory receipt fixture; help wording).
- **2026-12-01 · deferred** *Owner: Task 2.1.* The `--sections-of` help text, the unavailable-source error and the syntax error for positions name only the index receipt (or "a search hit or page") as where IDs and positions come from. CLI keyword hits print neither until Task 2.1. Next action: when 2.1 lands, mention keyword hits in `cmd/capy/search.go` help and in the unavailable-source error. Verify with the Task 2 CLI tests.
- **2026-12-01 · deferred** *Owner: Task 3.* Move the MCP formatters (`internal/server/search_reply.go` `displayField`/`argPreview`, index and fetch receipts) onto the shared helpers where their budgets match, and decide whether page rendering moves out of `cmd/capy`. Three display helpers overlap today (`terminal.EscapeField`, `terminal.BoundedText`/`QuotedField`, `server.displayField`). Verify with Task 3.4.
- **2026-12-01 · deferred** *Owner: Task 4.* Not done here: page timing and query plans on the 50,000-section fixture, including full-field redaction cost on an oversized legacy body (4.1); the search-quality benchmark comparison (4.2); `docs/reference/tools.md` for the new receipt line, `--sections-of`, and the project-selection rule (4.3). `-race` was run for `internal/store`, `internal/knowledge`, `internal/terminal` and the browse-related `cmd/capy` tests only, not for `internal/server` or all of `cmd/capy`.
- **2026-12-01 · observed** Unrelated to this task: `gofmt -l` lists `cmd/capy/recovery_view_test.go` at `d107e25`. Left untouched; unassigned.
- **2026-12-01 · verified** On the final working tree (branch `knowledge-source-browsing`, base `d107e25`, uncommitted), macOS 27.2 arm64, synthetic `CAPY_DB_KEY`/`CAPY_VAULT_KEY`, `TMPDIR=/private/tmp/capy-canon`: `go vet -tags fts5 ./...` reported nothing; `go test -tags fts5 -count=1 ./...` passed in all 21 packages; `go test -tags fts5 -race -count=1 ./internal/store/... ./internal/knowledge/... ./internal/terminal/...` passed; `-race` on `TestSearchSections|TestSectionPageOutput|TestIndexReceipt|TestSearchCommand|TestIndexCommand` in `./cmd/capy/` passed. Two one-line changes followed that run (help wording in `cmd/capy/search.go`; `--respect-gitignore=false` in one test fixture); afterwards `go vet ./cmd/capy/` and the `TestSearchSections|TestSectionPageOutput|TestSearchCLI|TestIndexCLI|TestIndexReceipt|TestSearchCommand|TestIndexCommand|TestKnowledgeSearchOutput` tests in `./cmd/capy/` passed, and the full suite was not repeated. The CLI tests also passed with a temp root containing spaces. Mutation checks: the snapshot test fails without the read transaction, and the "report after the label is replaced" tests fail with a post-commit label lookup restored.

- [x] 1.1 Add the typed position and snapshot page query in `internal/store/inventory.go`. Validate membership in the selected FTS table, bind both IDs as integers, seek strictly past the rowid and read bodies only for displayed rows.
- [x] 1.2 Add `--sections-of` and `--after-section` to CLI search. Share field rendering for redaction, controls, byte limits and UTF-8 clipping. Preserve cancellation, close and writer errors.
- [x] 1.3 Return the retained count with the source ID in the index transaction. Show both on single-file CLI receipts and use each committed count in directory totals. Exercise unchanged content with historical chunks and a replacement between commit and reporting. Verify the receipt and directory sum describe the committed results.
- [x] 1.4 Follow emitted CLI continuations through colliding label substrings, a numeric label, an empty source and a final partial page. A cursor at the last row succeeds empty. Check exit 1 for an orphan cursor, mixed flags, a foreign cursor, an evicted/replaced ID, a forced query error, cancellation and writer failure. Verify a concurrent replacement yields one coherent snapshot and that browse performs no backing-file refresh or access update.

## Task 2. Continue directly from a ranked hit

- **Status:** pending
- **Depends on:** Task 1
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Continue after a ranked hit](implementation.md#continue-after-a-ranked-hit)

- [ ] 2.1 Carry the actual knowledge FTS table and `c.rowid` of the winning row through search. Print both the start-of-source ID and the after-hit position in CLI ranked results. Keep retrieval scores and ordering.
- [ ] 2.2 Put repeated headings around section 80 in a longer fixture and deliberately offset rowids across the mirrors. Cover winners from each table, including a trigram winner after fusion. Use the emitted position to obtain exactly section 81. Check the same positions after unrelated deletion and store optimize/rebuild/VACUUM. A hit at the end yields a valid empty page.

## Task 3. Browse and discover source IDs over MCP

- **Status:** pending
- **Depends on:** Task 2
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [MCP page](implementation.md#mcp-page) · [Single-URL fetch receipt](implementation.md#single-url-fetch-receipt)

- [ ] 3.1 Add the schema and mode switch in `tools.go` / `tool_search.go`. Validate by argument presence and raw browse limit before budget admission. Check orphan cursors, mixed selectors (including empty arrays), limits 1/8/9, malformed tags, leading zeros, overflow, numeric JSON IDs and a real matching ID above 2^53. Keep ordinary keyword behavior for the same literal-numeric label.
- [ ] 3.2 Emit source IDs and positions on MCP ranked knowledge hits. Follow a hit to the next section through stdio, then page through taper, block, retry after reset and EOF. Check call counts, effective size, reset notice and `IsError` for each [outcome](design.md#outcomes). A legacy knowledge session row can be opened with the vault disabled. A vault hit uses its own identity.
- [ ] 3.3 Show safe labels, source IDs and accurate counts on inline/file index receipts and single-URL fetch receipts. Extend the existing cache metadata SELECT. Fetch two URLs under one friendly label and open each from its fresh, cache-hit and unchanged receipt. Replacing the source makes its former ID unavailable. Check directory and multi-URL aggregate behavior.
- [ ] 3.4 Exercise a long multibyte label and title, quotes and backslashes that expand when escaped, a synthetic secret straddling the cutoff, an embedded NUL/newline and an oversized legacy body. Check finished metadata bytes in browse, receipts and MCP headers/hints, and the existing pre-quote CLI keyword limits. Copy the source/position and verify the full stored body length and the bounded preview.

## Task 4. Verify cost and publish the operator contract

- **Status:** pending
- **Depends on:** Task 3
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Verification workload](implementation.md#verification)

- [ ] 4.1 Record first, interior, final partial and EOF query plans and full-page medians on the encrypted 50,000-section fixture, plus the oversized-field result. Resolve a missed interactive target before closing the task.
- [ ] 4.2 Run `$kk:test` on the affected Go suites with FTS5 and both synthetic keys. Compare `make bench-quality` to the pre-change baseline. Verify keyword hit order, source filters, fetch freshness and directory aggregates through their ordinary entry points.
- [ ] 4.3 Use `$kk:document` to update help and the public tool reference. Show how to start, continue after a hit, retry a blocked page in the same DB and recover a missing source. Run `$kk:review-code` and `$kk:review-spec` and record the verification results here.

## Dependency Graph

```text
Task 1 -> Task 2 -> Task 3 -> Task 4
```
