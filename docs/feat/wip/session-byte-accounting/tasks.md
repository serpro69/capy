# Session byte accounting tasks

> Design: [Design](design.md)
>
> Implementation: [Implementation plan](implementation.md)
>
> Status: ready for implementation, tasks pending
>
> Created: 2026-11-23
>
> Feature base: <full commit SHA recorded by `$kk:implement` at implementation start>
>
> Not Doing: durable analytics, per-agent attribution, billing

## Task 1. Account for index and fetch replies

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** Task 2
- **Docs:** [Index and fetch replies](implementation.md#index-and-fetch-replies)

- [ ] 1.1 Carry submission evidence from `knowledge.FileResult`. In `handleIndex`, track inline and file errors after submission, and each directory summary once. Compare a rejected inline submission, unchanged files, a refused oversize file, an empty submitted file with a store error, and a partial directory against their actual reply and input deltas.
- [ ] 1.2 In single and batch fetch, show exact admitted body and successful index-input sizes. Count eligible single-fetch error replies and keep one final batch reply. Keep per-URL cache outcome accounting in its existing paths.
- [ ] 1.3 Verify HTML conversion, TTL hit, unchanged revalidation, conversion and store failures, and a transport failure against the two receipt sizes where applicable, input counters, cache outcomes and returned text. Include an invalid request as a control. [Acceptance cases](implementation.md#verification)

## Task 2. Read the knowledge inventory safely

- **Status:** pending
- **Depends on:** —
- **Size:** S
- **Can run in parallel with:** Task 1
- **Docs:** [Concurrent knowledge inventory](implementation.md#concurrent-knowledge-inventory)

- [ ] 2.1 Protect the knowledge pointer in `server.go`, publish the configured handle once and use the synchronized optional accessor in `handleStats` and shutdown. Release the pointer lock before inventory queries or close.
- [ ] 2.2 Run a cold stats-only control and a concurrent first index and report under `-race`. Check that the subsequent report shows the initialized knowledge inventory. Retain the read-only run inspection tests.

## Task 3. Report the workload and the cost of reading it

- **Status:** pending
- **Depends on:** Tasks 1 and 2
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Workload totals](implementation.md#workload-totals) · [Report overhead](implementation.md#report-overhead)

- [ ] 3.1 Split knowledge and HTTP input counters in `SessionStats` and their producers. Retire the duplicate sandbox accumulator. Keep owner-completion accounting for observed and captured bytes. Add the interval start to construction, snapshot and reset.
- [ ] 3.2 In `handleStats`, derive workload rows, exact byte totals and report overhead from one snapshot. Show the byte reduction for positive input, the zero-input state and the separate cache heuristic. Replace the legacy multiplier, token estimates and context claims. Assert the example, equality, excess returns, rounding edge, cache-only interval, empty and input-only reports, and two 60 B tool rows.
- [ ] 3.3 Compare two idle reports and their exact overhead delta. Exercise dry-run and real purge, a yielded run completing after reset, and repeated structured reads through the public MCP handler. Verify incomplete capture and multi-child completion once, then exercise concurrent snapshot/reset and completion with `-race`. [Acceptance cases](implementation.md#verification)

<a id="task-4-verify-and-document-the-feature"></a>

## Task 4. Final verification

- **Kind:** final-verification
- **Status:** pending
- **Depends on:** Task 1, Task 2, Task 3
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Verification](implementation.md#verification) · [ADR-013 decision](../../../adr/013-configurable-fetch-ttl.md#workload-byte-reporting-decision-2026-11-23)

### Subtasks

- [ ] 4.1 Run `$kk:test` for knowledge and server accounting with CGO, `-tags fts5` and both synthetic keys. Include the focused race cases, existing capture and cache checks and the repository test suite. Update assertions for retired counters and labels. Compare the rendered report with the [worked examples](design.md#workload-byte-reduction-estimate).
- [ ] 4.2 Run `$kk:document` on `toolStats` in `internal/server/tools.go`, the README tool summary, `docs/architecture.md` and the tool and run references. Explain interval attribution, tracked errors, text and structured response sizes, both fetch receipt sizes and the cache heuristic. Mark the ADR-013 decision implemented when the report ships.
- [ ] 4.3 Run `$kk:review-code` with Go guidance on store publication and shutdown, snapshot and reset locking, integer arithmetic and the single accounting point for each reply and run completion.
- [ ] 4.4 Run `$kk:review-behavior` on rejected and partial submissions, fetch errors and cache hits, idle reports and purge boundaries. Check that late batch children count once at completion and repeated reads add replies and response bytes without recounting run output.
- [ ] 4.5 Run `$kk:review-security` on index and fetch policy checks, knowledge handle publication and read-only inventories. Verify cold stats create no knowledge handle or run store and new measurements expose no credentials, submitted content or run output.
- [ ] 4.6 Run `$kk:review-spec` against the design, implementation plan, ADR-013 reporting decision and Tasks 1–3 while Task 4 remains in progress. Reconcile each producer with the interval totals, keeping captured bytes, report overhead and cache estimates outside the reduction denominator.
- [ ] 4.7 Record each review verdict separately. Resolve material findings and agree on follow-up for nonblocking items with the user. Track outstanding work and next actions in GitHub issues before closing.
- [ ] 4.8 Once verification is complete, move the feature documents to `docs/feat/done/` and repair Markdown references.

Record measured deltas against the complete returned text or serialized MCP result and the focused race outcomes. Broaden coverage if changes affect shared response tracking, store lifecycle or completion callbacks outside these cases.

## Dependency Graph

```text
Task 1 ─┐
        ├─> Task 3
Task 2 ─┘

Tasks 1, 2, 3 ─> Task 4
```
