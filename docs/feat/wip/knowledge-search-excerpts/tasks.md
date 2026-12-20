# Knowledge search excerpt tasks

> [Design](design.md) · [Implementation plan](implementation.md) · [Review resolution](review-design-2026-11-23.md#resolution-after-recheck)
>
> Status: pending implementation · Created: 2026-11-23
>
> Feature base: <full commit SHA recorded by `$kk:implement` at implementation start>
>
> Not Doing: rank changes, cross-request paging, ingestion changes, run/vault presentation

## Task 1. Accept pasted keyword boundaries

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** Task 2
- **Docs:** [Keyword normalization](implementation.md#keyword-normalization)

- [ ] Normalize NUL before both FTS query builders, fuzzy correction, reranking and the vault's non-raw per-line quoting. Apply the normalized blank check to vault chunks. Exercise direct strict knowledge, federated knowledge/vault, dedicated vault and run retrieval with a two-term query.
- [ ] Normalize every parsed `capy_search` keyword before admission. Exercise the alias, native and serialized arrays, a mixed valid/blank batch and ordinary stopword/punctuation controls. Check that invalid requests leave the shared counter untouched and a valid batch advances it once.
- [ ] Compare a fuzzy and an entity-boosted NUL query with their space equivalents. Confirm raw vault receives the original expression and run admission, saved batch queries and result ordinals retain their contracts.

## Task 2. Show the strongest passage on both surfaces

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** Task 1
- **Docs:** [Passage selection](implementation.md#selecting-and-displaying-a-passage)

### Execution context

- **2026-12-08 · observed** From [knowledge source browsing](../../done/knowledge-source-browsing/tasks.md) Task 2: the CLI now prints each snippet line behind a `"  | "` gutter (`writeKnowledgeSearch` in `cmd/capy/search.go`, through `terminal.PreviewLines`), with two generated browse lines above it. The gutter keeps stored text from posing as those lines, so the shared selector must keep it. Two things are open for this task: whether gutter bytes count toward the 1,500-byte body, and CRLF, which `PreviewLines` shows as U+FFFD plus a line break where this design normalizes it to LF. The browse position names the whole stored section, so `Sections after this result` continues after the section even when the excerpt comes from its middle.

- [ ] Replace the MCP window collector and CLI prefix path with the shared selector. Pass query and winner's highlights through both public paths. Preserve CLI quoting, cancellation and output errors. Apply source/title redaction, one-line MCP escaping and the two per-field bounds independently of the compact-replies rollout.
- [ ] Return fitting display-safe bodies in full. For long bodies, score visible term groups, exact identifiers and validated marker locations. Reserve omission bytes, choose contiguous lines or a rune-safe slice of an oversized line, and exercise first-nonblank opening context.
- [ ] Compare the same late answer on CLI and MCP. Exercise short/full and title-only bodies, a repetitive weak prefix, invalid UTF-8, CJK, case folding, literal controls and secret redaction before a prospective cut. Check long multibyte metadata with an embedded newline and a synthetic credential.

## Task 2a. Recover body evidence across retrieval layers

- **Status:** pending
- **Depends on:** Task 2
- **Size:** M
- **Can run in parallel with:** Task 2b
- **Docs:** [Match evidence](implementation.md#match-evidence)

- [ ] Retain display-only evidence for the winning content across both FTS layers and the fuzzy merge on the two knowledge display paths. Keep the original ranking highlight and winning metadata. Reject alternate marks from different content under the same source/title.
- [ ] Use the title `migrating` fixture to demonstrate the late body answer on both surfaces even when trigram wins. Exercise repeated synonyms, a corrected-only hit and a same-title/different-body collision. Distinguish a valid unmarked body with an incidental substring from invalid offsets with a safe synonym or no recoverable match. Compare ranking fields to the baseline.

## Task 2b. Preserve the matching code example

- **Status:** pending
- **Depends on:** Task 2
- **Size:** M
- **Can run in parallel with:** Task 2a
- **Docs:** [Passage and fence rules](design.md#choosing-a-passage) · [Windows and cost](implementation.md#windows-and-cost)

- [ ] Recognize backtick and tilde fences with the agreed opener and closer grammar. Prefer a complete fitting fenced identifier over an otherwise tied prose mention. Handle an oversized fence, one giant line, a shorter inner delimiter and a historical partial block using available source bytes.
- [ ] Verify the exact `RetryBudget` signature and return value through CLI and MCP, plus a prose-only control. Assert valid UTF-8, the visible slice and marker-inclusive byte count at the fit boundary. Check that an absent delimiter is never emitted as source text.
- [ ] Check scorer allocation growth on repetitive legacy bodies of increasing size with the best match near EOF. Separate selection workspace from full-field sanitization and input/highlight bytes.

## Task 3. Show a fitting JSON record

- **Status:** pending
- **Depends on:** Tasks 2a and 2b
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [JSON record selection](implementation.md#selecting-a-json-record)

- [ ] Carry source format alongside existing knowledge-specific coordinates. For eligible complete arrays rank whole records, select the winner, then fit its exact safe slice or a marked passage under the remaining item-label budget.
- [ ] Exercise a large exact-ID winner next to a fitting weak neighbor, two distinct IDs with common keys, a title-only hit, and escaped text with a distinctive value. Check whole-array fit, label-inclusive fit and one byte over, the 64 KiB threshold, mixed/trailing/partial values and JSON-looking plaintext.

<a id="task-4-verify-and-document-the-feature"></a>

## Task 4. Final verification

- **Kind:** final-verification
- **Status:** pending
- **Depends on:** Task 1, Task 2, Task 2a, Task 2b, Task 3
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Verification](implementation.md#verification)

### Subtasks

- [ ] 4.1 Run `$kk:test` with both synthetic keys and `-tags fts5` across the CLI, MCP, retrieval, store, run and vault paths. Compare ordinary query order, winners, scores and mixed-corpus ranks on a fixed snapshot. Compare `make bench-quality` with the immediate pre-change baseline. Check the actual CLI and MCP answers and byte limits separately.
- [ ] 4.2 Run `$kk:document` on `cmd/capy/search.go` help, `docs/reference/tools.md` and the knowledge CLI paragraph in `docs/architecture.md`. Show a late answer, the field budgets and the ordinary-keyword NUL contract.
- [ ] 4.3 Run `$kk:review-code` with Go guidance on query normalization, highlight validation and the shared selector. Check rune and JSON offsets, linear scoring, bounded workspace and CLI error propagation.
- [ ] 4.4 Run `$kk:review-behavior` on pasted keywords, budget admission and the CLI and MCP passages. Compare NUL with space in keyword mode. Check raw vault expressions, saved run queries, compact reply references and section navigation still work.
- [ ] 4.5 Run `$kk:review-security` on legacy bodies, source labels, titles and highlight markers. Check whole-field redaction before slicing, terminal control handling, one-line MCP metadata and the CLI gutter that separates stored lines from generated commands.
- [ ] 4.6 Run `$kk:review-spec` against the design, implementation plan and Tasks 1, 2, 2a, 2b and 3 while Task 4 remains in progress. Trace winning-row evidence through both retrieval layers to the displayed fence or JSON record and its marker-inclusive 1,500-byte budget.
- [ ] 4.7 Record each review verdict separately. Resolve material findings and agree on follow-up for nonblocking items with the user. Track outstanding work and next actions in GitHub issues before closing.
- [ ] 4.8 Once verification is complete, move the feature documents to `docs/feat/done/` and repair Markdown references.

Record the fixed-snapshot comparison, public output checks and allocation measurements. Include Task 2’s decisions on gutter bytes and CRLF. Broaden regression coverage if shared retrieval changes affect vault or run results, or if excerpt spans change compact reply identity.

## Dependency Graph

```text
Task 2 -> Task 2a --+
       -> Task 2b --+-> Task 3

Tasks 1, 2, 2a, 2b, 3 -> Task 4
```
