# Structured knowledge section tasks

> [Design](design.md) · [Implementation plan](implementation.md) · [Review resolution](review-design-2026-11-23.md#resolution-after-recheck)
>
> Status: ready for implementation, tasks pending
>
> Created: 2026-11-23
>
> Feature base: <full commit SHA recorded by `$kk:implement` at implementation start>
>
> Not Doing: vault/run repartitioning, historical rebuild, search-result formatting

## Task 1. Bound Markdown sections

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Markdown ingestion](implementation.md#markdown-ingestion) · [Shared titles](implementation.md#titles-shared-by-both-formats)

- [ ] 1.1 Implement the physical-line detector, shared fence recognition and ATX heading stack. Test the first-line indentation, inline-span, late-fence and shebang cases alongside ordinary prose.
- [ ] 1.2 Keep the full source heading and fitting fenced example in bounded ordered bodies. Cover heading-only input, a Unicode table row, an oversized/unclosed fence, spare-space overlap and code/prose filtering of continuations. Preserve the vault splitter.
- [ ] 1.3 Finalize bounded titles once per newly partitioned structured source. Exercise duplicate headings, a literal collision suffix and long common prefixes. Retrieve both distinct answers in one shared-term search and a heading word past byte 256.

## Task 1b. Select the parser on refresh and fetch

- **Status:** pending
- **Depends on:** Task 1
- **Size:** S
- **Can run in parallel with:** Tasks 2 and 2b
- **Docs:** [File and fetch selection](implementation.md#file-and-fetch-selection)

- [ ] 1b.1 Pass the fresh detection result from the bounded changed-file read through the existing guarded replacement. Check changed and same-hash historical files, selection on file/directory indexing and the concurrent replacement guard.
- [ ] 1b.2 Route native and converted Markdown, JSON and plaintext by normalized media type in single and batch fetch. Exercise a cache hit and unchanged revalidation. Preserve retained type/count, validation time semantics and indexing age.

## Task 2. Keep JSON records identifiable

- **Status:** pending
- **Depends on:** Task 1
- **Size:** M
- **Can run in parallel with:** Task 1b
- **Docs:** [JSON ingestion](implementation.md#json-ingestion)

- [ ] 2.1 Decode one complete sanitized document, keep numeric spellings, redact complete decoded strings/keys and handle invalid input with the existing plaintext fallback. Test identity selection using a large numeric ID and valid empty containers.
- [ ] 2.2 Encode and pack complete fitting array elements by actual compact bytes. Preserve array order, named child paths, duplicate-ID title uniqueness and the exact singleton wrapper boundary. Verify one batch for the small-row fixture in both FTS tables.

## Task 2b. Split oversized JSON fields and values

- **Status:** pending
- **Depends on:** Task 2
- **Size:** M
- **Can run in parallel with:** Task 1b
- **Docs:** [JSON contract and worked example](design.md#json) · [Encoding and packing](implementation.md#json-ingestion)

- [ ] 2b.1 Group fitting fields of an oversized object and descend on over-budget fields/elements. Verify two groups for the 161-field row, including both ends, and exercise a nested/mixed array and distinct keys with the same redacted spelling. Bound intermediate encoding and path construction.
- [ ] 2b.2 Keep row identity on all pieces. Retain detached key text, escape-safe string/number fragments, ordered part titles and code classification. Check long-key suffix retrieval and shared field identity for clipped siblings, synthetic redaction, exact reassembly and the public `upland` result.

<a id="task-3-verify-and-document-the-feature"></a>

## Task 3. Final verification

- **Kind:** final-verification
- **Status:** pending
- **Depends on:** Task 1, Task 1b, Task 2, Task 2b
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Acceptance checks](implementation.md#verification)

### Subtasks

- [ ] 3.1 Run `$kk:test` with `-tags fts5` and both synthetic keys across store, file ingestion, fetch and search. Compare ordered title, body and type tuples and byte lengths in both FTS tables. Check public CLI and MCP answers, historical same-hash retention and vault window parity. Compare `make bench-quality` with the immediate pre-change baseline using identical fixtures.
- [ ] 3.2 Run `$kk:document` on the tool reference and ADR-002, ADR-003 and ADR-022. Describe the shipped format, byte limits, unchanged historical rows and the exact-label reindex procedure.
- [ ] 3.3 Run `$kk:review-code` with Go guidance on shared fence recognition, title collision handling, JSON byte accounting, bounded encoding and the guarded refresh transaction.
- [ ] 3.4 Run `$kk:review-behavior` across inline, file, directory, refresh and single and batch fetch paths. Check parser selection, unchanged revalidation, malformed JSON fallback and retrieval of repeated headings and split records without changing vault windows.
- [ ] 3.5 Run `$kk:review-security` on untrusted files and fetched content. Check source size limits, single-line titles and redaction of decoded keys, identities and values before splitting. Verify synthetic secrets stay out of titles and bodies in both indexes.
- [ ] 3.6 Run `$kk:review-spec` against the design, implementation plan and Tasks 1, 1b, 2 and 2b while Task 3 remains in progress. Verify distinct titles of at most 256 bytes and bodies of at most 4,096 bytes. Trace part order and record identity from ingestion to public search.
- [ ] 3.7 Record each review verdict separately. Resolve material findings and agree on follow-up for nonblocking items with the user. Track outstanding work and next actions in GitHub issues before closing.
- [ ] 3.8 Once verification is complete, move the feature documents to `docs/feat/done/` and repair Markdown references.

Record the tutorial and `upland` answers and actual packing counts separately from retrieval scores. Investigate and resolve flagged Markdown or JSON quality regressions before release. Broaden coverage if shared splitting, refresh or retrieval changes affect other formats or vault windows.

## Dependency Graph

```text
Task 1 ─┬─> Task 1b
        └─> Task 2 ─> Task 2b

Tasks 1, 1b, 2, 2b ─> Task 3
```
