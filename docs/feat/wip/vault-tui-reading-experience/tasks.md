# Vault TUI reading experience tasks

> Design: [design.md](design.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)
>
> Implementation: [implementation.md](implementation.md)
>
> Status: in-progress
>
> Created: 2026-12-20
>
> Feature base: 301ff39c7556ea31643319952827e20a5189a4a1
>
> Not Doing: persistent preferences, archive or index changes, CLI export or MCP format changes, exact agent UI replication, external rendering or network services

[Review decisions](review-resolution.md) explain the revised ordering. Tasks 1–18 deliver the keyboard reader. The complete mouse increment can follow separately. Task 18 verifies the keyboard release. Tasks 19–24 enable mouse capture only when complete. The [two existing fixes](review-resolution.md#verification-of-the-two-live-fixes) and the [stale clipboard error guard](review-resolution.md#implementation-readiness) must remain in place.

Use the [implementation roadmap](implementation.md) and [dependency graph](#dependency-graph) to choose work. TUI paths are relative to `internal/vault/tui/`. Each task includes its behavioral checks. Add timings in `reader_bench_test.go` as each interaction lands. Dependencies list direct prerequisites. Coordinate edits to shared files even for independent tasks.

## Task 1. Paint marker focus on visible rows

- **Status:** done
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** Task 4
- **Docs:** [Paint marker focus on visible rows](implementation.md#1-paint-marker-focus-on-visible-rows)

- [x] 1.1 Freeze raw Claude and Codex fixture bytes and counts in `reader_bench_test.go`. Record the focus baseline on the pre-implementation revision using the [measurement protocol](implementation.md#performance-and-evidence).
- [x] 1.2 Change `render.go` and `viewer.go` to paint focus in the visible window and avoid recounting long bodies.
- [x] 1.3 Verify visible and off-screen focus, wraparound and zero whole-content replacements in `marker_nav_test.go`.

### Execution context

2026-12-21 · Started at `301ff39c7556ea31643319952827e20a5189a4a1` with no staged, unstaged or untracked changes. No reader tasks had started. Task 1 keeps viewport installation on load and rewrap for scroll bounds. Normal painting uses the live focus, including during find restoration. Task 2 owns the remaining full installations.

**Observed on 2026-12-21.** Ran `CAPY_FIND_BENCH=1 go test -tags fts5 -count=1 -run '^TestReader(Fixture|FocusLatency)$' -v ./internal/vault/tui` before changing production code and again with the same harness on the candidate. Linux amd64, Intel i7-11800H, Go 1.27.2, CGO enabled, synthetic knowledge and vault keys, GOMAXPROCS=2, 100×30. The initial fixture calibration reported both digests before they were pinned. Each raw input contains 10,000 logical payload lines. The counts below matched across all three runs.

| Input | JSONL records | Bytes | SHA-256 | Decoded bodies / summaries | Display rows / markers |
| --- | ---: | ---: | --- | ---: | ---: |
| Claude | 700 | 526300 | `1f2f41a49d79dd5d6765d2403377a1aafc6d79ba1985c97022777a4a62f2d51b` | 700 / 200 | 8400 / 200 |
| Codex | 801 | 518823 | `5ed582bd47eb0c36e0c9506e3214ae5b166bb4d7702ac0f0e43e0e6466fa329d` | 600 / 300 | 7700 / 300 |

Each run measured 100 successive `]` keys from root Update through View and checked the focused marker and its displayed row. All maxima met the 100 ms limit. Allocations include the harness and exclude initial layout. These measurements cover the open reader on Linux only.

| Input | Revision | Median ms | p95 ms | Max ms | Bytes/op |
| --- | --- | ---: | ---: | ---: | ---: |
| Claude | Feature base | 2.381 | 2.950 | 4.307 | 1290598 |
| Claude | Initial change | 0.073 | 0.504 | 1.907 | 204730 |
| Claude | After tab fix | 0.096 | 0.428 | 1.819 | 209067 |
| Codex | Feature base | 2.269 | 2.943 | 4.559 | 1238616 |
| Codex | Initial change | 0.073 | 0.455 | 1.797 | 205390 |
| Codex | After tab fix | 0.096 | 0.546 | 1.726 | 210068 |

**Verification on 2026-12-21.** The new viewport replacement probe failed on the base and passed with zero replacements after the change. `go test -count=1` and `go vet` passed for `./internal/vault/tui` with both `-tags fts5` and `-tags fts5,glamour`. The tagged race run passed for `Test(ReaderFixture|Viewer_Focus|ViewerFind.*Marker|RenderTranscript|TranscriptRowsEscape|MarkerRow|ViewerCodex)`. Same-width find clear and a focus change during a pending width restore both checked the painted marker and Enter target.

**Isolated reviews on 2026-12-21.** Three fresh Codex roles reviewed checked copies of the Task 1 Go changes against the feature base, including the new benchmark. Each requested changes for the same P2 issue. A 30×12 tagged test confirmed that bypassing the viewport let literal tabs reach the terminal. Using `fitRow` restores four-space expansion before clipping. The regression test failed before the correction and passed afterward. Both suites, vet, focused race checks and timings were repeated on the corrected code.

| Review | Final verdict | Checked scope |
| --- | --- | --- |
| Code quality | APPROVE | Immutable rows, focus cost, viewport reuse and worker handoff |
| Behavior | APPROVE | Visible and off-screen navigation, wraparound, find restoration, Enter targets and row geometry |
| Security and privacy | APPROVE | Terminal escaping and clipping, exact identity on open and transcript destinations |

PAL had no API provider. Claude was the only eligible clink client and no external review ran. Corrected on 2026-12-22 on the maintainer's word: a skill defect stopped that dispatch, and no read restriction or waiver was required. Codex shared the authoring provider, agy was unavailable and Gemini was retired. No outstanding findings. Release checks remain with the later milestones.

## Task 2. Scroll and restore prepared rows

- **Status:** done
- **Depends on:** Task 1
- **Size:** M
- **Can run in parallel with:** Task 4
- **Docs:** [Scroll and restore prepared rows](implementation.md#2-scroll-and-restore-prepared-rows)

- [x] 2.1 Use explicit normal layout bounds in `viewer.go`, `viewer_targets.go` and `viewer_find.go` for pages, markers, returns and bottom clamping.
- [x] 2.2 Check raw, child, sidecar, plain find and same-width returns at a clamped final page.

### Execution context

2026-12-21 · Started at `d6c8795781e9584a066956a409890f7023120058` with Task 1 complete and no staged, unstaged or untracked changes. The viewer still installs full documents on load, rewrap and find restoration. Task 2 uses prepared row bounds for normal and plain find frames and preserves the separate raw viewport, exact session lookup and search selection. Header progress display belongs to Task 15.

**Observed on 2026-12-21.** Before the change, `TestViewerPreparedScrollBounds` found that an empty transcript installed one line for zero prepared rows. Normal and plain find now install only their own row count, height and offset alongside the immutable layout. The full join helper lives in tests. The final-page tests compare the restored offset, backing array and screen after child, raw, draft cancel and sidecar returns. The initial Glamour run folded the sidecar fixture's soft breaks onto one page. Paragraph breaks made it span multiple pages in both builds without changing the clamping assertion.

**Timings on 2026-12-21.** Ran `CAPY_FIND_BENCH=1 go test -tags fts5 -count=1 -run '^TestReaderScrollLatency$' -v ./internal/vault/tui` with the same harness at the detached feature base and Task 1, then included `TestReaderFocusLatency` on Task 2. Same synthetic keys, host, Go version, CGO, GOMAXPROCS=2, 100×30 and fixture digests as Task 1. Each scroll run checked 100 successive PgDown actions through root Update and View, including the top displayed row, offset and focus. Allocation figures exclude initial layout and include the harness.

| Input | Revision and action | Median ms | p95 ms | Max ms | Bytes/op |
| --- | --- | ---: | ---: | ---: | ---: |
| Claude | Feature base scroll | 0.135 | 0.334 | 0.645 | 250028 |
| Claude | Task 1 scroll | 0.094 | 0.294 | 0.591 | 209850 |
| Claude | Task 2 scroll | 0.089 | 0.275 | 0.600 | 209858 |
| Claude | Task 2 focus | 0.089 | 0.291 | 0.808 | 209071 |
| Codex | Feature base scroll | 0.134 | 0.309 | 0.854 | 250602 |
| Codex | Task 1 scroll | 0.093 | 0.244 | 0.762 | 210034 |
| Codex | Task 2 scroll | 0.091 | 0.290 | 0.538 | 210038 |
| Codex | Task 2 focus | 0.091 | 0.303 | 0.563 | 210078 |

**Verification on 2026-12-21.** For `./internal/vault/tui`, `go test -count=1` and `go vet` passed with both `-tags fts5` and `-tags fts5,glamour`. The latter also passed `go test -race -count=1 -run 'Test(Viewer|AppFind|App_Raw|App_OpenChild|ReaderFixture)'`. With `CAPY_FIND_BENCH=1`, the FTS5 run of `TestFind(ReferenceFixture|Latency|Lifecycle)` passed, including resize and return. The largest measured find sample was 42.007 ms. These are Linux in-process results. Release and terminal checks remain with the planned milestones.

**Review and correction on 2026-12-21.** Three isolated Codex roles reviewed the nine Go files against the task start. On the first patch (`22095347`), code review returned COMMENT for a P2 in `setSessionMeta`. Behavior and security approved their inspected paths. A root-model test reproduced the offset dropping from 33 to 32 and the focused final marker disappearing when clearing a custom project. The temporary extra row triggered a clamp before the save status occupied that row. The corrected viewer lets the root lay out the status and header together. `TestViewerFinalPageAfterProjectClear` passed in both builds. Both TUI suites and vet passed again, as did the tagged race run extended with `App_Project`. The correction did not touch the timed paths.

| Isolated review | Final patch `823ec730` | Coverage |
| --- | --- | --- |
| Code quality | APPROVE | Prepared bounds, immutable rows, restoration and metadata relayout |
| Behavior | APPROVE | Pinned viewport comparison, keys, wheel steps, marker focus, find and final-page returns |
| Security and privacy | APPROVE | Frame ownership, exact session identity, terminal safeguards and explicit clipboard delivery |

The reviewers inspected source and attributed test results to the implementation run. No outstanding findings. No external review ran. PAL had no API provider. Under the default provider mappings, Codex shared the authoring provider, agy was unavailable and Gemini was retired. No Claude review ran through clink. Corrected on 2026-12-22 on the maintainer's word: a skill defect stopped that dispatch.

**Follow-up on 2026-12-22.** A later Codex review found that a return after a height-only change moved a visible find selection to the top. The restoration logic predates this task. Task 3 records the fix.

## Task 3. Keep assistant prose and calls distinct

- **Status:** done
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Keep assistant prose and calls distinct](implementation.md#3-keep-assistant-prose-and-calls-distinct)

- [x] 3.1 Extend `internal/vault/transcript_inputs.go` and `internal/vault/transcript.go` with ordered part spans and linked detail identities. Preserve canonical search fields and existing child mappings.
- [x] 3.2 Record physical call lines at Codex `attachCall` and derive the ordered display index. Check calls around an intervening edit while scanner and export outputs remain identical.
- [x] 3.3 Resolve top-row copy by source identity in `viewer.go` and `app.go`. Separate ordinary prose parts with a blank line. Preserve continuous constructs and omit injected summaries from prose.
- [x] 3.4 Test text → call → text, literal arrows, launch-only entries, duplicate IDs, linked inputs and unchanged canonical field offsets.

### Execution context

2026-12-21 · Started at `79af322bd3a80f304e7c1da13a8673afc6b60c27` with Tasks 1–2 complete and no staged, unstaged or untracked changes. The Codex decoder keeps the assistant slot open across edit events. Task 3 preserves that behavior and the scanner, export and search fields. The viewer needs separate display order and copy ownership because several parts and appended details may share an anchor. Filtering and hidden-hit projection remain with Task 5.

**Observed on 2026-12-21.** The first mixed-copy test reproduced the injected command on the clipboard for both prose and call rows. The candidate keeps the canonical assistant body and its appended details. Normal and plain find now use the same physical display order so switching views preserves marker targets. This brings the unfiltered row mapping forward from Task 5. No new visibility controls are enabled.

**Verification on 2026-12-21.** Cancelled an initial broad run to isolate home-directory discovery. With a temporary home, synthetic keys, CGO and GOMAXPROCS=2, patch `b6562032` passed `go test -count=1` and `go vet` for `./internal/vault ./internal/vault/tui` with `-tags fts5`, and for the TUI with `-tags fts5,glamour`. Both packages passed the tagged race run restricted to `Test(Transcript|Golden|Codex(FileChange|Consumers|Decoder)|Reader|Viewer|AppFind|App_Copy)`. The new scanner, text and Markdown comparison uses synthetic Codex calls with and without the intervening edit. No archive migration or indexing changes.

**Timings on 2026-12-21.** Ran `CAPY_FIND_BENCH=1 go test -tags fts5 -count=1 -run '^Test(Reader(Fixture|FocusLatency|ScrollLatency)|Find(ReferenceFixture|Latency|Lifecycle))$' -v ./internal/vault/tui` on the same Linux host and settings as Task 2. The frozen fixture digests, counts and 100 ms checks passed. Each row below represents 100 samples on the initial patch.

| Input and action | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude focus | 0.104 | 0.356 | 0.676 | 209066 |
| Codex focus | 0.099 | 0.313 | 0.630 | 209592 |
| Claude scroll | 0.101 | 0.335 | 0.719 | 209850 |
| Codex scroll | 0.098 | 0.318 | 0.648 | 210128 |
| Find cold projection | 11.154 | 12.026 | 18.288 | 5418519 |
| Find selected resize | 10.889 | 11.689 | 11.887 | 4603824 |

**Corrections on 2026-12-21.** On the initial patch isolated code review requested changes, behavior returned COMMENT and security approved. Code and behavior both traced loss of Markdown after a leading call and loss of call B’s identity on restoration from its trailing separator. Code review also identified tab-delimited list continuations and a new allocation for single-part bodies. The tagged regression run reproduced the jump back to A and extra list breaks. Both layouts now use the same structural anchor. Intact prose keeps its renderer after leading activity, tab-delimited items retain continuations, and canonical composition again reuses a sole string. Interrupted Markdown uses literal fragments. The tests cover resized draft cancellation and the reviewers traced the same anchor through raw return.

The corrected patch repeated the timing run with unchanged inputs and passed the 100 ms checks.

| Input and action | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude focus | 0.093 | 0.289 | 0.569 | 209067 |
| Codex focus | 0.091 | 0.281 | 0.512 | 209589 |
| Claude scroll | 0.090 | 0.311 | 0.580 | 209850 |
| Codex scroll | 0.089 | 0.265 | 0.530 | 210122 |
| Find cold projection | 11.269 | 12.531 | 16.736 | 5418530 |
| Find selected resize | 10.593 | 12.175 | 14.117 | 4603832 |

**Final checks on 2026-12-21.** On patch `74cefef5`, repeated both full TUI suites, both vet checks and the same tagged race selection successfully. Rechecked the affected vault consumers with `go test -tags fts5 -count=1 -run 'Test(Transcript|Golden|ParseTranscript|Codex(Consumers|FileChange|Decoder|Parity_)|ClaudeDecoder|ScanSession|Render)' ./internal/vault`. Formatting and diff checks passed. The implementation run supplied test results to the isolated Codex reviewers, who traced the 13 Go files against the task start and rechecked the five corrected files.

| Isolated review | Verdict | Scope |
| --- | --- | --- |
| Code quality | APPROVE | Canonical spans, occurrence links, body reuse and row ownership |
| Behavior | APPROVE | Physical ordering, Markdown, search restoration, copy and scanner/export compatibility |
| Security and privacy | APPROVE | Terminal escaping, clipboard destination and exact child identity |

No open findings. PAL had no API provider. Under default provider mappings, Codex shared the authoring provider, agy was unavailable and Gemini was retired. No patch was sent to Claude through clink. Corrected on 2026-12-22 on the maintainer's word: a skill defect stopped that dispatch. These Linux checks cover local behavior. Actual clipboard delivery and release verification remain with the planned milestones.

**Codex review on 2026-12-22.** Three fresh Codex conversations through clink reviewed the cumulative Tasks 1–4 diff from `301ff39` to `0032fdb` (28 Go files, patch `9dd7197c`): quality REQUEST_CHANGES, behavior REQUEST_CHANGES, security COMMENT. Each read its criteria, the patch and every listed file, as its command trace shows. Codex authored Tasks 1–3, so only the Task 4 coverage is independent of the author. The implementing agent checked each finding against source and ran the prose-boundary cases.

| # | Finding | Origin | Disposition |
| --- | --- | --- | --- |
| 1 | A fence-like line indented four columns inside a fenced block ended the fence, so the next text part got a blank line inside code | Task 3 | Fixed |
| 2 | A link, emphasis or code span split across two text parts gets a blank line | Task 3 | Accepted exception, below |
| 3 | Codex joins several `output_text` blocks with one newline before the viewer sees them | Decoder, inherited | Not changed, below |
| 4 | Two `spawn_agent` calls reusing a call ID bind to one child | Decoder, inherited | [Issue #179](https://github.com/serpro69/capy/issues/179) |
| 5 | A call without a summary was dropped from the part descriptors | Task 3 | Fixed |
| 6 | Returning from raw or a child after a height change moved a visible find selection to the top | Inherited | Fixed |
| 7 | The part descriptor kept the call summary beside the canonical body | Task 3 | Fixed |
| 8 | `c` could copy a row that no view painted, including a full linked input | Inherited, larger since Task 3 | Fixed |

**Observed on 2026-12-22.** Counts-only scans of the maintainer's local archives found no assistant message with more than one non-empty text part. Claude: 2,017 session files and 47,488 messages merged by message ID, each with zero or one text part. Codex: 3,000 rollouts and 32,864 messages, each with exactly one, and the decoder gives every message its own entry. The same Codex scan found 1,508 `spawn_agent` calls with no repeated ID. The paragraph join from Task 3 therefore has no observed real input. No content was copied.

**Accepted on 2026-12-22 (maintainer, in session).** Drop the inline-construct check for finding 2 and keep the block rules. Source: the corpus counts above and the first correction attempt, whose delimiter scanner removed paragraph breaks from ordinary prose with nested emphasis, a closing underscore before an em dash or an unmatched `*`. Finding 3 stays unchanged for the same reason. [Implementation plan §3](implementation.md#3-keep-assistant-prose-and-calls-distinct) records the exception.

**Corrections on 2026-12-22.** Started at `84bae6978e402c265a4875d5c7f160baa8452124` with no staged, unstaged or untracked changes.

- A closing fence must be indented no deeper than its opener, or three columns at the top level. Only spaces and tabs count as indentation, with tab stops of four. A closer-like line between the two rules, or a fence run on a list, quote or indented line, marks the rest of the message uncertain and stops promotion after it.
- A summary-less call stays in `Parts` with a zero-length span. The layout treats it as transparent, so the prose around it remains one run and no row appears. A call-only entry without a summary still produces no message. `TranscriptPart.Silent` and `CallText` keep that encoding beside the composer.
- `TranscriptPart.Summary` is gone. A call row copies its summary from the canonical body.
- `resumeViewer` keeps the saved offset after a height-only change while the selection is still on screen. It follows the selection only when rows rewrap or the terminal shrank past it.
- `c` sends nothing when no transcript row is shown: a find view below three rows, the normal view at one row, or while quitting. The pinned Bubble Tea 1.3.10 renderer drops rows from the top of a frame that is too tall, so the normal view keeps its row at two.

Before the production changes the new tests failed: the indented and tab-indented fence cases, `TestTranscriptSilentCall`, three layout elements instead of two, an offset of 7 instead of 5 after both kept-offset height changes, and an OSC-52 write at find heights 1 and 2. The later uncertainty and quitting cases failed against the second candidate.

**Verification on 2026-12-22.** Same host, Go version and synthetic settings as Task 4. On the final patch `f66a3dad`, `go test -count=1` and `go vet` passed for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder)|Reader|Viewer|AppFind|AppCopy|App_Copy)'`. The opt-in latency checks passed with unchanged fixture digests and a largest sample of 45.721 ms. The host ran slower than in the morning. Alternating runs of the base and the first candidate under the same conditions were equivalent, with identical allocations: find cold projection medians of 13.702 and 12.334 ms at the base against 12.365 and 14.061 ms, and focus medians of 0.121–0.145 ms against 0.118–0.136 ms. The full repository suite, macOS and a real terminal were not run.

| Input and action on `f66a3dad` | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude focus | 0.119 | 0.713 | 1.767 | 209066 |
| Codex focus | 0.138 | 0.718 | 1.678 | 209588 |
| Claude scroll | 0.126 | 0.738 | 1.521 | 209859 |
| Codex scroll | 0.133 | 0.837 | 1.942 | 210129 |
| Find cold projection | 12.874 | 14.727 | 17.150 | 5418492 |
| Find selected resize | 12.953 | 14.638 | 17.874 | 4603840 |

**Reviews of the corrections on 2026-12-22.** Each review ran an isolated Claude role and a fresh Codex conversation through clink on the same checked evidence. Claude authored the corrections, so Codex is independent of the author here. On the first candidate `319d7324` the Codex quality and behavior reviewers requested changes and the other four commented. The quality and behavior reviewers traced wrong results in the inline scanner, which the accepted decision then removed. Both security reviewers also reported that the normal view could still copy an unpainted row at one row. On the second candidate `19dbebc2` the three Claude roles approved. Codex found that uncertainty discovered late in a part cancelled the boundary before it, and kept the quitting case open. The third candidate fixes both.

| Review | Claude role | Codex | Coverage |
| --- | --- | --- | --- |
| Code quality | APPROVE on `19dbebc2` | APPROVE on `f66a3dad` | Fence rules, part helpers, layout over silent calls, restoration conditions and the copy guard |
| Behavior | APPROVE on `19dbebc2` | APPROVE on `f66a3dad` | Fence and block scenarios, silent calls at every position, call and linked-input copy, raw and child returns after size changes, `c` in each view and height |
| Security and privacy | APPROVE on `19dbebc2` | APPROVE on `f66a3dad` | Copy ownership and visibility, scanner bounds, unchanged escaping and Markdown validation, stderr-only clipboard requests |

The Claude approvals are retained for `f66a3dad`. The delta moves one condition in `proseBoundary.add`, adds the quitting guard and a comment. No open findings and nothing to index. Reviewers read source and attributed every test result to the implementation run.

**Known limits and follow-up, 2026-12-22.**

- **Fence heuristics.** Moved to [Task 17](#task-17-ship-markdown-by-default) on 2026-12-22.
- **Accepted limit: one terminal row.** The root model shows no status there, so the copy refusal is silent. Existing policy, covered by `TestAppFindStatusAtOneRow`. No action.
- **For Task 8.** Moved to [Task 8](#task-8-expand-a-group) on 2026-12-22.

## Task 4. Recognize all edit outcomes

- **Status:** done
- **Depends on:** —
- **Size:** S
- **Can run in parallel with:** Task 1, Task 2
- **Docs:** [Recognize all edit outcomes](implementation.md#4-recognize-all-edit-outcomes)

- [x] 4.1 Set the edit classification in both `internal/vault/transcript.go` and `internal/vault/transcript_changes.go` and use it for marker presentation.
- [x] 4.2 Verify Claude diffs, eventless Codex success, ordinary failures and all recorded outcomes, including missing hunks.

### Execution context

2026-12-22 · Started at `87e5b8fde794767dc6ab9ef1912d49450d7d9850` with Tasks 1–3 complete and no staged, unstaged or untracked changes. `TranscriptMessage.Diff` was the only edit signal. It was set for a result with `Entry.Diff` and for a recorded group with at least one rendered hunk. Failed, declined, unconfirmed and hunkless completed groups therefore presented as ordinary collapsed results with a line count. Task 4 adds a separate classification and keeps `Diff` for hunk coloring. Filtering and jumps stay with Tasks 9 and 15.

**Observed on 2026-12-22.** With the new `Edit` field declared but unset, the new vault tests failed and `TestViewerEditOutcomeMarkers` showed `▸ Patch failed  ⋯ 4 line(s)  (enter to expand)`. The candidate sets `Edit` for every result with `Entry.Diff` and for every recorded group. An edit marker now shows only its counts or outcome, matching the [documented marker text](../../../reference/vault.md#codex-edit-and-input-markers). An associated `apply_patch · output` and an ordinary failure keep their tool presentation. `Edit` stays out of JSON, so the Claude goldens are unchanged. Producers set it only on collapsed messages. An opened detail keeps it, as it keeps `Diff`.

**Verification on 2026-12-22.** Linux amd64, Intel i7-11800H, Go 1.27.2, CGO, temporary home, synthetic keys, GOMAXPROCS=2, captured execution. On the final patch `b3366e84`, `go test -count=1` and `go vet` passed for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Transcript|Golden|ParseTranscript|Codex(FileChange|Consumers|Decoder)|Reader|Viewer|AppFind|App_Copy)'`. The first full vault run failed one whole-struct expectation in `TestTranscriptMessages_ConsumerPolicies`, which now includes the new field. No archive, index, export or MCP path changed. The full repository suite, macOS and a real terminal were not run.

**Timings on 2026-12-22.** Task 4 adds no interaction, so these repeat the existing checks. Ran `CAPY_FIND_BENCH=1 go test -tags fts5 -count=1 -run '^Test(Reader(Fixture|FocusLatency|ScrollLatency)|Find(ReferenceFixture|Latency|Lifecycle))$' -v ./internal/vault/tui` on `b3366e84` with the same host, settings and 100×30 terminal as Task 3. Fixture digests and counts were unchanged and every 100 ms check passed. The largest sample in the run was 30.777 ms (fuzzy edit). Each row represents 100 samples.

| Input and action | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude focus | 0.091 | 0.321 | 0.517 | 209064 |
| Codex focus | 0.091 | 0.254 | 0.609 | 209586 |
| Claude scroll | 0.088 | 0.276 | 0.698 | 209852 |
| Codex scroll | 0.091 | 0.270 | 0.469 | 210127 |
| Find cold projection | 10.624 | 11.194 | 11.829 | 5418530 |
| Find selected resize | 10.250 | 10.722 | 13.277 | 4603834 |

**Reviews and corrections on 2026-12-22.** Two isolated Claude roles reviewed the first patch `babff1ab` against the task start, reading checked source without the task log. Code quality returned COMMENT with three P3 items and behavior approved with the first of them. Both reported directory-wide searches that showed single lines from unlisted test files. They opened none of those files.

- The ordinary collapsed control sat on the collapse threshold. `toolResultText` trims the trailing newline, so its 20 lines rendered inline. It now has 21 lines and each case asserts its number of collapsed details.
- `findReferenceMessages` built collapsed diff markers without the new field, so a third of the find benchmark markers gained a line count that no producer emits. The fixture sets both fields again. Its digest covers bodies and summaries only and was unchanged throughout.
- A four-operand test condition now uses named values. The field comment now states that an opened detail keeps the classification.

The suites, vet, race selection and timings above were repeated on the corrected patch. Both reviewers then received the requested source, the corrections and the attributed results.

| Isolated review | Final patch `b3366e84` | Coverage |
| --- | --- | --- |
| Code quality | APPROVE | Both producers, the `Diff` and `Edit` invariant, JSON goldens, marker escaping, corrected tests and bench fixture |
| Behavior | APPROVE | Claude and Codex result diffs, every recorded state, associated and unrelated outputs, unchanged marker, find and detail consumers, no consumers outside the vault packages |
| Security and privacy | Skipped | No access, trust, data handling, dependency or logging change. Marker labels still pass through `singleLine`. Task 24 reviews the complete feature. |

No open findings and nothing to index. The reviewers inspected source and attributed test results to the implementation run. The quality reviewer did not read `codex_decoder.go`. Its conclusion that a recognized event supersedes the input fallback rests on the `Entry.Diff` contract and `TestCodexFileChangeDirectResult_Outcomes`. No external review ran. PAL had no API provider. Claude was excluded as the authoring provider, agy was unavailable and Gemini was retired. Codex was eligible through clink under the default provider mapping but was not dispatched. The implementing agent withheld it on the strength of the earlier entries in this log, which were corrected afterwards.

**Follow-up recorded on 2026-12-22.**

- **Unresolved, inferred.** Moved to [Task 7](#task-7-read-without-commands) on 2026-12-22.
- **For Tasks 9 and 15.** Moved to [Task 9](#task-9-filter-edits-independently) and [Task 15](#task-15-jump-by-turn-and-edit) on 2026-12-22.
- **For Task 15.** Moved to [Task 15](#task-15-jump-by-turn-and-edit) on 2026-12-22.

**External review on 2026-12-22.** The Codex review recorded under Task 3 covered this task as part of the cumulative diff, independently of its author. It reported no Task 4 finding.

## Task 5. Hide system text and reveal local hits

- **Status:** done
- **Depends on:** Task 2, Task 3
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Hide system text and reveal local hits](implementation.md#5-hide-system-text-and-reveal-local-hits)

- [x] 5.1 Add the `s` preference and an ordered visibility projection in `viewer.go` and `visibility.go`. Keep the full canonical scope and restore the nearest visible anchor.
- [x] 5.2 Bind plain search rows in `find_render.go` and `viewer_find.go` to canonical owners. Map both directions between ordered rows and canonical hit spans. Preserve one reveal and reject stale results.
- [x] 5.3 Test hidden system hits, exact and fuzzy selection, summary and body details, cancel, clear, same-width preference changes, resize and raw return. Find call B after the intervening edit.

### Execution context

2026-12-22 · Started at `0fa05751f573e5b081709dd64f7eb261c36cc2a7` with Tasks 1–4 complete and no staged, unstaged or untracked changes. The viewer shows every decoded message. A system message comes only from a Claude `pr-link` or `away_summary` record. Codex decodes none. Both layouts already share the physical display order from Task 3, and plain find rows already map to canonical lines in both directions. A hit in a collapsed message opens the replaceable detail. Reuse checks compare scope and width only.

**Observed on 2026-12-22.** `TestAppSystemPreference` failed before the change: the opening view painted every system note and no hint. The candidate works as follows.

- **Preference.** The root model holds the one preference set and handles `s` beside its other viewer keys. Each viewer gets a copy. A suspended frame catches up in `restoreTarget`, which now compares the applied preferences as well as the width. A query or a rename editor takes `s` as text, and the list keeps its own `s`.
- **Projection.** Both layouts keep every display element in order and mark the hidden ones. A hidden element paints no row and sits on the last row of the nearest preceding visible element, or on the first row. That row answers a reading anchor or a source-line jump addressed to a hidden message. A toggle keeps the top element and the reader's row within it.
- **Reveal.** A frame has at most one. The worker selects the occurrence first, then builds the rows: a collapsed message still opens the detail, any other hidden owner is shown in place and a selection on a visible message reveals nothing. Each applied layout sets the frame's reveal. A draft without a selection keeps it and cancelling restores it. Clearing lands on the selected message and keeps it revealed, but only a message the rows on screen show. The reader's own scroll or marker jump that takes it fully off screen retires it after re-anchoring, and so does showing its category. A resize, a status, a cancelled draft or a restored frame never does.
- **Stale work.** Layouts record their visibility, platform and width, and reuse checks compare them. A preference change during find reissues the request under a new layout identity. `cancelFind` and `restoreTarget` also refuse rows whose applied preferences differ from the current ones.
- **Reader's place during find.** A request that re-prepares the plain view on screen lands on a place the controller holds: the top row's source position, its row distance below that position and whether the selected occurrence was on screen. The place is taken when the request is queued, or from a restored frame before the window is fitted to its old rows. The reader's own scrolling replaces it and a resize does not. It applies with the height at application. A width change voids it: a restored frame then resumes from its reading position alone and a committed view follows its occurrence like any resize. `n` and `N` pressed while only such rows are pending supersede that request.
- **Global results, brought forward from Task 6.** Hiding system messages would otherwise open a global result beside its own text. The root now passes an explicit jump, nil for an ordinary opening. A result reveals the hidden message recorded on exactly its line, line zero included, in the main transcript or a sidecar. A line whose record the viewer does not show resolves to an earlier message and reveals nothing.
- **Hint and empty state.** The help line leads with `s system off` or `s system on` only for a transcript that has system messages. A transcript whose messages are all hidden shows `no visible messages · s shows system messages`. Find and `c` stay usable there.
- **5.3, call B.** `TestReaderPhysicalCalls` from Task 3 already finds call B after the intervening edit for both call kinds and still passes. Codex has no system message to hide beside it.

**Timings on 2026-12-22.** Linux amd64, Intel i7-11800H, Go 1.27.2, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30. The frozen fixtures decode no system message, so `readerSystemFixture` adds one Claude away summary after each queued prompt: 800 records, 539500 bytes, SHA-256 `9da9397c1ef2df20d29698d62604375e765c7b454c8a983811a54423648c8f78`. `TestReaderSystemFilterLatency` toggles `s` 100 times from the middle of the transcript, steps `n` through 100 hits that each lie in another hidden message, and toggles `s` 100 times during that committed search. Each sample checks rows, selection and reading position. The first candidate rendered the whole transcript on every toggle and missed the limit in the tagged build. The candidate reuses the rows of every message both filters show. The rows below come from the third candidate (tracked patch `8728577e`). The final candidate changed only where a prepared result lands and was not timed again.

| Action and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Filter, full render, FTS5 (first candidate) | 16.629 | 17.978 | 20.683 | 7195710 |
| Filter, full render, Glamour (first candidate) | 99.519 | 103.296 | 117.418 | 47540403 |
| Filter, reused rows, FTS5 | 0.993 | 1.440 | 1.996 | 993803 |
| Filter, reused rows, Glamour | 0.976 | 1.435 | 2.388 | 863270 |
| Hidden find step, FTS5 | 5.377 | 5.819 | 6.605 | 2608565 |
| Hidden find step, Glamour | 5.511 | 5.984 | 9.578 | 2608504 |
| Filter during committed find, FTS5 | 5.492 | 5.841 | 6.740 | 2614872 |
| Filter during committed find, Glamour | 5.573 | 6.016 | 6.251 | 2614843 |

A first reveal took 1.461 ms (FTS5) and 1.108 ms (Glamour) for the filter, and 14.217 and 13.168 ms for opening, typing and committing the hidden search. The existing checks ran in the same FTS5 run with unchanged fixture digests. Every 100 ms check passed and the largest of 96 classes was 29.921 ms.

| Input and action | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude focus | 0.091 | 0.302 | 0.723 | 209070 |
| Codex focus | 0.091 | 0.252 | 0.672 | 209590 |
| Claude scroll | 0.093 | 0.260 | 0.615 | 209852 |
| Codex scroll | 0.117 | 0.342 | 0.702 | 210128 |
| Find cold projection | 10.770 | 11.642 | 16.714 | 5420226 |
| Find selected resize | 10.587 | 11.367 | 15.158 | 4605548 |

**Verification on 2026-12-22.** Same host and settings, captured execution. On the third candidate (tracked patch `8728577e`, new files `fd642cec`), `go test -count=1` and `go vet` passed for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder)|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|SystemRows|Refiltered)'`. Formatting and `git diff --check` were clean. On the final candidate (tracked patch `7e723d23`, new files `15abf198`), `go vet -tags fts5` was clean. The whole TUI suite passed in both builds before one last test was restructured, and `TestViewerFindVisibilityChange` passed afterwards. Twenty-one faults injected one at a time into the final production code each made a new test fail. A full rerun on the same final candidate then passed (run `ffd8cf8f-aae0-4e8d-9f55-d2cb1022b420`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui`, `go test -count=1 -tags fts5,glamour ./internal/vault/tui`, `go vet` for both tag sets, formatting and `git diff --check`. The race selection and the latency checks were not rerun on the final candidate. Owner: the next task's implementer. Next action: run the race selection and the latency checks above before starting Task 6. The full repository suite, macOS and a real terminal were not run. No archive, index, export or MCP path changed.

**Run store incident on 2026-12-22.** The host restarted at 13:24 local time while the first full verification run was in flight. That left two runs of this session unfinished and the owner's run store quarantined. The maintainer authorized the implementing agent to recover it in session. The agent stopped the session's only `capy serve`, reviewed the two-run plan and applied it with basis `host_restarted`: receipt `fd2940a4-0d48-4ca4-a63f-e18878f50a43`. A harmless captured command then passed. The working tree matched the candidate recorded before the restart. Later runs went through `capy execute`, because the session's MCP server stayed stopped.

**Reviews on 2026-12-22.** Each review ran an isolated Claude role and a fresh Codex conversation through clink on the same checked evidence, continued in the same conversations for later candidates. Claude authored the task, so Codex is independent of the author. PAL had no API provider, agy was unavailable and Gemini is retired. Reviewers read source and attributed every test result to the implementing run.

| Review | Claude role | Codex | Last candidate seen |
| --- | --- | --- | --- |
| Code quality | COMMENT, one P3 | REQUEST_CHANGES, one P2 | Third |
| Behavior | COMMENT, one P3 | REQUEST_CHANGES, two P2 | Third |
| Security and privacy | APPROVE | REQUEST_CHANGES, two P2 | Claude third, Codex first |

- **First candidate.** Codex found that cancelling a draft opened over a pending preference change restored the old rows, that clearing a search in an all-hidden transcript revealed message zero, that a filter change could push a visible occurrence off screen, that a cancelled draft could retire a reveal, that a separator top row jumped to its header and that a global result opened beside its hidden text. The Claude roles confirmed three of them. All were traced in source and fixed. The security role asked for escape tests on the new system-text paths, now `TestSystemRowsEscapeControlSequences`.
- **Second candidate.** Reviewers found the reading place measured at one width or height and applied at another, a pending result undoing later scrolling, line-zero results still hidden and a wheel step that retired a reveal without moving. All fixed.
- **Third candidate.** Codex found that fitting a restored frame to a taller window lost its saved place and that `n` or `N` was dropped while filtered rows were pending. The Claude roles found that a resize over a pending restoration followed the occurrence. The final candidate fixes these.
- **Accepted on 2026-12-22 (maintainer, in session).** Stop after three rounds and commit. The final corrections were therefore not reviewed, and the Codex security conversation saw only the first candidate. Its two findings are the first two listed above. Task 24 reviews the complete feature.

**Declined, 2026-12-22.**

- **Cancel after a resize.** Codex asked that a draft cancelled after a width change keep a previously visible occurrence on screen. `TestViewerFindCancelAfterResize` pins the existing contract: the reading position wins even when the occurrence falls below the window. Unchanged.
- **Rows per hidden step.** A step onto another hidden message rebuilds the plain projection in the worker: 9.6 ms at most and 2.6 MB on the workload. Not optimized. Multi-megabyte transcripts were not measured.

**Known limits and follow-up, 2026-12-22.**

- **For Task 6.** Explicit jump provenance and the exact-line reveal are done, line zero included. Still open: opening a collapsed exact source group as a detail and same-line anchors. `jumpTo` assumes a freshly loaded frame with no search, which holds for its only caller. Its loop over parent frames cannot run there. Owner: whoever implements Task 6. Verified by its tests.
- **For Task 7.** Moved to [Task 7](#task-7-read-without-commands) on 2026-12-22.
- **For Task 11.** Moved to [Task 11](#task-11-reflow-without-blocking-navigation) on 2026-12-22.
- **For Task 18.** Moved to [Task 18](#task-18-verify-the-keyboard-reader) on 2026-12-22.
- **Inherited, not changed.** The fuzzy picker header prints the scope, built from the session ID and sidecar path, without `terminal.EscapeField` (`find_picker.go`, `findPickerView`). A merged session ID cannot carry control characters, because `validatePathComponent` rejects them. Sidecar paths were not checked. Plain find, the picker and the raw view also escape with their own code. Owner: unassigned. Next action: escape the displayed scope and decide whether to share one escaping policy. Verified by a hostile scope in `escape_test.go`.
- **Fixed separately on 2026-12-22.** The picker header now escapes its scope: commit `828b5f6` on branch `fix/vault-picker-scope-escape`, off `master`, with `TestFindPickerScopeEscapesControlSequences`. The test failed before the fix with ESC and BEL in the frame. Merge copies sidecar paths unvalidated, so the sidecar case was reachable from a merged vault. That branch is not merged here yet and merges cleanly. Still open from the note above: whether the three surfaces should share one escaping policy. No defect is known in them.

## Task 6. Open hidden global results

- **Status:** done
- **Depends on:** Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Open hidden global results](implementation.md#6-open-hidden-global-results)

- [x] 6.1 Use explicit search provenance in `app.go` and canonical group resolution in `viewer_targets.go`. Reveal available source context even for line zero.
- [x] 6.2 Verify same-line anchors, a first-line result, sidecar and child return, omitted records and a normal opening with no reveal.

### Execution context

2026-12-22 · Started at `bc3cd4b1f1b56a8cef1c12954251a6fb63103638` with Tasks 1–5 complete and no staged, unstaged or untracked changes. Task 5 already carries an explicit `searchJump` through `showSession` and reveals the hidden message recorded on exactly the result's line, line zero included, in the main transcript or a sidecar. `jumpTo` resolves one message by `sourceMessage` and never opens a detail. A result on a collapsed tool result therefore lands on its marker, not on the text it matched.

**Task 5 follow-up, discharged on 2026-12-22.** Before any edit, on `bc3cd4b` (run `42ebc2af-ec14-4116-b478-712c40490455`): the Task 5 race selection passed for `./internal/vault ./internal/vault/tui` with `-tags fts5,glamour`. The latency checks passed with unchanged fixture digests in the FTS5 build, and `TestReaderSystemFilterLatency` passed in the Glamour build. Linux amd64, Intel i7-11800H, Go 1.27.2, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30. Largest samples: filter 2.570 ms, hidden find step 8.659 ms, filter during committed find 10.812 ms.

**Observed on 2026-12-22.** Before the production change, the five new behavioral tests failed where they expect a tool detail: the result stayed on the transcript or the sidecar. The candidate works as follows.

- **Source group.** `sourceGroupAt` returns the consecutive canonical messages recorded on exactly the result's line, with the message that already stands for the line when scrolling: its `SourceAnchor`, or else its last message. A line whose record the viewer does not show has no group. It still scrolls to the earlier group and neither reveals nor opens it.
- **Reveal.** A result shows its whole group when the preferences hide any of it. `reveal` gained `more`, the count of further consecutive messages shown with the first. Retiring a reveal that the preferences show, or that the reader left, considers every member.
- **Detail.** When a collapsed tool message stands for the line, the result opens its detail as Enter on the marker would, in the main transcript or a sidecar. The frame behind it is saved on that marker with the marker focused. Each back key leaves one level: detail, sidecar, transcript, search.
- **Root.** `app.go` did not change. Task 5 already carries the explicit jump, so a list opening reveals and opens nothing, also at line zero.
- **No decoded input for a wider group yet.** Only system messages can be hidden and each is alone on its line. The plan asks for the group reveal and Task 7 makes calls hideable, so `TestViewerJumpRevealsSourceGroup` builds its messages by hand.

**Timings on 2026-12-22.** Same host and settings as the follow-up above, 100×30, the Task 5 system fixture (digest unchanged), 100 samples per class on the final candidate (run `5cc9a57d-32c8-4b1f-ab31-04ce52b6e763`). `TestReaderJumpLatency` records opening through root Update and View from the list and from a global result. That is an initial opening, which loads and lays out the session on Update until Task 11, so it has no limit here. The jump on the loaded frame the root passes to `jumpTo` is held to 100 ms. `observeLatency` is the existing sampling of `measureFindLatency` without the limit.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Open from the list, FTS5 | 19.293 | 20.592 | 21.355 | 10995563 |
| Open a result on a hidden line, FTS5 | 20.180 | 21.259 | 24.188 | 11775420 |
| Open a result on a collapsed result, FTS5 | 19.342 | 20.226 | 21.612 | 11045928 |
| Open from the list, Glamour | 89.472 | 95.641 | 102.684 | 51290732 |
| Open a result on a hidden line, Glamour | 92.557 | 99.110 | 113.904 | 51918691 |
| Open a result on a collapsed result, Glamour | 91.371 | 94.960 | 103.396 | 51332832 |
| Jump to a hidden line, FTS5 | 0.690 | 1.165 | 1.546 | 774999 |
| Jump to a hidden line, Glamour | 0.659 | 1.127 | 1.707 | 645880 |
| Jump opening a detail, FTS5 | 0.083 | 0.107 | 0.299 | 44310 |
| Jump opening a detail, Glamour | 0.084 | 0.118 | 0.193 | 44308 |

The existing checks ran in the same runs with unchanged fixture digests and passed their 100 ms limits in both builds. The first fuzzy edit, the slowest class in earlier runs, peaked at 31.150 ms (FTS5) and 35.000 ms (Glamour).

**Verification on 2026-12-22.** Captured execution, on the final candidate (tracked patch `2b7697a4`, new file `c1018f39`): `go test -count=1 ./internal/vault/tui` passed with `-tags fts5` and with `-tags fts5,glamour`. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. Formatting and `git diff --check` were clean. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder)|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|SystemRows|Refiltered|SourceGroup|AppFrames)'`. The full `./internal/vault` package passed with `-tags fts5` on the first candidate and was not changed. The first tagged run failed one new assertion: the Glamour build folds the sidecar fixture's tail, so the marker cannot reach the top row and the test now expects the clamped offset. Fourteen faults were injected one at a time, thirteen into the change and one into the unchanged detail header. Thirteen made a test fail. The survivor opens the last message of the line once the standing message has passed the collapsed-tool check, which is the same message for every decoded shape. The full repository suite, macOS and a real terminal were not run. No archive, index, export or MCP path changed.

**Reviews on 2026-12-22.** Each review ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of the first candidate (tracked patch `5af780c4`, new file `48b643ef`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. Requested source (both `renderBody` builds, `internal/terminal`, `actions.go`, `raw.go`, `GetFiles` and `measureFindLatency`) went to the reviewers who asked for it. Codex then asked whether `vault_files.session_uuid` compares byte for byte: the column is declared `TEXT NOT NULL` with no collation in `internal/vault/store.go`, so it does. The behavior reviewers' optional requests (raw view routing, scanner and decoder line order) were not supplied. Neither verdict depended on them.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT | REQUEST_CHANGES | P2 and P3 below. No production defect from either |
| Behavior | APPROVE | APPROVE | None |
| Security and privacy | APPROVE | COMMENT | One P3 below. Codex closed its renderer evidence gap after reading both builds |

- **Latency boundary (Codex P2, Claude P3).** The first check timed `jumpTo` on a loaded viewer only, against the protocol's root Update boundary. Fixed: root-driven openings are recorded and the jump keeps the limit, as in the table above.
- **Anchored line ending in a collapsed input (Claude P2).** The only anchored fixture ended its line in a launch marker, so a regression to "the last message stands for the line" passed. Fixed: `TestViewerJumpSameLineAnchors` decodes an entry whose line ends in the collapsed input. That fault now fails it. The first fault-injection note called this unreachable, which was wrong.
- **Unbounded test loop (Codex P3).** Fixed: the scroll loop runs a fixed number of steps.
- **Hostile content on the opened detail (Codex P3, Claude optional).** Added `TestAppGlobalResultDetailEscapesControlSequences`: a main and a sidecar result whose call summary and body carry terminal sequences. It checks the unstripped detail and parent frames and that opening requests no copy. Removing the header's escaping fails it.

The corrections are test-only and were verified directly by the runs above. No review was repeated and nothing qualified for indexing as a review finding.

**Open decision, deferred on 2026-12-22 (maintainer, in session).** A result on a record with several tool results opens the last one's detail. The maintainer keeps this open for final verification. Moved to [Open decisions](#open-decisions) under Task 24. Follow-up for later tasks is recorded in those tasks.

**Known limits and follow-up, 2026-12-22.**

- **For Task 7.** Moved to [Task 7](#task-7-read-without-commands) on 2026-12-22.
- **For Task 8.** Moved to [Task 8](#task-8-expand-a-group) on 2026-12-22.
- **For Task 11.** Moved to [Task 11](#task-11-reflow-without-blocking-navigation) on 2026-12-22.
- **For Task 15.** Moved to [Task 15](#task-15-jump-by-turn-and-edit) on 2026-12-22.
- **For Task 18.** Moved to [Task 18](#task-18-verify-the-keyboard-reader) on 2026-12-22.
- **Source order.** Moved to [Task 7](#task-7-read-without-commands) on 2026-12-22.
- **Inherited, not changed.** The `jumpTo` loop through parent frames. Moved to [Task 11](#task-11-reflow-without-blocking-navigation) on 2026-12-22.

## Task 7. Read without commands

- **Status:** done
- **Depends on:** Task 4, Task 6
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Read without commands](implementation.md#7-read-without-commands)

- [x] 7.1 Add hidden and full tool views and a `t` hint in `visibility.go` and `viewer.go`. Keep existing collapse rules and prevent placeholder, result or header leakage.
- [x] 7.2 Render complete prose in `render.go` when tools are hidden. Retain source order on interruption. Resolve matches to hidden parts of mixed messages.
- [x] 7.3 Test both platforms with split fences and references, tool-only sessions, multiple elements on one line and visibility changes during navigation. Retain existing full-mode assertions.
- [x] 7.4 Verify visible calls bypass Markdown and that find and `t` remain usable in an empty tools-only view.

### Carried from earlier tasks

- **From Task 4, 2026-12-22. Unresolved.** A Claude `Write` that creates a file. Observed and moved to [Open decisions](#open-decisions) under Task 24 on 2026-12-22.
- **From Task 5, 2026-12-22.** Visibility is decided per canonical message: `skip`, the header reuse in `refiltered` and `reveal` all assume it. Marker focus stays a position index, which holds only while no marker can be hidden. A tool detail and the detail projection are laid out under the preferences, so an opened detail would lose its rows once tools can be hidden. Owner: whoever implements Task 7. Verified by extending `TestRefilteredMatchesFreshLayout` and by its detail tests. Discharged on 2026-12-22, see below.
- **From Task 6, 2026-12-22.** A group reveal becomes reachable once calls can be hidden. The jump lands on the standing message, so hidden members recorded before an unanchored one are revealed above the window. A result on a hidden collapsed message will both reveal it in the parent and open its detail, while a local hit opens the detail without a reveal. `retireLeftReveal` scans every element once per group member on each scroll. Owner: whoever implements Task 7. Next action: decide the landing row and one rule for both searches, bound that scan and extend `TestRefilteredMatchesFreshLayout` with a group reveal. Verified by decoded group cases beside the hand-built one. Discharged on 2026-12-22, see below.
- **From Task 6, 2026-12-22. Source order.** A group is a consecutive run only while canonical messages keep their source-line order, as `sourceMessage` already assumed. `TestSourceGroup` checks it on the two frozen fixtures only. Owner: unassigned. Next action: check the Codex decoder's entry order when an assistant slot spans an edit event, before a group reveal is reachable. Discharged on 2026-12-22, see below.

### Execution context

2026-12-22 · Started at `9ca74ffadadb244473a7cc6a88f9445cba126bc8` with Tasks 1–6 complete and no staged, unstaged or untracked changes. Visibility was decided per canonical message and only system messages could be hidden. `go test -count=1 ./internal/vault/tui` passed on that revision with `-tags fts5` and with `-tags fts5,glamour` before any edit (run `2530a74c-362d-4562-b886-a9462300d054`).

**Observed on 2026-12-22.** With the production change in place and before any test was touched, 33 existing tests failed: each asserts on call rows, results or tool markers that an opening now hides. They select full mode explicitly (`fullToolsViewer`, `fullFindViewer`, `showTools`, `visibility{prefs: fullTools}`) and keep their assertions. `hiddenFindMessages` marks its collapsed message as an edit instead, so the Task 5 tests keep their default preferences and their marker. The candidate works as follows.

- **Preference.** `readerPrefs.tools` is hidden at opening and `t` cycles it to full and back. Tool activity is a call row of an assistant message and every tool message that is not an edit: results, collapsed results, executable inputs and successful patch output. Edits and launches stay. A query or a rename editor takes `t` as text.
- **Elements.** Visibility is decided per display element. A message is headed by its first shown element and closed by its last. An entry of calls alone paints nothing, so no header remains.
- **Prose.** Parts that only hidden or summary-less calls separate form one run and render once. A shown call or launch keeps them apart and each fragment is then literal, as in Task 3. A run ends on its last prose part, so the common shape of text followed by calls is the same element in both modes and keeps its rows.
- **Row reuse.** `refiltered` matches rows by the element's own text (`elementKey`), not by index, because a filter can join or split prose.
- **Reveal.** A hit in a hidden call of a mixed message reveals that call and the input marker linked from it. The reveal stays while any row of its message is in the window, so the prose around it does not join again under the reader. A hit in a hidden short result reveals the whole message. A hit in a collapsed message opens its detail as before.
- **Details.** An opened tool detail is laid out with `visibility.detail` and shows its message under every preference: opened by the reader, by a search or by a global result.
- **Focus.** `focusedMarker` stays a position. `withLayout` keeps it on the same message when rows are replaced and drops it when its marker is hidden.
- **Reading position on `t`.** A header follows its message. Any other row is counted from the start of its element's own text and clamped to the rows that element now has. A row that disappears maps to the last row of the nearest visible element before it.
- **Hint and empty state.** The help line leads with `t tools off` or `t tools full` when the transcript has tool activity and the frame is not an opened tool detail. A transcript that shows nothing names the keys that bring rows back: `no visible messages · t shows tool calls · s shows system messages`.

**Carried notes, discharged on 2026-12-22.**

- **From Task 5.** `skip`, the row reuse and `reveal` no longer assume one decision per message. Marker focus follows its message. Details ignore the preferences. `TestRefilteredMatchesFreshLayout` now crosses both preferences with message, call and group reveals, in Claude order, in Codex order and over a Codex-decoded transcript with calls around an edit.
- **From Task 6, landing row.** A result that revealed a source group lands on the first displayed row of that group, which can be a launch shown above its entry. Without a reveal it lands on the row that stands for the line, as before. When the result opens a collapsed message, the frame behind the detail keeps that marker in the window.
- **From Task 6, one rule for both searches.** The frame behind a search-opened detail keeps that detail's marker readable. A global result reveals its group before it opens. A local hit reveals the marker when the detail is left or the search is cleared. The reader's own scroll retires it.
- **From Task 6, the scan.** `retireLeftReveal` compares the window with the rows from the first to the last revealed element, in constant time. A Codex edit between two revealed calls belongs to that extent.
- **From Task 6, source order.** The Codex decoder appends a slot at the line of each record and attaches later calls to the open assistant slot without moving it, so entries keep their line order across an edit event (`codex_decoder.go`, `attachCall` and the `item_completed` case). `TestCodexCallsAroundEditKeepSourceOrder` decodes that shape. `TestCodexEntriesPutProseFirst` pins that a Codex entry has its prose before its calls, so the decoder produces no prose that a call splits.
- **From Task 4.** Observed, not decided. Moved to [Open decisions](#open-decisions) under Task 24.

**Timings on 2026-12-22.** Linux amd64, Intel i7-11800H, Go 1.27.2, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class, on the final candidate (run `4d0e1f82-101b-4c37-8228-133cec85970e`). `TestReaderToolsLatency` cycles `t` from the middle of each transcript and then steps a search through 100 hits that each lie in another hidden call. Every sample checks rows, markers, the reading anchor and the top row. The focus and scroll checks select full mode to keep the workload of earlier tasks: 8400 rows and 200 markers (Claude), 7700 and 300 (Codex).

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Tools cycle, Claude, FTS5 | 2.038 | 3.072 | 3.305 | 1106813 |
| Tools cycle, Codex, FTS5 | 1.996 | 3.214 | 5.124 | 1127491 |
| Tools cycle, Claude, Glamour | 1.912 | 3.131 | 4.693 | 978703 |
| Tools cycle, Codex, Glamour | 1.910 | 3.148 | 3.487 | 951400 |
| Hidden call step, Claude, FTS5 | 6.470 | 7.776 | 10.877 | 2417580 |
| Hidden call step, Codex, FTS5 | 6.244 | 7.250 | 7.986 | 2385536 |
| Hidden call step, Claude, Glamour | 6.498 | 7.632 | 12.027 | 2417562 |
| Hidden call step, Codex, Glamour | 5.968 | 7.071 | 9.605 | 2385520 |
| System filter, FTS5 | 1.486 | 2.671 | 3.235 | 1097750 |
| System filter, Glamour | 1.456 | 2.492 | 3.742 | 968755 |
| Claude focus, FTS5 | 0.144 | 1.022 | 1.322 | 209148 |
| Codex focus, FTS5 | 0.140 | 0.775 | 1.257 | 209668 |
| Claude scroll, FTS5 | 0.140 | 0.641 | 1.596 | 209932 |
| Codex scroll, FTS5 | 0.134 | 0.667 | 1.232 | 210204 |
| Jump to a hidden line, FTS5 | 1.153 | 2.138 | 2.471 | 871023 |
| Jump opening a detail, FTS5 | 1.136 | 2.093 | 2.252 | 896210 |
| Open from the list, FTS5 | 22.837 | 28.142 | 34.460 | 10810508 |
| Open from the list, Glamour | 110.576 | 128.249 | 142.644 | 51146249 |

A first cycle took 2.4–3.1 ms and a first hidden-call search 15.9–17.2 ms, opening, typing and committing it.

Every 100 ms check passed in both builds. The largest of the limited classes was the first fuzzy edit, an existing check: 43.387 ms (FTS5) and 52.175 ms (Glamour). Opening has no limit until Task 11. The host ran slower than in the earlier tasks: focus, whose code did not change, took 0.13 ms against 0.09 ms. No run of the base under the same conditions was made, so the system filter (1.0 ms median in Task 5) is not compared. A jump that opens a detail now reveals the marker first and went from 0.08 ms to about 1.2 ms.

**Verification on 2026-12-22.** Same host and settings, captured execution, on the final candidate (tracked patch `9468ae5f`, new file `fe8efb4a`, run `4d0e1f82-101b-4c37-8228-133cec85970e`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for both tag sets. Formatting and `git diff --check` were clean. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder|Calls)|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|AppTools|SystemRows|ToolRows|ToolsKeep|PartAt|Refiltered|SourceGroup|AppFrames)'`. Forty-eight faults injected one at a time into the changed production code each made a test fail. An earlier pass of forty left seven survivors: tests now cover six, and the seventh, which no input could distinguish, led to simpler code. The full repository suite, macOS and a real terminal were not run. No archive, index, export or MCP path changed.

**Reviews on 2026-12-22.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of the first candidate (tracked patch and new file together `7a0ed332`, new file `6ea75f42`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. The six reviewers were dispatched together instead of one review after another. Both security reviewers asked for `actions.go` and `escape_test.go`, received them and confirmed their conclusions.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, four P3 | REQUEST_CHANGES, three P2 and one P3 | 1–3, 6–8 below |
| Behavior | COMMENT, two P3 | REQUEST_CHANGES, four P2 | 1, 4–7 below |
| Security and privacy | APPROVE | REQUEST_CHANGES, one P2 | 4 below |

1. **Hidden call as a reading position (Codex quality and behavior, P2).** A committed search re-prepared after `t` put a reader who was on a now hidden call back on the first row of its message, above a Codex edit. A run of prose also claimed the bytes of the hidden calls inside it. Fixed: a position resolves to the element that owns its part, and a hidden line falls back to its own element's row.
2. **Launch before its entry (Codex quality, P2).** A revealed group landed on its first canonical message and left a launch displayed above it out of the window. Fixed: the first displayed row of the group.
3. **Scan over hidden runs (Codex quality, P2).** `elementAt` and the retire check walked every hidden element sharing a row. Fixed: an index of painted elements and the constant-time extent above.
4. **Rows awaiting a new preference (Codex behavior and security, P2).** During a committed search the worker prepares the rows of a new preference, and the old rows stay on screen until it delivers them, as the note carried to Task 11 says. Two consequences were fixed: clearing a search over such rows revealed whatever was at the top although no occurrence was selected, and those rows could still be copied or their markers opened. Only a selected occurrence, or rows of the current preferences, now keep text revealed. Copy and marker activation refuse rows that await new preferences. Still open: the old rows are painted until the worker delivers. Moved to [Task 11](#task-11-reflow-without-blocking-navigation).
5. **Reveal across a Codex edit (Codex behavior, P2).** With a one-row window the edit between two revealed calls retired the reveal before the second call. Fixed by the extent.
6. **Rejoined prose after a reveal (both Claude roles, P3).** Scrolling past a call revealed alone retired it, the prose joined again and the reader went back up by the height of the first part. Fixed: the reveal stays with its message.
7. **Opened marker below the window (both Claude roles, P3).** A tall group left the marker of the opened detail below the window on return. Fixed.
8. **Tests and style (Claude quality and Codex quality, P3).** Codex order joined the reuse matrix and the reading-position test. `elementKey` uses field names and the lead and close marking is a function of its own. The tool row escape test also checks that the sequence stays readable.

All corrections were verified by the runs and the fault injection above. No review was repeated: the corrections stay within the logic the reviewers traced and each has a test that failed without it. Nothing qualified for indexing as a systemic finding.

**Declined or deferred, 2026-12-22.**

- **Exact row inside joined prose.** When `t` joins or splits the prose of one message, the reader's row is restored to the element and clamped, not to the same line. A call that disappears inside joined prose maps to the end of that prose. Counts-only scans in Task 3 found no assistant message with more than one text part. Not changed.
- **Find rows escape with their own code (Codex security, inherited, P2).** Moved to [Open decisions](#open-decisions) under Task 24.
- **`newTranscriptLayout` length (Claude quality, P3).** The per-message emission stays one function with three closures. Tasks 8 and 9 extend it. Owner: whoever implements Task 8. Next action: split run formation from visibility when grouping adds a third case.

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Each follows the nearest existing rule.

- The `t` hint shows only where the key changes rows, as the `s` hint does. The design mock-up shows it always.
- A marker that `t` hides loses the focus. Showing it again does not restore the focus.
- A call revealed by a search shows the input marker linked from it.

**Known limits and follow-up, 2026-12-22.** Follow-up for later tasks is recorded in those tasks: [Task 8](#task-8-expand-a-group), [Task 9](#task-9-filter-edits-independently), [Task 10](#task-10-style-and-filter-progress-and-times), [Task 11](#task-11-reflow-without-blocking-navigation), [Task 12](#task-12-reuse-layouts-when-switching-modes), [Task 18](#task-18-verify-the-keyboard-reader) and [Open decisions](#open-decisions) under Task 24.

## Task 8. Expand a group

- **Status:** done
- **Depends on:** Task 7
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Expand a group](implementation.md#8-expand-a-group)

- [x] 8.1 Build runs in physical viewer order in `visibility.go`. Apply the design's exact name mapping, including other and result-only groups. Count linked input once.
- [x] 8.2 Add grouped mode to `t` and an expandable, single-row header in `render.go` and `viewer.go`. Preserve individual detail markers and explicit expansion independently of reveals.
- [x] 8.3 Test hidden → grouped → full cycling, two groups, unknown tools, hidden boundaries and search through a collapsed group.
- [x] 8.4 Reproduce the ordering in `internal/vault/codex_changes_legacy_test.go` through the TUI. Check two groups around an edit, a hidden system boundary, and shell commands without inference from arguments. Task 17 checks `d` and `p` together.

### Carried from earlier tasks

- **From Task 3, 2026-12-22.** Decide whether a summary-less call counts as an invocation. It has no row in any mode today. A group or copy target must never start on one, because `CallText` then returns an empty string. Owner: whoever implements Task 8. Verified by its grouping tests.
- **From Task 6, 2026-12-22.** The saved frame focuses the marker by its position, which is none when the standing message sits inside a collapsed group. Focus must land on the group header. Owner: whoever implements Task 8. Verified by its grouping tests.
- **From Task 7, 2026-12-22.** `toolMode.next` cycles hidden and full: insert grouped between them and give it a label. `readerPrefs.showsCalls`, `readerPrefs.shows`, `hidesAny` and the `joins` closure of `newTranscriptLayout` treat every mode but hidden as showing each call. A collapsed group hides its members again, so each needs the grouped case. A reveal names a message or one call (`reveal.part`): decide how a hit inside a collapsed group shows it. A marker that `t` hides loses the focus, and the design wants explicitly opened groups remembered across `t` cycles. `newTranscriptLayout` forms runs, decides visibility and emits elements in one function: split run formation from visibility when grouping adds a third case. Owner: whoever implements Task 8. Verified by its grouping tests and by adding grouped mode to `TestRefilteredMatchesFreshLayout`.

### Execution context

2026-12-23 · Started at `46414ca45bdea47a1918dcad014cc8713e94e9ed` with Tasks 1–7 complete and no staged, unstaged or untracked changes. `t` cycled hidden and full. `go test -count=1 ./internal/vault/tui` passed on that revision with `-tags fts5` (run `800f5d7d-ad53-439b-9869-36368ea6121f`) and with `-tags fts5,glamour` in a detached worktree of it (run `3c955bcf-193a-43d2-a10f-1fb00aff9f62`). The host now has Go 1.27.5, where earlier tasks record 1.27.2.

**Observed on 2026-12-23.** With the production change in place and before any test was touched, three existing tests failed: `TestAppToolsPreference`, `TestAppToolsOnlyTranscript` and `TestAppToolsFollowReader` press `t` once and expect full mode. They now press until full (`cycleTools`) and keep their assertions. The final candidate works as follows.

- **Mode.** `t` cycles hidden, grouped and full. The hint reads `t tools off`, `t tools grouped` or `t tools full`.
- **Runs.** A run is a maximal sequence of tool activity in physical display order: call rows, the inputs linked from them and tool messages that are no edit. A prompt, prose, an edit, a system message or a launch ends a run, also when a filter hides it. Runs are formed after the Codex line sort and before any filter, so a run spans entries and never changes with a preference, a reveal or an open group. `groupKey` names a run by its first and its last member.
- **Header.** Grouped mode puts one synthetic row before each run: `▸ 12 tool calls · 5 reads · 3 searches · 4 commands  (enter to expand)`. Names map to categories exactly as the [design table](design.md#visibility-and-grouping) lists them, by the decoded call name alone. A linked input or a result adds no call. A run without a call reads `N tool results`. The row holds no transcript text.
- **Toggle.** A header is a marker like any other. Enter opens its group in place and enter again closes it. The header keeps the focus and its row, and shows `▾` and `(enter to collapse)` while open, `▶` or `▼` under the focus. An open group shows what full mode shows, with each member's own marker. The frame keeps its open groups through every tool mode, and a sidecar or a detail starts with none.
- **Search.** Header text is in no corpus. A hit inside a closed group shows the element it lies in below the closed header, by the frame's one reveal, and opens no group. A hit in a collapsed result opens its detail as before. The plain view shows headers as structural rows and enter toggles a group there too: the worker prepares the rows again.
- **Reveal and groups.** A toggle retires the reveal when the reader's open groups, with the preferences, show everything it covers, before or after the toggle (`revealShownBy`). The reader made that text visible themselves, so closing the group hides it with the rest. A committed search reveals its selected occurrence again with the rows it prepares.
- **Reading position.** A header has a position of its own (`findGroup`): that of its first member, marked as the header. Every relayout resolves it to the header, or to the first member where the rows have no header: a toggle, another filter, a width change, a restored frame and a draft cancelled after a resize. A search started on a header begins at what the header stands for. A member that closes under the reader gives its place to the header. In the plain view a structural row below the first row of its element is anchored to that element, not to the heading of its message, so the separator below an answer stays put when a group of calls above it opens.
- **Rows that await the reader.** Rows are neither copied nor opened, and a header on them does not toggle, unless they were laid out under the frame's current preferences, open groups and reveal (`rowsFollowReader`). A tool detail always qualifies. Normal rows are replaced on the key that changes them, also while a draft or pending search work stands over them (`applyChoices`). Rows of the plain view are replaced when the worker delivers.
- **Copy.** `c` on a header sends nothing and reports `a tool group has no text to copy · ]/[ and enter expand it`, or `· its rows are below it` for an open group.
- **Structure.** `newTranscriptLayout` now calls `addEntry`, `addWhole` and `addCall` for the elements, `visibility.interrupts` for the question the `joins` closure answered, `groupTools` for the runs and `markEnds` for the ends. Markers stay `[]int`: a header is `groupMarker(position in groups)`, which is `-2` or less, so `-1` still means no marker.

**Carried notes, discharged on 2026-12-23.**

- **From Task 3.** A call without a summary is no invocation for a group. It has no element, so it is no member, is not counted and starts no group or copy target. `TestViewerToolGroupSilentCall` and `TestViewerToolGroupNames` pin this.
- **From Task 6.** `markerOf` resolves a message to its own marker, or to the header of the closed group that hides it. `openSourceDetail` and the focus transfer in `withLayout` use it. A global result on a collapsed result inside a closed group reveals the result first, as in hidden mode, so the saved frame focuses the result's marker. When the reader scrolls it away the focus lands on the header (`TestViewerJumpIntoClosedGroup`).
- **From Task 7.** `showsCalls` is true in full mode only, so `shows`, `hidesAny` and `revealFor` treat grouped mode as hiding. In grouped mode every call with a row or a detail splits the prose around it, because a header or a launch is painted there. The element order of grouped mode is therefore that of full mode plus the headers. `TestRefilteredMatchesFreshLayout` crosses grouped mode, each group opened alone, all of them and the reveals inside closed groups: 38 filters for the Claude cases and 32 for Codex.

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these.

- A summary-less call is not counted, as above. Counting it would announce more calls than an open group shows.
- At a width that cannot hold the header, the hint goes first and then the whole breakdown. A partial breakdown would not add up to the total.
- A header closes the entry of its first member when nothing later of that entry is shown. The blank separator then follows the header whether the group is open or closed. Without this the header moved one row on every toggle, which a later mouse click on the same cell would miss.
- A focused marker that becomes hidden inside a closed group passes the focus to that group's header.
- A hit inside a closed group does not open the group. The reveal in grouped mode is computed without consulting open groups, so it can name an element an open group already shows. That changes no row, and the next toggle of that group retires it.
- An `Edit` call is one `other` call. A Claude edit therefore reads `▸ 1 tool call · 1 other` above its `▸ Edit … (+a −b)` marker.
- While rows await the frame's reveal, enter on a header does nothing. The window lasts until the worker delivers.

**Timings on 2026-12-23.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate (run `1da1afb5-0ee5-462c-bdf9-93681852ddcc`). `TestReaderToolsLatency` now cycles the three modes from the middle of each transcript, opens and closes the nearest group, repeats that with the other 199 groups open and again in a committed search, then steps the hidden-call search as before. Each fixture has 200 groups. Every sample checks rows, markers, the reading anchor and the top row, and for a toggle the focus, the header's row and the window.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Tools cycle, Claude, FTS5 | 1.709 | 2.296 | 2.543 | 1219569 |
| Tools cycle, Codex, FTS5 | 1.725 | 2.264 | 2.434 | 1246809 |
| Tools cycle, Claude, Glamour | 1.513 | 2.127 | 2.305 | 1088056 |
| Tools cycle, Codex, Glamour | 1.691 | 2.252 | 2.520 | 1051893 |
| Group toggle, Claude, FTS5 | 1.588 | 2.231 | 2.627 | 1407545 |
| Group toggle, Codex, FTS5 | 1.704 | 2.305 | 2.573 | 1434151 |
| Group toggle, Claude, Glamour | 1.566 | 2.104 | 2.246 | 1270790 |
| Group toggle, Codex, Glamour | 1.720 | 2.279 | 2.472 | 1206219 |
| Group toggle, 199 others open, Claude, FTS5 | 2.015 | 2.519 | 2.891 | 1523492 |
| Group toggle, 199 others open, Codex, FTS5 | 2.194 | 2.652 | 2.843 | 1537904 |
| Group toggle, 199 others open, Claude, Glamour | 2.008 | 2.675 | 3.301 | 1378569 |
| Group toggle, 199 others open, Codex, Glamour | 2.105 | 2.669 | 2.848 | 1415043 |
| Group toggle in a committed search, Claude, FTS5 | 5.691 | 6.122 | 6.540 | 2729072 |
| Group toggle in a committed search, Codex, FTS5 | 5.540 | 5.924 | 6.195 | 2695283 |
| Group toggle in a committed search, Claude, Glamour | 5.830 | 6.545 | 7.647 | 2729064 |
| Group toggle in a committed search, Codex, Glamour | 5.603 | 6.033 | 6.982 | 2695273 |
| Hidden call step, Claude, FTS5 | 4.958 | 5.423 | 5.924 | 2442334 |
| Hidden call step, Codex, FTS5 | 4.786 | 5.149 | 5.687 | 2410307 |
| Hidden call step, Claude, Glamour | 5.055 | 6.197 | 6.351 | 2442300 |
| Hidden call step, Codex, Glamour | 4.832 | 5.397 | 7.948 | 2410267 |
| System filter, FTS5 | 1.255 | 1.866 | 1.998 | 1136589 |
| Claude focus, FTS5 | 0.091 | 0.561 | 1.260 | 209150 |
| Codex focus, FTS5 | 0.092 | 0.550 | 0.973 | 209672 |
| Claude scroll, FTS5 | 0.093 | 0.507 | 1.349 | 209932 |
| Codex scroll, FTS5 | 0.094 | 0.510 | 1.061 | 210206 |
| Jump to a hidden line, FTS5 | 0.922 | 1.444 | 1.795 | 916218 |
| Jump opening a detail, FTS5 | 0.928 | 1.343 | 1.486 | 936489 |
| Open from the list, FTS5 | 17.872 | 18.841 | 19.196 | 10853888 |
| Open from the list, Glamour | 84.716 | 89.745 | 95.132 | 51180290 |

A first change to grouped mode took 2.5–2.6 ms, a first change to full 2.3–2.7 ms and a first expansion 1.6–2.2 ms. A toggle lays the transcript out again and reuses the rows of every unchanged element. Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit: 39.684 ms (FTS5) and 31.688 ms (Glamour). Opening has no limit until Task 11: opening a result on a hidden line peaked at 108.766 ms in the Glamour build. No run of the base under the same conditions was made, so these are not compared with Task 7.

The first latency run failed (run `d6ebdbff-79ed-4de4-bb9b-f5317787b516`): the new toggle check assumed the focused header is the top row, which holds only when the focus had to scroll to it. The check now records the window and expects it unchanged. No production code changed for it.

**Verification on 2026-12-23.** Same host and settings, captured execution, on the final candidate (tracked patch `f1b4d86d`, new file `af64dfc0`, run `1da1afb5-0ee5-462c-bdf9-93681852ddcc`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder|Calls)|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|AppTools|AppToolGroup|ToolGroup|OpenGroups|SystemRows|ToolRows|ToolsKeep|PartAt|Refiltered|SourceGroup|AppFrames|Find(Corpus|Exact|Text))'`. Ninety-eight faults injected one at a time into the changed production code, the corrections among them, each made a test fail in that run. Earlier passes left survivors after each round of changes: seven and two build-only on the first candidate, then one to three per correction. Each led to a test, or to simpler code where no input could tell the fault apart. The full repository suite, macOS and a real terminal were not run. No archive, index, export or MCP path changed.

**Formatting.** The gofmt of Go 1.27.5 reports `visibility_test.go` for the `hiddenFindMessages` literal, which the starting revision already has in that form. Not changed here. Owner: unassigned. Next action: run `gofmt -w internal/vault/tui/visibility_test.go` in a change of its own, or with the next task that edits the literal. Verified by `gofmt -l internal/vault/tui` printing nothing.

**Reviews on 2026-12-23.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of the first candidate (tracked patch `c85f2be2`, new file `9af58e32`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. The six first dispatches overlapped instead of running one review after another: each reviewer read the copies, not the worktree. The Codex conversations were continued for the corrected candidates, because the corrections added a position kind that runs through search order, row lookup and restoration, and changed when normal rows are replaced under pending search work. Neither was in the first reviewers' coverage.

| Review | Claude role, first candidate | Codex, first candidate | Codex, later candidates |
| --- | --- | --- | --- |
| Code quality | COMMENT, four P3 | REQUEST_CHANGES, one P1 and two P2 | Two follow-ups. Its first three and next three findings resolved, one more P2 on the last candidate it saw (`ee14e6da`) |
| Behavior | COMMENT, two P3 | REQUEST_CHANGES, two P2 | Two follow-ups. Its first two resolved, one P3 withdrawn as inherited, one P3 resolved, one P2 on the last candidate it saw (`3429f521`) |
| Security and privacy | COMMENT, one P3 | REQUEST_CHANGES, two P2 | Two follow-ups, on `d6625828` and on the final `f1b4d86d`. Two of its three findings resolved, one P2 kept open for the maintainer |

1. **Stale normal rows under pending search work (Codex quality P1, Codex security P2, Claude security P3).** A fuzzy row accepted and not yet prepared, or a draft cancelled after a resize, leaves search work pending over the normal view. A group closed or a mode changed then reissued that work and left the old rows painted, copyable and openable: the gate required the plain view. The cause predates the task (`rowsAwaitPrefs` and the same branch of `setPrefs`), and the group toggle was a second trigger. Fixed: `applyChoices` replaces normal rows on the key and the gate covers both views. `TestViewerGroupToggleUnderPendingFind` holds both kinds of pending work.
2. **An open header lost on a width change (all four quality and behavior reviewers).** The header's anchor was its first member's, which is one row below an open header. Fixed by the header's own position, above.
3. **A reveal kept after the reader opened its group (all four quality and behavior reviewers).** Closing the group again left the revealed call under the closed header. The [plan](implementation.md#5-hide-system-text-and-reveal-local-hits) retires a reveal that is explicitly made visible. Fixed by `revealShownBy`.
4. **Marker encoding (Claude quality P3).** `groupMarker(0)` was `-1`, the package's value for no marker. Fixed: `-2 - position`.
5. **Copy hint on an open group (Claude quality P3).** It said to expand. Fixed.
6. **Found in the corrections by the Codex follow-ups, all fixed.** A header before a result-only group ordered after that result's summary, so a search started there skipped the first result. The reveal retirement read the rows' flags, which a frame restored behind a detail does not have yet. The plain view's saved row distance ran past a header whose separator had moved. A detail that a cleared search leaves open was refused a copy until its normal rows arrived. A reveal retired by a clear kept authorizing copy of its rows until the normal rows arrived: the freshness check compared preferences and groups, not the reveal.
7. **A separator below an answer, with a group of leading calls opening above it in a committed search (Codex quality P2 and behavior P2, on their last candidates).** The plain view anchored that separator to the message heading, so the reader moved by the rows the group added. The same holds at the base for `t` in a committed search. Fixed in the final candidate: the separator is anchored to its own element. Neither Codex conversation saw this correction. It was verified directly: `TestViewerFindGroupToggle` holds the separator in both directions, the heading row and a row of text in prose that a mode change splits, and six faults injected into those lines each fail it.

Nothing else was re-reviewed after the final candidate. One systemic finding was indexed as `kk:review-findings:vault-tui-reading-experience:pending-find-freshness-gate`.

**Evidence requests.** The Claude quality reviewer asked for the other consumers of `markers`: a search of the package's production files found none outside the reviewed files. Codex security asked for `actions.go`, `render_glamour.go` and `escape_test.go`, received them and reported the clipboard destination checks and the Markdown output validation as established. The Claude behavior and security reviewers' optional requests (`codex_changes_legacy_test.go`, `render_glamour.go`, `escape_test.go`) were not supplied. Neither verdict depended on them, so the Claude behavior reviewer's conclusion on 8.4 rests on the fixture in `TestViewerToolGroupsAroundCodexEdit` alone.

**Declined or deferred, 2026-12-23.**

- **Rows of a closed group stay painted during a committed search until the worker delivers (Codex security P2, kept open by the reviewer).** Moved to [Open decisions](#open-decisions) under Task 24 and recorded under [Task 11](#task-11-reflow-without-blocking-navigation).
- **A width change returns the reader to the first row of the element they were on (Codex behavior P3, withdrawn by the reviewer as inherited).** That holds for every element at the base, and now for a header and the separator below it. Recorded under [Task 11](#task-11-reflow-without-blocking-navigation).
- **A root-level `c` in the retired-reveal test (Codex security, suggestion).** `TestViewerFindThroughClosedGroup` checks `showsTranscript`, which `c` consults first. Not added. Owner: unassigned. Next action: drive `c` through the root model with a clipboard buffer in that scenario if the guard moves. Verified by an empty buffer.
- **`openGroups.has` is a linear scan (Codex quality, observation).** Measured instead of changed: a toggle with 199 other groups open took 3.3 ms at most.

**Known limits and follow-up, 2026-12-23.** Follow-up for later tasks is recorded in those tasks: [Task 9](#task-9-filter-edits-independently), [Task 10](#task-10-style-and-filter-progress-and-times), [Task 11](#task-11-reflow-without-blocking-navigation), [Task 12](#task-12-reuse-layouts-when-switching-modes), [Task 14](#task-14-style-the-conversation), [Task 16](#task-16-browse-prompts-and-help), [Task 18](#task-18-verify-the-keyboard-reader), [Task 20](#task-20-activate-mouse-targets), [Task 21](#task-21-copy-displayed-selections) and [Open decisions](#open-decisions) under Task 24.

## Task 9. Filter edits independently

- **Status:** done
- **Depends on:** Task 4, Task 5
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Filter edits independently](implementation.md#9-filter-edits-independently)

- [x] 9.1 Add `d` with an immediate hint for edit visibility. Preserve detail access.
- [x] 9.2 Exercise eventless Codex success and each structured outcome under `d` and hidden search. Task 17 covers the full visibility matrix.

### Carried from earlier tasks

- **From Task 4, 2026-12-22.** An opened detail has `Edit` set and `Collapsed` cleared. The `d` filter must keep an explicitly opened detail visible and edit jumps must skip tool-only detail frames. Owner: whoever implements those tasks. Verified by their own detail-frame tests.
- **From Task 7, 2026-12-22.** An opened detail already shows its message under every preference (`visibility.detail`), so the first half of the note above holds once `d` exists. `readerPrefs.shows` returns true for every edit: add the edit preference there. The hint and the empty state name only the toggles that change rows (`hasTools`, `hasSystem`): add edits. Owner: whoever implements Task 9. Verified by its detail and empty-state tests.
- **From Task 8, 2026-12-23.** Group boundaries do not depend on a preference: `isToolActivity` reads the message, so an edit that `d` hides still ends a run and leaves two headers with nothing between them. A header closes the entry of its first member, and an edit marker has no separator of its own: check the rows around a hidden edit. Owner: whoever implements Task 9. Verified by a grouped case in its tests. Task 17 covers the full matrix.

### Execution context

2026-12-23 · Started at `86f5bef1d5da8999d713f99043b80ba7981e4e18` with Tasks 1–8 complete and no staged, unstaged or untracked changes. Every edit is shown under every preference: `readerPrefs.shows` returns true for a tool message with `Edit` set, and `d` is bound nowhere in the viewer. An edit is always a collapsed message of its own, never a detail linked from a call, so a search hit inside one already opens its detail. `go test -count=1 ./internal/vault/tui` passed on that revision with `-tags fts5` and with `-tags fts5,glamour` before any edit (run `18ce09cf-7b4e-4eb2-915c-84e969302248`).

**Observed on 2026-12-23.** With the `hideEdits` field declared and nothing reading it, every new test in `edits_test.go` failed (run `77e746de-cab3-4a2e-9f54-8091d742640a`). No existing test needed a change for the new behavior. The candidate works as follows.

- **Preference.** `readerPrefs.hideEdits` is false at opening, so the zero value stays the opening state. `d` toggles it in the root model beside `s` and `t`. `readerPrefs.shows` answers for an edit from this preference alone and for every other tool message from the tool mode. A query or a rename editor takes `d` as text. The list and the raw view do not bind it.
- **What it hides.** The marker row of every message with `Edit` set: a Claude result with a reconstructed diff, a Codex patch that succeeded without an event, and a recorded Codex change in any state. The marker has no separator of its own, so no other row changes in any tool mode. The call that made the edit is tool activity and follows `t`.
- **Groups.** Runs are still formed from the message alone. A hidden edit between two runs leaves their two headers on adjacent rows, and the second closes their entry as before. For a Claude edit the header of the call's group closes its entry whether the marker below it is shown or not.
- **Reach.** The reveal and detail code did not change. A hit in a hidden edit opens its detail, by its summary or its body, from an exact search or the fuzzy picker. The frame behind that detail shows the marker by the frame's one reveal until the reader scrolls away or presses `d`. A global result on the edit's line reveals it, opens the same detail and returns to the focused marker. A detail the reader opened keeps its rows when `d` is pressed inside it, and its marker is hidden on return. A reveal of a hidden edit is no business of a group: toggling one keeps it.
- **Focus and reading position.** A focused marker that `d` hides loses the focus, as one that `t` hides does. A reader on the marker lands on the last row of the text before it. Any other row keeps its place.
- **Committed search.** `d` reissues the plain rows in the worker and keeps the selected occurrence and the reading row. Until the worker delivers, the old rows are neither copied nor opened (`rowsFollowReader`). Recorded for [Task 11](#task-11-reflow-without-blocking-navigation) with `t` and `s`.
- **Hint and empty state.** The help line reads `d edits on` or `d edits off` after the tool hint, where the transcript has an edit and the frame is no tool detail. A transcript that shows nothing names `d shows edits` after `t shows tool calls`. A committed search over such a transcript now shows the same line above its footer, for every toggle (`findViewport`). Before, its body was blank. A draft does not show it, because it takes those keys as text.

**Carried notes, discharged on 2026-12-23.**

- **From Task 4.** An opened detail stays visible under `d`: opened by enter, by a search or by a global result (`TestViewerHiddenEditOutcomes`, `TestViewerFindEditsPreference`). Edit jumps are Task 15.
- **From Task 7.** `readerPrefs.shows` consults the preference. The hint and the empty state name `d` only where it changes rows (`hasEdits`), and never in a tool detail (`TestViewerEditsHintNeedsEdits`).
- **From Task 8.** `TestViewerHiddenEditBetweenGroups` checks the rows around a hidden edit in grouped mode for Codex A → edit → B and for a Claude edit, each group opened alone, a search for call B, and full and hidden mode.

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Each follows the nearest existing rule.

- The `d` hint shows only where the key changes rows, as the `t` and `s` hints do. The design mock-up shows it always.
- The field is negative (`hideEdits`) because the zero value of the preferences is the opening state and edits are shown at opening.
- `d` pressed inside an opened tool detail changes the preference without a hint there, as `t` does.

**Timings on 2026-12-23.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate (tracked patch `6f838479`, new file `4fda6f92`, run `e83b6504-3b63-4e29-927d-c493cc599b46`). `TestReaderEditsLatency` toggles `d` from the middle of each transcript, steps a search through 100 hits that each lie in another hidden edit, and toggles `d` during a committed search of the prose. Every sample checks rows, markers and the reading anchor, and for a step that the selection advanced, the opened detail and the owner's rows. The fixtures have 100 edits (Claude) and 200 (Codex).

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Edit filter, Claude, FTS5 | 0.899 | 1.400 | 1.663 | 982104 |
| Edit filter, Codex, FTS5 | 1.050 | 1.480 | 1.724 | 981363 |
| Edit filter, Claude, Glamour | 0.887 | 1.281 | 1.601 | 859964 |
| Edit filter, Codex, Glamour | 1.002 | 1.394 | 2.293 | 748831 |
| Hidden edit step, Claude, FTS5 | 0.170 | 0.540 | 1.041 | 510907 |
| Hidden edit step, Codex, FTS5 | 0.171 | 0.607 | 1.149 | 521208 |
| Hidden edit step, Claude, Glamour | 0.160 | 0.549 | 1.229 | 510903 |
| Hidden edit step, Codex, Glamour | 0.190 | 0.913 | 1.134 | 521206 |
| Edit filter in a committed search, Claude, FTS5 | 5.224 | 5.990 | 8.795 | 2430306 |
| Edit filter in a committed search, Codex, FTS5 | 4.850 | 5.760 | 6.789 | 2391616 |
| Edit filter in a committed search, Claude, Glamour | 5.145 | 5.661 | 6.327 | 2430274 |
| Edit filter in a committed search, Codex, Glamour | 5.022 | 5.762 | 7.789 | 2391551 |
| Tools cycle, Claude, FTS5 | 1.738 | 2.370 | 2.840 | 1219684 |
| Group toggle, Claude, FTS5 | 1.748 | 2.382 | 2.478 | 1402740 |
| Hidden call step, Claude, FTS5 | 5.824 | 7.262 | 9.029 | 2442345 |
| System filter, FTS5 | 1.305 | 2.046 | 2.818 | 1137421 |
| Claude focus, FTS5 | 0.119 | 0.664 | 1.713 | 209260 |
| Claude scroll, FTS5 | 0.115 | 0.528 | 1.142 | 210044 |
| Jump to a hidden line, FTS5 | 0.883 | 1.372 | 1.662 | 911409 |
| Open from the list, FTS5 | 17.541 | 19.064 | 22.923 | 10853971 |
| Open from the list, Glamour | 84.914 | 90.097 | 109.354 | 51184374 |

First transitions, each timed on its own and held to the limit: a first hide took 1.1–2.0 ms and a first show 1.0–1.3 ms. A first search that opens a hidden edit took 7.7–9.3 ms, opening, typing and committing it. In a committed search a first show took 5.0–5.7 ms and a first hide 4.9–5.9 ms. A step is fast because the detail is one message and the owner's rows are reused. Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit: 48.821 ms (FTS5) and 38.328 ms (Glamour). Opening has no limit until Task 11. No run of the base under the same conditions was made, so the existing classes are not compared with Task 8.

The first run of the new check failed its last class (run `fe08252d-247d-44e8-8942-94151ed556a0`): it expected one row for each shown edit in the plain view, which showed 300 more rows for the 100 Claude edits and 400 more for the 200 Codex edits. The check now records the rows of each state and holds every repeat to them. No production code changed for it.

**Verification on 2026-12-23.** Same host and settings, captured execution, on the final candidate (run `e83b6504-3b63-4e29-927d-c493cc599b46`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. The TUI passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder|Calls)|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|AppTools|AppToolGroup|AppEdits|ToolGroup|OpenGroups|SystemRows|ToolRows|ToolsKeep|PartAt|Refiltered|SourceGroup|AppFrames|Find(Corpus|Exact|Text))'`. The race selection was not run for `./internal/vault`, which this task does not change. Twenty-four faults were injected one at a time into the changed production lines, the corrections among them (run `b232f427-9d5b-444f-8699-aff1d1cbde87`). Twenty-one made a test fail. The three survivors change nothing a test can see:

- Dropping the role test from the `hasEdits` assignment: every producer sets `Edit` on a tool message only.
- Dropping the preference from the `d shows edits` condition: a shown edit always paints a row, so a current layout is never empty with edits shown. The Claude quality reviewer traced one window where it differs, a frame restored with a normal restoration pending after `d` was pressed elsewhere, whose old empty rows are painted until the worker delivers. The condition is kept for that window and not pinned by a test.
- Dropping the zero-rows test from the empty state of the plain view: the loop below it overwrites the row whenever the view has one. It is kept so the line is built only when it is shown.

The full repository suite, macOS and a real terminal were not run. No archive, index, export or MCP path changed.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task edits that file and not that literal, so it is left for a change of its own.

**Reviews on 2026-12-23.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of the first candidate (tracked patch `0d3b7cfd`, new file `acf5473a`, evidence patch `b041c263`). The reviews ran one after another. Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. Corrections started after the Codex security result was in and while the Claude security role was still reading its copies.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, two P3 | REQUEST_CHANGES, two P2, one P3 and one inherited P2 | 1–6 below |
| Behavior | APPROVE, one P3 | COMMENT, one P3 | 2 and 4 below |
| Security and privacy | APPROVE | APPROVE | None. Both name the stale rows of a committed search as an open condition of [Task 11](#task-11-reflow-without-blocking-navigation) |

1. **First show not timed (Codex quality, P2).** The latency check timed the first hide and let the first show, and both first transitions in a committed search, pass unmeasured. The [protocol](implementation.md#interactive-checks) asks for first reveals on their own. Fixed: each first transition is timed and held to the limit.
2. **Outcomes not crossed with the tool modes (Codex quality P2, Claude behavior P3).** The [plan](implementation.md#9-filter-edits-independently) asks for the tool modes crossed with edits on and off, including an eventless Codex success and failed structured edits. The mode cross used a Claude edit and a completed Codex change only, and the outcomes ran with tools hidden only. Fixed: `TestViewerHiddenEditOutcomes` runs ten records in each of the three modes, among them a failed patch beside its call and its ordinary failure output, and checks that no row but the marker changes.
3. **A search step without a progress check (Codex quality, P3).** Every hit of the latency check has the same text, so an unchanged selection passed. Fixed: each step must select the next occurrence.
4. **No empty state in a committed search (Codex quality as inherited P2, Codex behavior P3).** A transcript whose every row is hidden showed a blank body under a committed search that matched nothing, against the [design](design.md#visibility-and-grouping). That held for `s` since Task 5 and for `t` since Task 7, and `d` made a transcript of edits alone a third way in. Traced in `findViewport` and fixed there for every toggle. `TestViewerFindEmptyState` failed without it.
5. **The on and off hint written twice (Claude quality, P3).** Fixed: `toggleHint` builds the `d` and `s` hints. The strings did not change.
6. **Failure messages of the latency check (Claude quality, P3).** Fixed: each failure reports what it observed and what it wanted, and the detail check says which property failed.

The corrections were verified by the runs and the fault injection above. No review was repeated: the two production corrections are the reviewers' own and a few lines each, and each has a test that fails without it. Nothing qualified for indexing as a systemic finding.

**Evidence requests.** Codex quality asked for the latency drivers, received `find_bench_test.go` and `find_lifecycle_bench_test.go` and kept finding 3. Codex behavior asked for `find_picker.go` and `raw.go`, received them and reported fuzzy acceptance of a hidden edit and raw inspection from a hidden edit's detail as supported. The Claude behavior role asked for `find_picker.go`, received it and reported that the picker takes `d` as text. `TestAppEditsPreference` and `TestViewerFindEditsPreference` now pin both. The Claude security role noted that `oneLine` was not in its bundle. It escapes through `terminal.EscapeField` (`util.go`), unchanged.

**Declined or deferred, 2026-12-23.**

- **Old rows painted during a committed search until the worker delivers.** Inherited, recorded under [Task 11](#task-11-reflow-without-blocking-navigation) and in the [open decision](#open-decisions) from Task 8. `d` is a third key for it. Not changed here.
- **Fuzzy acceptance in every tool mode.** The picker case runs with tools hidden. The path does not read the tool mode. Not added.

**Known limits and follow-up, 2026-12-23.** Follow-up for later tasks is recorded in those tasks: [Task 10](#task-10-style-and-filter-progress-and-times), [Task 11](#task-11-reflow-without-blocking-navigation), [Task 15](#task-15-jump-by-turn-and-edit), [Task 16](#task-16-browse-prompts-and-help), [Task 17](#task-17-ship-markdown-by-default) and [Task 18](#task-18-verify-the-keyboard-reader).

## Task 10. Style and filter progress and times

- **Status:** done
- **Depends on:** Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Style and filter progress and times](implementation.md#10-style-and-filter-progress-and-times)

- [x] 10.1 Carry optional Codex commentary through `internal/vault/codex_types.go`, `internal/vault/codex_decoder.go` and `internal/vault/transcript_model.go`. Forward it with the existing recorded time in `internal/vault/transcript.go`.
- [x] 10.2 Dim commentary and support `T` using the shared preferences. Omit unknown times and preserve ordinary prose for absent or unknown phases.
- [x] 10.3 Test Claude snapshots, queued prompts, Codex phase variants, mixed messages and unchanged scanner/export goldens.
- [x] 10.4 Wire `p` in `viewer.go` independently of tool activity. Check that hiding commentary never hides a visible call.

### Carried from earlier tasks

- **From Task 7, 2026-12-22.** A run of prose is always shown: `newTranscriptLayout` creates it without consulting a preference, and `revealFor` reveals calls only. Hiding commentary must mark the prose runs of a commentary entry hidden while its calls keep their own decision, give a hit in hidden prose a reveal, and keep `copyText` from copying prose the reader hid. The Claude security reviewer of Task 7 named this as the place where filtered prose would otherwise paint. Owner: whoever implements Task 10. Verified by its mixed-entry tests and by adding the preference to `TestRefilteredMatchesFreshLayout`.
- **From Task 8, 2026-12-23.** A run of prose is an element whether or not it is shown, so hidden commentary still ends a run of tool activity. Keep that when `p` marks a prose run hidden. In grouped mode a header then stands directly below the header of the previous message, and `markEnds` lets a header close an entry that shows nothing else. Owner: whoever implements Task 10. Verified by a grouped case in its mixed-entry tests.
- **From Task 9, 2026-12-23.** The help line leads with `t tools …`, then `d edits on` or `d edits off`, then `s system …`. The design mock-up puts `p progress` after `d`. Each hint shows only where its key changes rows (`hasTools`, `hasEdits`, `hasSystem`) and the empty state names the same keys in the same order. Owner: whoever implements Task 10. Verified by its hint tests.

### Execution context

2026-12-23 · Started at `a3e99bb00bde40973d3685d6db0c3073b196d38e` with Tasks 1–9 complete and no staged, unstaged or untracked changes. The Codex decoder did not read the assistant phase, a viewer message carried no time, every run of prose was shown and `p` and `T` were bound nowhere in the viewer. `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed on that revision in a detached worktree before any edit (run `94aaaa77-8862-42c5-aba6-238fde9e49ea`).

**Observed on 2026-12-23.** A counts-only scan of the maintainer's local Codex archives read 3,048 rollout files and 33,049 assistant `response_item` messages. Every one carries a string phase, 13,776 `commentary` and 19,273 `final_answer`, and an envelope timestamp. No other value or JSON type was found. No content was copied. With the production change in place and before any test was touched, five existing tests failed: each compares an exact heading row, which now ends in the fixture's time (`fixtureClock`). Two more tests call `transcriptMessageHeader` and pass its new arguments. No other existing assertion changed. The candidate works as follows.

- **Decoder.** `codexMessage.Phase` is kept as raw JSON, so a value of another type cannot fail its message. An assistant message whose phase is exactly the string `commentary` sets `Entry.Commentary`. Every other value, none, and Claude leave it false. The scanner and the exports do not read it. A call attaches to the open assistant entry, so a commentary entry holds its prose and the calls after it.
- **Viewer messages.** `TranscriptMessage.Time` is the recorded time of the entry a message stands for: a prompt, an assistant message, a system message, a result or an edit. A marker appended for a call of an assistant entry, a launch or an executable input, has none. `TranscriptMessage.Progress` is the entry's commentary flag. Both stay out of JSON, as `Entry.Commentary` does, so the goldens did not change.
- **Preferences.** `readerPrefs.hideProgress` and `hideTimes` are false at opening. `p` and `T` toggle them in the root model beside `s`, `t` and `d`. A query, the fuzzy picker and a rename editor take both as text.
- **What `p` hides.** The runs of prose of a `Progress` message and nothing else. Its calls follow `t`. An entry that shows nothing else loses its heading and its separator with the prose. Where a call stays on screen, it heads the entry instead. Runs of tool activity are formed as before, so hidden commentary still ends one: in grouped mode the headers of two runs then follow one another, each closing its own entry.
- **Dimming.** Commentary is laid out as any assistant prose and its rows then pass through `Styles.subdued`, which adds the faint attribute and applies it again after each reset inside a row. Markdown in the tagged build keeps its structure that way. A terminal that takes no styling gets the rows unchanged. The plain find view does not dim.
- **Times.** A heading ends in ` · HH:MM`, local time, when its message has a time, the reader shows times and the content width holds it. A missing time shows nothing. The time is never clipped and never wraps. The plain find view shows it in its headings too. Headings are structural rows, so no search matches a time. A heading is rendered on every layout and `T` adds or removes no row.
- **Reach.** A hit inside hidden commentary shows the run of prose it lies in, by the frame's one reveal (`reveal.part` now names a call or a prose part). The calls of the same entry stay as the tool mode has them. Clearing the search keeps the run readable until the reader scrolls it away or presses `p`, also when the search is cleared a second time with no selected occurrence. A global result on a commentary line reveals everything recorded on that line, as for other hidden text. A group toggled elsewhere keeps a commentary reveal, because no group shows prose.
- **Retiring a reveal.** `retireShownReveal` now asks whether the preferences hide the one part a reveal names (`readerPrefs.hides`). Before, it asked about the whole message, so a revealed call of a commentary entry would have stayed revealed after `t` showed it while `p` hid the prose beside it. In grouped mode no preference shows a call, so `refilter` also retires a reveal once the reader's open groups and the preferences show all it covers (`revealShownBy`). The next `p`, `d` or `s` then hides that text with the rest.
- **Details.** A tool detail shows its one message under every filter, and its heading now has a time. Its rows therefore follow `hideTimes` and no other preference (`readerPrefs.forDetail`): the cached projection of a search-opened detail is prepared again when it changes, and `rowsFollowReader` no longer takes every detail as current.
- **Copy.** `c` on a call of a commentary entry copies the call, also on the heading above it. Where the applied filter hides the prose of a message and a search revealed one run of it, `c` copies that run alone.
- **Reading position.** A reader on a row that `p` removes lands on the last row of the text before it. Any other row keeps its place.
- **Committed search.** `p` and `T` reissue the plain rows in the worker and keep the selected occurrence and the reading row. Until the worker delivers, the old rows are neither copied nor opened (`rowsFollowReader`). Recorded for [Task 11](#task-11-reflow-without-blocking-navigation) with `t`, `s` and `d`.
- **Hint and empty state.** The help line reads `p progress on` or `p progress off` after the edit hint, where the transcript has commentary. A transcript that shows nothing names `p shows progress` after `d shows edits`. No decoder gives one transcript both commentary and system messages, so `TestViewerProgressHintOrder` builds its messages by hand.

**Carried notes, discharged on 2026-12-23.**

- **From Task 7.** A run of prose of a commentary entry is marked hidden (`visibility.showsProse`) while its calls keep their own decision. `revealFor` gives a hit in hidden prose a reveal. `copyText` does not copy prose the reader hid. `TestRefilteredMatchesFreshLayout` crosses both preferences with the earlier ones, a revealed commentary message and each revealed run of its prose, and adds Claude-shaped messages marked as commentary, whose prose a call splits, leads or follows: 54 filters for the Claude cases, 44 for Codex and 75 for the commentary case.
- **From Task 8.** `TestViewerHiddenProgressBetweenGroups` checks the rows around hidden commentary in grouped mode and each group opened alone. The two headers are separated by the blank row that closes the first entry, not adjacent as the note expected: a header closes the entry of its first member.
- **From Task 9.** The hints and the empty state name `t`, `d`, `p`, `s` in that order, each only where it changes rows (`hasProgress`).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these.

- The time stands in the heading of the message that stands for its entry, also on a tool result and on an opened result or edit detail. A marker row has no heading and shows none. The [design](design.md#what-the-reader-sees) shows times at the right edge of the first row, which is [Task 14](#task-14-style-the-conversation).
- `T` has no hint on the help line, as in the design mock-up. The `p` hint shows only where the key changes rows, as the other hints do.
- Commentary is dimmed by the faint attribute over rendered rows, not by a style of its own. Some terminals ignore that attribute, and a monochrome cue is Task 14.
- A hit in hidden commentary reveals its run of prose and not the calls of its entry.
- The fields are negative (`hideProgress`, `hideTimes`) because the zero value of the preferences is the opening state.

**Timings on 2026-12-23.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate (run `3c7ddec4-7e68-4b2b-bfdd-7954830bff44`). `TestReaderProgressLatency` toggles `T` from the middle of each transcript. On the Codex workload, whose 100 progress notes are explicit commentary, it then toggles `p`, steps a search through 100 hits that each lie in another hidden note, and toggles `p` during a committed search of the answers. Every sample checks the rows, the heading or the reveal, the reading anchor and the top row. Claude records no phase, so only `T` runs there.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Times toggle, Claude, FTS5 | 1.199 | 1.609 | 1.770 | 1050349 |
| Times toggle, Codex, FTS5 | 1.341 | 1.850 | 2.333 | 1084606 |
| Times toggle, Claude, Glamour | 1.196 | 1.498 | 1.714 | 928229 |
| Times toggle, Codex, Glamour | 1.313 | 1.799 | 2.113 | 855983 |
| Progress filter, Codex, FTS5 | 1.616 | 2.079 | 2.354 | 1128795 |
| Progress filter, Codex, Glamour | 1.845 | 3.639 | 4.873 | 2111341 |
| Hidden note step, Codex, FTS5 | 4.777 | 5.162 | 5.215 | 2458234 |
| Hidden note step, Codex, Glamour | 4.953 | 5.438 | 5.671 | 2458170 |
| Progress filter in a committed search, Codex, FTS5 | 4.977 | 5.365 | 5.527 | 2464555 |
| Progress filter in a committed search, Codex, Glamour | 5.156 | 5.626 | 5.726 | 2464522 |
| Tools cycle, Codex, FTS5 | 2.020 | 2.697 | 2.813 | 1299876 |
| Group toggle, Codex, FTS5 | 2.027 | 2.638 | 2.726 | 1491922 |
| Edit filter, Codex, FTS5 | 1.345 | 1.793 | 1.935 | 1033116 |
| System filter, FTS5 | 1.642 | 2.203 | 2.456 | 1195131 |
| Claude focus, FTS5 | 0.095 | 0.432 | 0.925 | 226041 |
| Claude scroll, FTS5 | 0.097 | 0.398 | 0.727 | 226484 |
| Jump to a hidden line, FTS5 | 1.187 | 1.639 | 1.891 | 953172 |
| Open from the list, FTS5 | 17.882 | 18.349 | 19.015 | 11061800 |
| Open from the list, Glamour | 84.698 | 88.208 | 96.029 | 51440114 |

First transitions, each timed on its own and held to the limit: a first `T` took 1.3–2.6 ms, a first hide of progress 1.1–1.3 ms and a first show 1.6–3.0 ms. A first search into a hidden note took 12.3 ms, opening, typing and committing it. In a committed search a first show took 5.4–5.7 ms and a first hide 4.7–4.9 ms. Showing progress in the tagged build renders the notes as Markdown again, which is the 3.6 ms at p95. Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit, 30.970 ms in the FTS5 run. Opening has no limit until Task 11. No run of the base under the same conditions was made, so the existing classes are not compared with Task 9. Focus and scroll allocate about 17 KB more per sample than Task 9 recorded: the transcript model holds a time for every message.

The first run of the new check failed its own position assertion in both builds (run `8a30c325-4e88-41bd-a9ec-434f127a0442`): the middle of each transcript is a heading row, which `T` changes. The check now starts on the text row below it. No production code changed for it.

**Verification on 2026-12-23.** Same host and settings, captured execution, on the final candidate (run `3c7ddec4-7e68-4b2b-bfdd-7954830bff44`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. Both packages passed `go test -race -count=1 -tags fts5,glamour -run 'Test(Prose|Transcript|Golden|ParseTranscript|Display|Codex(FileChange|Consumers|Decoder|Calls)|ClaudeDecoder|Progress|Subdued|Reader|Viewer|AppFind|AppCopy|App_Copy|AppVisibility|AppSystem|AppGlobal|AppTools|AppToolGroup|AppEdits|AppProgress|ToolGroup|OpenGroups|SystemRows|ToolRows|ToolsKeep|PartAt|Refiltered|SourceGroup|AppFrames|Find(Corpus|Exact|Text))'`. The files did not change during the run. The full repository suite, macOS and a real terminal were not run, so the faint attribute was not seen on a screen. No archive, index, export or MCP path changed.

Faults were injected one at a time into the changed production lines, in a copy of the candidate. Of 76 in the first candidate, 63 made a new test fail, three of them after the fault was rewritten to compile, and three more failed existing tests of the whole TUI suite. Tests were added for eight: a reveal that names one part (two faults), the order of the hints, the empty state of a transcript without commentary, a time on rows that are not wrapped, the standard dimming style, a call reveal retired by `t` and a whole-message reveal retired by an open group. Two survive. Dropping the preference from the `p shows progress` condition changes nothing a current layout can show, as for `d` in [Task 9](#task-9-filter-edits-independently). Binding one more key to the `T` action is no fault a test can name. Of 12 more faults in the corrections below, 10 made a test fail. The two survivors change nothing a test can see: the reveal guard before the second layout in `refilter` saves that layout and decides nothing, and resolving an anchor that already names a part of its message lands on the same element.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task edits that file and not that literal.

**Run store and disk on 2026-12-23.** The volume that holds the home directory filled up during the first fault-injection rounds: they added about 2.4 GB of test binaries to a Go build cache of 27 GB. Capture then refused new commands (`run storage is unavailable`, no quarantine and no incident recorded). One rerun of the latency checks ran outside capture, with a build cache under `/tmp`, and its results were superseded by the captured run above. The maintainer cleared the cache with `go clean -cache` and capture worked again. Later builds of this task kept their cache under `/tmp`.

**Reviews on 2026-12-23.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of one candidate (patch `78332884`, 20 modified files and the two new test files), one review after another. Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. Corrections started once all six had been dispatched, while the two security reviewers were still reading their copies.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, two P3 | REQUEST_CHANGES, two P2 | 1, 2, 5 and 6 below |
| Behavior | COMMENT, two P3 | REQUEST_CHANGES, two P2 and one P3 | 1–4 below |
| Security and privacy | APPROVE, one P3 | APPROVE | 7 below. Codex names finding 1 as a presentation defect without disclosure |

1. **A stale time in a search-opened detail (Codex quality and behavior P2, Claude behavior P3).** The worker reused the detail's projection by message and width alone, so `T` pressed there kept the old heading until a resize or another hit. Before this task no preference changed a detail. Fixed by `forDetail` in the reuse check. `TestViewerDetailTimesFollowReader` fails without it.
2. **A global reveal that outlived the reader's own choices (Codex quality and behavior P2).** In grouped mode with progress hidden, a result on a commentary line reveals the note and its call. After the reader opened that call's group and pressed `p`, the reveal stayed, because `retireShownReveal` reads the preferences alone and they show no call in grouped mode. A second `p` then left the note on screen. The same held for `d` and `s` since Task 8. Fixed in `refilter`, as above. `TestViewerProgressRevealRetires` fails without it.
3. **An old heading after a cancelled draft (Codex behavior P3).** In a detail the reader opened, with a committed search and `T` pending, a draft started and cancelled took the detail's old rows for current and cancelled their replacement. Fixed by `forDetail` in `rowsFollowReader`. The same test holds it.
4. **A note hidden again by a second clear (Claude behavior P3).** A row of a message's leading element names the message alone, so clearing a search with no selected occurrence, by an empty query or after no match, computed no reveal for the note the reader was on. A revealed call that leads its message had the same fate since Task 7. Fixed: `clearFindAt` resolves such an anchor to the element the reader saw. `TestViewerFindHiddenProgress` fails without it.
5. **One decision written three times (Claude quality P3).** Fixed: `readerPrefs.hidesPart` serves `hidesAny`, `hides` and `revealFor`.
6. **Dimming applied again only after `ESC[0m` (Claude quality P3).** The reviewer could not tell which resets the Markdown renderer emits. The pinned termenv 0.16.0 and chroma 2.14.0 emit that one reset. Not changed. `TestSubduedCoversStyledMarkdown` now renders prose, inline code, a list, a link, a highlighted fence and a table through the tagged renderer with a styled theme and checks that no visible cell is left at full intensity.
7. **No escape test over dimmed rows (Claude security P3).** Not a defect: the escaping runs before the dimming in both builds. `TestProgressRowsEscapeControlSequences` now sends hostile commentary, a dimming sequence and a reset of its own among it, through the dimming with styling forced, laid out whole and split by a call.

The corrections were verified by the runs and the fault injection above. No review was repeated: each correction is the one its reviewer proposed, findings 2 and 4 widen it to the inherited cases they name, and each has a test that fails without it. Findings 1 and 4 are corroborated by a Claude role and Codex, the first on the assumption that Codex's provider is OpenAI. Nothing qualified for indexing as a systemic P0 or P1 finding. Two test patterns were indexed: `kk:test-patterns:capy:lipgloss-forced-styling-in-tests` and `kk:test-patterns:capy:vault-tui-heading-times`.

**Evidence requests.** None was needed for a verdict. Codex behavior named `find_picker.go`, `raw.go` and the MCP transcript consumer as optional reads for wider confidence. They were not supplied: `TestViewerFindEditsPreference` already drives the picker through the same reveal path, and no MCP code reads the new fields. The Claude roles did not read every supplied file in full and say which.

**Declined or deferred, 2026-12-23.**

- **Rows painted until the worker delivers.** Inherited, recorded under [Task 11](#task-11-reflow-without-blocking-navigation). `p` and `T` are two more keys for it. Not changed here.
- **A cue for progress without color, and the time at the right edge.** [Task 14](#task-14-style-the-conversation).
- **A reveal inside an open group after a search is cleared.** In grouped mode a cleared search can leave a reveal that an open group already shows, until the next relayout on Update retires it. It changes no row. Recorded under Task 11 with the worker's normal restoration.

**Known limits and follow-up, 2026-12-23.** Follow-up for later tasks is recorded in those tasks: [Task 11](#task-11-reflow-without-blocking-navigation), [Task 12](#task-12-reuse-layouts-when-switching-modes), [Task 13](#task-13-pan-intact-code-and-tables), [Task 14](#task-14-style-the-conversation), [Task 16](#task-16-browse-prompts-and-help), [Task 17](#task-17-ship-markdown-by-default), [Task 18](#task-18-verify-the-keyboard-reader) and [Task 21](#task-21-copy-displayed-selections).

## Task 11. Reflow without blocking navigation

- **Status:** done
- **Depends on:** Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Reflow without blocking navigation](implementation.md#11-reflow-without-blocking-navigation)

- [x] 11.1 Use `viewer_find.go` scheduling and immutable target snapshots for initial enrichment and width reflow. Filter the first frame before display. Keep clipped rows during reflow and remove hidden content immediately.
- [x] 11.2 Apply only current results in `viewer.go` at the live anchor. Exercise rapid resizes, stale results, search, return, quit and errors.

### Carried from earlier tasks

- **From Task 5, 2026-12-22.** During a committed search the filtered rows come from the worker, so the previous rows stay painted and copyable until the result applies. `refilter` renders newly shown messages on Update, which is cheap for system text only. Owner: whoever implements Task 11. Verified by its held-worker tests.
- **From Task 7, 2026-12-22.** The note above now covers tool activity, which is hidden far more often. Task 7 closed two of its consequences: rows that await new preferences are neither copied nor opened (`rowsAwaitPrefs`), and clearing a search over them reveals only a selected occurrence. Still open, and found by the Codex behavior and security reviews of Task 7: those rows stay painted until the worker delivers, one round trip of 6–14 ms on the 10,000-line workload. Next action: remove newly hidden rows from the frame on the key that hides them, as the Task 11 table requires, and hold a worker in a test to check the intermediate frame. `refilter` also renders on Update the prose a mode change joins or splits. That is Markdown in the tagged build and has no observed input: no assistant message with several text parts was found (Task 3). The `t` cycle took 3.3–5.1 ms at most. Owner: whoever implements Task 11.
- **From Task 6, 2026-12-22.** Opening lays the session out on Update: about 20 ms in the FTS5 build and 90–114 ms in the Glamour build on the 10,000-line fixture, from the list and from a result alike. An asynchronous opening must resolve the requested jump, its reveal and its detail against the first prepared layout. Owner: whoever implements Task 11. Verified by rerunning `TestReaderJumpLatency` and by its held-worker tests.
- **From Task 6, 2026-12-22. Inherited.** `jumpTo` returns through any parent frames before it jumps. Only tests reach that loop: the root calls it on a freshly loaded session. Owner: whoever implements Task 11. Next action: when the opening resolves its jump against the first prepared layout, delete the loop with the two tests that exercise it (`TestViewer_JumpToMainLineWhileInSubagentReturns` and the "global jump from nested detail" case of `TestViewerTargetsNested`), or keep it if an already loaded viewer can then receive a jump. Verified by the remaining jump tests.
- **From Task 8, 2026-12-23.** Opening or closing a group during a committed search prepares the plain rows again in the worker, as a preference change does (`applyChoices`). The old rows stay painted until the result applies, and `rowsAwaitReader` keeps them from being copied or opened. Remove the members of a group from the frame on the key that closes it, with the rows the note above covers. Owner: whoever implements Task 11. Verified by its held-worker tests.
- **From Task 8, 2026-12-23.** Two more places paint rows of an earlier filter until the worker delivers, both found by the Codex security review of Task 8. A reveal retired by a clear stays painted on the plain rows. `restoreTarget` returns a frame that was suspended with a normal restoration pending without refiltering it, so a preference changed elsewhere shows on it only when the worker delivers. Copy, enter and toggles are refused on all such rows (`rowsFollowReader`). Owner: whoever implements Task 11. Verified by its held-worker tests.
- **From Task 8, 2026-12-23.** A width change restores the reader to the first row of the element they were on: `rewrap` takes `findReadingAnchor` and `rowForAnchor` returns the element's row. That is so for every element since before this feature, and now for a group header and the separator below it. The plan asks for the element and its row delta. Owner: whoever implements Task 11. Verified by a resize from the separator below a closed header and from a later row of a long answer.
- **From Task 9, 2026-12-23.** `d` during a committed search is a third key whose newly hidden rows stay painted until the worker delivers, with `t` and `s` in the notes above. Copy and enter are refused on them (`TestViewerFindEditsPreference`). Remove the marker rows on the key with the rest. Owner: whoever implements Task 11. Verified by its held-worker tests.
- **From Task 10, 2026-12-23.** `p` is a fourth such key: commentary the reader has just hidden stays painted in the plain view until the worker delivers, and copy is refused on it (`TestViewerFindProgressPreference`). `T` prepares the plain rows again too, though it hides no text. Showing commentary again renders it on Update (`refilter`), which is Markdown in the tagged build: a hidden element keeps no rows, so the 100 notes of the fixture are rendered on every show, 1.6 ms at the median and 5.1 ms at most. A normal restoration that the worker prepares (`runFindRequest`, `r.normal`) does not retire a reveal that the reader's open groups already show, as `refilter` now does: the next relayout on Update retires it. Owner: whoever implements Task 11. Verified by its held-worker tests.

### Execution context

2026-12-24 · Started at `a459a12503e10a049e31d9579baca6bd3139b324` with Tasks 1–10 complete and no staged, unstaged or untracked changes. `loadSession`, `pushTarget`, `rewrap` and `refilter` laid out on Update, through Glamour in the tagged build. Only a search, and the return from one after a width or filter change, used the worker. `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed on that revision before any edit (run `2354ee65-3dd9-4a57-a83d-b7c8aaf5cea6`).

**Observed on 2026-12-24.** With the production change in place and before any test was touched, six tests failed in the FTS5 build (run `88736d34-9334-40e6-9176-8fdfa5b17e32`).

- `TestViewer_JumpToMainLineWhileInSubagentReturns` and the "global jump from nested detail" case of `TestViewerTargetsNested` exercised the loop in `jumpTo` that this task removes. Both are deleted, as the note carried from Task 6 asks.
- `TestViewerHeaderTimes` and `TestViewerToolGroupKeepsReadingPlace` read the rows of a new width right after `setSize`. They now run the reflow first (`reflowed`).
- `TestViewerFindCancelAfterResize` expected a draft cancelled after a resize to land on the first row of the reader's message. It now expects the reader's row within it, five rows further down.
- `TestViewerFindHiddenTools` required the marker of a result the reader had just hidden to stay painted until the worker delivered. It now requires the opposite.

Ten more assertions passed on rows of the old width without meaning to and now wait for the reflow. The tagged build failed 21 more tests, each of which compared rows across an opening or a newly shown note that is now rendered in the worker. The helpers `newTestApp`, `visibilityApp`, `press`, `readerModel` and five viewer constructors run that work to its end, and twelve call sites use `reflowed`. No assertion was relaxed.

The candidate works as follows.

- **Draft and final layouts.** A layout made on Update is a draft: text the build renders as Markdown gets its escaped, wrapped source as a stand-in (`draftTranscript`, `redrafted`, `displayElement.draft`). The worker makes final layouts, which render it and take no stand-in from the layout they start from. No production function makes a final layout outside the worker: `renderTranscript`, `refiltered` and `renderBody` are test helpers now. The default build renders no Markdown, so it has no draft and a filter change there needs no worker, as before. Tool rows, diffs, markers and system text are never drafts.
- **Scheduling.** A reflow is a normal request of the frame's existing worker that follows the reader (`findRequest.follow`). The scheduler queues one before every command when the normal view is on screen, no search stands over it and its rows are stale: another width, another filter or a draft (`ensureLayout`, `layoutStale`). Nothing else records that a layout is wanted, so a resize, a filter, a cleared or cancelled search and a restored frame all end there. One job runs and one request waits. A request for another width or filter replaces the one that waits, and is dropped where the rows on screen have meanwhile become the wanted ones. The worker checks its context between two elements, every 256 lines inside the diff of an opened edit and before a renderer call starts. A call in progress finishes.
- **Applying.** A result applies only under its own work identity, and a reflow only if its width and filter are still the frame's (`applyFindResult`). It lands on the element that owns the reader's top row at that moment and on their row within it, clamped to the rows the element now has (`readingPlace`). A reader on the last page stays on the last page, so `G` pressed while the worker ran is not undone. The focus stays on its marker, and a focused marker the reader could see stays in the window (`land`). A frame that is suspended, left or quitting installs nothing: its completion only retires the worker.
- **Opening.** `loadSession` and `pushTarget` lay out a filtered draft on Update, for a main transcript, a sidecar, a child session and a tool detail alike. A global result resolves its jump, its reveal and its detail against that first layout, as before. The Markdown follows from the worker.
- **Unmeasured width.** A session opened before the terminal reported its size is laid out at the fallback width of 80, and nothing is rendered for it. The first measured width lays it out again on Update as a draft, so the first frame fits the window.
- **Width change.** The rows stay, clipped to the window by `fitRow`, and the header says `laying out…` until the reflow applies. A change of height alone moves the window and rebuilds nothing.
- **Filter change in the normal view.** `refilter` still runs on the key, at the width the rows have. It reuses every row both filters show, also rendered ones, and lays newly shown prose out as a draft.
- **Filter change in a committed search.** The worker still prepares the plain rows. Until it delivers, the rows on screen are painted without the elements the new filter hides (`concealed`, `windowRows`): a preference, a closed group, a tool mode without headers or a retired reveal. The occurrence the reader selected stays. Text the new filter adds arrives with the result. `]` and `[` skip the markers that are painted no longer and a scroll steps over such rows (`pastConcealed`). `T` hides no row: the headings of rows that wait are painted without their times instead (`timelessHeading`), also in a tool detail, and showing the times again waits for the worker. Scroll bounds are those of the old rows for that interval.
- **Search, cancel, clear and return.** A search supersedes a reflow. A cancelled draft returns to the normal rows it started on at once, whatever their width, and the reflow is queued again. A restored frame lays its normal rows out under the current preferences on the return itself (`restoreTarget`), then reflows to a new width. A clear that must wait for normal rows keeps its own anchor, as before.
- **Failure.** A renderer error or unsafe renderer output shows the escaped source of that message, as before, and is now counted: the header reads `Markdown failed · N as plain text`. A reflow that returns an error leaves the rows on screen and the header reads `layout failed`. Neither shows the error's text. A failed reflow is not repeated until the width or the filter changes, or a search ends.
- **Dead loop.** `jumpTo` no longer returns through parent frames. The root calls it once, on a freshly loaded session.

**Carried notes, discharged on 2026-12-24.**

- **From Tasks 5, 7, 8, 9 and 10, rows painted until the worker delivers.** Hidden on the key for `s`, `t`, `d`, `p`, a group the reader closes, a mode that drops the headers and a reveal a clear retires. `TestViewerFindConcealsHiddenRows`, `TestViewerClearConcealsRetiredReveal` and `TestViewerFindHiddenTools` hold the worker and read the frame in between. A time that `T` hides leaves the headings on the key too (`TestViewerFindHidesTimesOnTheKey`).
- **From Task 7 and Task 10, Markdown on Update.** `refilter` lays newly shown or newly joined prose out as a draft. `TestViewerUpdateNeverRendersMarkdown` counts renderer calls through an opening, a first width, tool modes, a jump, a resize, a sidecar, a return, a cleared search and a restored frame: none on Update.
- **From Task 6, the opening.** The first layout is made on the opening key and the jump resolves against it. `TestAppJumpResolvesOnFirstLayout` and `TestAppJumpHeldThroughRendering` check the place before and after the Markdown arrives, also behind a detail the result opened.
- **From Task 6, the `jumpTo` loop.** Deleted with its two tests.
- **From Task 8, a restored frame.** `restoreTarget` refilters normal rows before it queues anything, and plain rows that wait are concealed (`TestViewerRestoredFrameFollowsPreferences`).
- **From Task 8, the row within an element.** A width change, a restored frame at another width and a draft cancelled after a resize keep the reader's row within the element, clamped. `TestViewerReflowHeldThroughResizes` resizes from a later row of a long answer and `TestViewerReflowKeepsStructuralRow` from the separator below a closed header.
- **From Task 10, a reveal an open group shows.** Normal rows from the worker retire it when they apply (`retireOpenedReveal`, `TestViewerReflowRetiresRevealInOpenGroup`).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these.

- **No loading state.** The [plan](implementation.md#11-reflow-without-blocking-navigation) shows one until the first plain layout is available. That layout is made on the opening key, so it is always available: parsing and plain wrapping took 18 ms at the median on the 10,000-line workload in both builds. Smallest alternative: parse and wrap in the worker behind a loading frame. That takes those 18 ms off Update and costs every opening a frame without text and a jump that resolves late. Multi-megabyte sessions were not measured.
- **Fallback width before the first measurement.** A direct launch lays out twice on Update: at 80 columns when the model is built, and at the measured width. The alternative is to defer the first layout, and any jump with it, until the width is known.
- **Element and row on a width change.** The reader keeps their row within the element, as the [position table](implementation.md#position-and-ownership-rules) says. The same row of a long answer is other text at another width.
- **Where pending work shows.** In the location segment of the header, before the session ID. Task 15 reworks that header.
- **A failed reflow is not retried by itself.** The reader sees `layout failed` over the rows they had. No real input produces one today: the worker returns only cancellation.
- **The last page and the focus win over the row.** A reader on the last page stays on the last page when a reflow applies, and a focused marker they could see stays in the window, also where that moves the top row. Both came from the reviews below. A transcript that fits its window has no last page.
- **Times leave on the key, and return with the worker.** After `T` in a committed search the headings are painted without their times at once. Showing them again waits for the rows that have them.
- **A clear that waits keeps its anchor.** A reader who scrolls the plain rows while their return to the normal view is prepared still lands on the cleared search's anchor. Inherited. Task 15 owns that a pending clear cannot undo a jump.

**Timings on 2026-12-24.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the reviewed candidate (run `e916ddb0-067a-42d2-a16e-c9cf1cb1892a`). `TestReaderReflowLatency` is new. It opens each fixture from the list, narrows the window from 100 to 80 columns in the middle of the transcript, and then holds the worker. An opening and a resize are each recorded twice: the frame their own key paints, which is held to the limit, and the completed layout, which is recorded without one, as the [protocol](implementation.md#interactive-checks) asks. Every sample checks that the frame fits the window, shows the filtered rows and paints no call. The held result is delivered after 100 page steps and must land on the reader's place then, at the new width.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Open, first frame, Claude, FTS5 | 17.883 | 19.013 | 20.133 | 11035313 |
| Open, first frame, Codex, FTS5 | 17.882 | 18.465 | 20.274 | 10236118 |
| Open, first frame, Claude, Glamour | 18.319 | 20.041 | 20.529 | 11049967 |
| Open, first frame, Codex, Glamour | 17.822 | 18.526 | 20.342 | 10266197 |
| Open, completed, Claude, FTS5 | 17.537 | 18.006 | 18.146 | 11027850 |
| Open, completed, Codex, FTS5 | 17.639 | 18.385 | 20.412 | 10238897 |
| Open, completed, Claude, Glamour | 97.246 | 102.355 | 130.321 | 58427659 |
| Open, completed, Codex, Glamour | 92.078 | 93.752 | 96.385 | 52847694 |
| Resize, first frame, Claude, FTS5 | 0.179 | 0.482 | 0.592 | 322222 |
| Resize, first frame, Codex, FTS5 | 0.190 | 0.503 | 0.658 | 322995 |
| Resize, first frame, Claude, Glamour | 0.192 | 0.479 | 0.726 | 322206 |
| Resize, first frame, Codex, Glamour | 0.191 | 0.516 | 0.677 | 327592 |
| Resize, completed, Claude, FTS5 | 12.805 | 13.093 | 13.379 | 7437786 |
| Resize, completed, Codex, FTS5 | 12.375 | 12.902 | 14.038 | 6711724 |
| Resize, completed, Claude, Glamour | 79.900 | 83.019 | 86.510 | 47468377 |
| Resize, completed, Codex, Glamour | 75.071 | 76.951 | 78.432 | 42842148 |
| Held worker, scroll, Claude, FTS5 | 0.116 | 0.245 | 0.363 | 231303 |
| Held worker, scroll, Claude, Glamour | 0.120 | 0.330 | 0.403 | 230516 |
| Held worker, tool mode, Claude, FTS5 | 1.901 | 2.608 | 2.787 | 1310591 |
| Held worker, tool mode, Claude, Glamour | 1.951 | 2.705 | 2.944 | 1179182 |
| Held worker, draft and cancel, Claude, FTS5 | 0.179 | 0.430 | 0.680 | 480362 |
| Held worker, back to the list, Claude, FTS5 | 0.109 | 0.309 | 0.539 | 268907 |
| Held worker, quit, Claude, FTS5 | 0.024 | 0.157 | 0.220 | 213056 |
| Open a result on a hidden line, first frame, FTS5 | 19.102 | 19.436 | 19.928 | 12034620 |
| Open a result on a hidden line, first frame, Glamour | 19.265 | 19.885 | 25.070 | 12055184 |
| Open a result on a collapsed result, first frame, FTS5 | 19.158 | 19.974 | 21.213 | 12053674 |
| Open a result on a collapsed result, first frame, Glamour | 19.270 | 20.072 | 21.422 | 12051922 |
| Progress filter, Codex, FTS5 | 1.729 | 2.153 | 2.474 | 1155543 |
| Progress filter, Codex, Glamour | 1.729 | 5.617 | 5.760 | 2638204 |
| Tools cycle, Claude, FTS5 | 1.885 | 2.576 | 2.765 | 1287261 |
| Group toggle, Claude, FTS5 | 1.898 | 2.443 | 2.672 | 1472561 |
| Hidden call step, Claude, FTS5 | 5.386 | 5.780 | 6.121 | 2514886 |
| Edit filter in a committed search, Claude, FTS5 | 5.275 | 5.669 | 5.856 | 2502947 |
| Claude focus, FTS5 | 0.105 | 0.460 | 0.768 | 226269 |
| Claude scroll, FTS5 | 0.103 | 0.401 | 0.714 | 226709 |
| Jump to a hidden line, FTS5 | 1.208 | 1.700 | 2.148 | 967686 |

The first frame of an opening is now the same in both builds, where the tagged build took 85 ms at the median in Task 10 and had no limit. `TestReaderJumpLatency` holds its three openings to the limit from this task on. The tagged build's draft has 7,900 rows for the Claude fixture and its rendered layout 5,300: the reader's row is restored within its element. The progress filter in the tagged build now ends when the worker has rendered the shown notes, which is the 5.6 ms at p95. Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit: 32.475 ms (FTS5) and 33.248 ms (Glamour). No run of the base under the same conditions was made, so the existing classes are not compared with Task 10. Not measured: retained heap, multi-megabyte sessions, macOS and a real terminal.

Two runs of the new check failed while it was written. The first delivered the held result after the classes that press `/`, `q` and Ctrl+C on copies of the same frame: those keys cancel the worker the copies share, so the result was a cancellation. The delivery now comes before them. The second timed a join of every row inside the tool-mode sample: the check now compares row counts. No production code changed for either.

**Verification on 2026-12-24.** Same host and settings, captured execution, on the reviewed candidate (tracked patch `8845ec6b` with Git defaults, new files `a3a4208c`, run `e916ddb0-067a-42d2-a16e-c9cf1cb1892a`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. The whole TUI package passed `go test -race -count=1 -tags fts5,glamour`, and `go test -race -count=1 -tags fts5 -run 'Reflow|Conceal|RestoredFrame|FirstMeasured|JumpResolves|LayoutTranscript|Viewer|AppFind|Reader'` passed. `./internal/vault` is not changed by this task and ran without the race detector only. The full repository suite, `cmd/capy`, macOS and a real terminal were not run. No archive, index, export or MCP path changed. The runs made while the task was written went through a script outside capture and are not recorded here.

Faults were injected one at a time into the changed production lines, in a copy of the tree (run `5757ff56-bc8c-43c4-8f26-242e9f7ffa7f` and two shorter ones outside capture). Of 59 in the first round, 54 made a test fail and two did not compile. Three survived.

- Excluding a reflow from the width a snapshot records changed nothing: a reflow copies the rows' own width into the search state first. The exclusion is removed.
- Treating a reflow as a search in `applyChoices` reissued it at the place it was queued for. `TestViewerReflowHeldThroughChoices` now scrolls between the choice and the result.
- Dropping the refilter from `retireOpenedReveal` left rows the scheduler then prepared again. `TestViewerReflowRetiresRevealInOpenGroup` now requires them on the result itself, with no further work.

Of six more, among them compiling forms of the two above, five made a test fail. The sixth kept `layout failed` in the header after a return to the width of the rows, and `TestViewerReflowFailure` now covers it.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task edits that file and not that literal.

**Reviews on 2026-12-24.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of one candidate (the reviewed candidate above, patch file `5698ff72`: nine production files, of which `reflow.go` is new, and nineteen test files), one review after another. Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. Corrections started once all six had been dispatched, while the two security reviewers were still reading their copies.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, four P3 | REQUEST_CHANGES, four P2 and one inherited P3 | 1–4, 7–9 below |
| Behavior | COMMENT, one P3, one inherited P3 and an evidence gap | REQUEST_CHANGES, three P2 | 1, 2, 5, 6 and 11 below |
| Security and privacy | APPROVE, four notes | REQUEST_CHANGES, one P2 | 7, 10, 12 and 13 below |

1. **Rows painted no longer still took the focus and scroll steps (all four quality and behavior reviewers: Codex P2 twice, Claude P3 twice).** During a committed search whose rows waited for the worker, `]` could focus a marker the reader had just hidden, and `j` moved through hidden rows without moving the window. The [plan](implementation.md#11-reflow-without-blocking-navigation) excludes newly hidden rows from focus as well as from painting. Corroborated by two providers, the second assumed. Fixed: `focusMarker` skips such markers and a scroll steps over such rows (`pastConcealed`). `TestViewerFindConcealedNavigation` holds the worker.
2. **Cancellation did not reach inside a long diff (Codex quality and behavior, P2).** An opened edit is one element, so a superseded layout styled every line of it before the next request could start. Fixed: `renderDiffBody` looks at its context every 256 lines. The same finding names the element list, its sort and the row index as work before the first check: that is linear in the number of elements and was not changed.
3. **A job cancelled while it waited for the shared renderer still rendered one message (Codex quality P2, Claude quality P3).** Jobs of different frames overlap on the one Glamour renderer. Corroborated. Fixed: the renderer takes the layout's context and starts no call when it has ended, a call that was not made counts no failure, and a layout returns its context's error also after its last element.
4. **The rows to leave out are worked out on every frame (Codex quality, P2, with the breach of the limit marked unverified).** Measured instead of cached: scrolling and moving the focus under a held filter change in a committed search took 0.3 ms at the median and 0.9 ms at most on the 10,000-line workload (`TestReaderReflowLatency`, the two held find filter classes). Not changed.
5. **`G` pressed during a reflow ended above the new bottom (Codex behavior, P2).** The window kept its element and row, and the last page starts further down once the rows above it wrap to more lines. Fixed: a reader on the last page stays on the last page (`land`, `TestViewerReflowKeepsBottom`).
6. **A focused marker could leave the window (Claude behavior, evidence gap).** Rows above it that grow push it out, as when Markdown renders taller than its source. Fixed: a focused marker the reader could see stays in the window (`TestViewerReflowKeepsFocusVisible`).
7. **Times stayed painted after `T` in a committed search (Codex security P2, Codex quality as inherited P3, Claude security as a note outside the policy).** Inherited from Task 10, and wider with this task: leaving rows out brings headings into the window that were below it. Fixed for hiding: the headings of rows that wait are painted without their times, also in a tool detail (`timelessHeading`, `TestViewerFindHidesTimesOnTheKey`). Showing the times again still waits for the worker, which exposes nothing.
8. **Final layouts could still be made on Update (Claude quality, P3).** `renderTranscript`, `refiltered` and the tagged build's `renderBody` had only tests as callers after this task. Fixed: they are test helpers, and the build seam is `renderMarkdownBody` alone.
9. **The reveal of a selected occurrence was written twice (Claude quality, P3).** Fixed: `readerPrefs.selectionReveal` serves the worker and the rows left out.
10. **No test sent hostile text through a draft or through unsafe renderer output (Claude security, test gap).** Added `TestViewerReflowRowsEscapeControlSequences`, for the first frame, the clipped frame and the reflowed rows, and `TestViewerUnsafeMarkdownOutputIsDiscarded` in the tagged build.
11. **A clear that waits keeps its anchor (Claude behavior P3, Codex behavior as inherited).** Not changed: recorded above as an open decision and under [Task 15](#task-15-jump-by-turn-and-edit).
12. **`jumpTo` assumes a freshly loaded session (Claude security, optional hardening).** Its one production caller loads the session first. No guard was added.
13. **A search error still shows the error's text (Claude security, inherited note).** No renderer error reaches it: the worker returns only cancellation. Not changed. Owner: unassigned. Next action: use the fixed note of a failed reflow if a later task lets a renderer error reach `applyFindResult`. Verified by a search result with an error whose text names transcript content.

No review was repeated. Each correction is the one its reviewer proposed or a narrower one, findings 1 and 3 are corroborated, and each has a test that fails without it. The rules of findings 5 and 6 follow the plan's row for a scroll during a reflow and are held by their own tests. The Claude roles asked for the callers of the three moved functions and for the helper that runs commands in tests: a search of the package's production files found no other caller, and `runCmds` calls each command in the test's own goroutine. Nothing qualified for indexing as a systemic P0 or P1 finding. Two test patterns were indexed: `kk:test-patterns:capy:vault-tui-held-worker-reflow` and `kk:test-patterns:capy:bubbletea-value-copies-share-cancel`.

**Verification of the corrections on 2026-12-24.** Same host and settings, captured execution, on the final candidate (tracked patch `34703ee6` with Git defaults, new files `7e2c0274`, run `ac8303d5-5b57-45ac-ba7f-56555880cc80`): the same commands as above passed again. `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed, `go vet` was clean for both tag sets and `git diff --check` was clean. The whole TUI package passed under the race detector with `-tags fts5,glamour`, and the FTS5 race selection passed with `HidesTimes` added to it. The latency checks passed in both builds with unchanged fixture digests. The largest of the limited classes was one first frame of an opening at 35.044 ms in the FTS5 run, against a median of 17.8 ms, and an existing fuzzy edit at 33.459 ms in the Glamour run. The opening and completed-reflow classes of the table above repeated within 3% of their medians, and two classes were added for finding 4.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Held filter in a committed search, scroll, Claude, FTS5 | 0.297 | 0.556 | 0.706 | 738581 |
| Held filter in a committed search, scroll, Codex, FTS5 | 0.305 | 0.540 | 0.827 | 678454 |
| Held filter in a committed search, scroll, Claude, Glamour | 0.292 | 0.517 | 0.832 | 738580 |
| Held filter in a committed search, focus, Claude, FTS5 | 0.277 | 0.594 | 0.764 | 737632 |
| Held filter in a committed search, focus, Codex, FTS5 | 0.283 | 0.548 | 0.870 | 601480 |
| Held filter in a committed search, focus, Claude, Glamour | 0.278 | 0.520 | 0.586 | 737632 |

A third round of 17 faults in the corrected lines each made a test fail (run `03f6e4f3-2bec-4f13-a484-53ebb9142ab8`). The full repository suite, `cmd/capy`, macOS and a real terminal were not run.

**Known limits and follow-up, 2026-12-24.** Follow-up for later tasks is recorded in those tasks: [Task 12](#task-12-reuse-layouts-when-switching-modes), [Task 13](#task-13-pan-intact-code-and-tables), [Task 14](#task-14-style-the-conversation), [Task 15](#task-15-jump-by-turn-and-edit), [Task 18](#task-18-verify-the-keyboard-reader), [Task 20](#task-20-activate-mouse-targets) and [Task 21](#task-21-copy-displayed-selections).

- **Not measured.** Retained heap after repeated resizes and nested returns, multi-megabyte sessions and the large fence opened and resized through the root. The [protocol](implementation.md#layout-and-memory) blocks acceptance on retained growth from obsolete frames. Owner: whoever implements Task 18. Next action: run those measurements with the keyboard classes. Verified by the recorded heap after workers retire.
- **Not seen on a screen.** The clipped rows, the header note and the swap from escaped source to rendered Markdown were checked through `View` only. Owner: whoever implements Task 18. Verified by its real-terminal observations.

## Task 12. Reuse layouts when switching modes

- **Status:** done
- **Depends on:** Task 7, Task 11
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Reuse layouts when switching modes](implementation.md#12-reuse-layouts-when-switching-modes)

- [x] 12.1 Implement width, content, role, mode and style dependent layouts in `render.go` with immutable rows. Drop obsolete layouts and strip only generated right padding.
- [x] 12.2 Wire `m` through `app.go` and `viewer.go`. Use the pending-layout path for mode changes and newly revealed Markdown.
- [x] 12.3 Count actual layout calls across repeated toggles and composition changes. Verify anchor restoration, cache release after nested returns and absence of stale content for a replaced source.

### Carried from earlier tasks

- **From Task 7, 2026-12-22.** `refiltered` reuses rows by `elementKey` (message and part range), which also decides whether a run is literal or Markdown. The key has no width, mode or style: a layout is reused only for the same messages, platform, styles and width. Add the rendering mode to the key, or drop the rows, when `m` lands. `TestToolsKeepProseIdentity` pins that prose no shown call splits keeps one key in both tool modes. When a mode change joins or splits the prose of one message, the reader's row is restored to the element and clamped, not to the same line. Owner: whoever implements Task 12. Verified by its layout-call counts.
- **From Task 8, 2026-12-23.** A group header is rendered on every layout and never reused: it has no key of its own and shares `elementKey` with its first member, so the reuse map skips headers (`layoutTranscript`). In grouped mode every call with a row splits the prose around it, as in full mode, so prose of a mixed message is literal there. `groupRows` depends on the width. Owner: whoever implements Task 12. Verified by its layout-call counts in grouped mode.
- **From Task 10, 2026-12-23.** The rows of commentary are dimmed copies of rendered rows (`Styles.subdued`), reused by `elementKey` like any prose. A heading is rendered on every layout: its time follows `hideTimes` and is dropped where the width cannot hold it. A hidden element keeps no rows, so showing commentary again renders it again, where the [plan](implementation.md#12-reuse-layouts-when-switching-modes) lets a hidden element retain its variant. A tool detail depends on `hideTimes` alone (`readerPrefs.forDetail`): its cached find projection and the freshness gate both compare that. Owner: whoever implements Task 12. Verified by its layout-call counts across `p` and `T`.
- **From Task 11, 2026-12-24.** The pending-layout path for `m` is `ensureLayout`: it queues a reflow whenever `layoutStale` holds, which compares the width, the filter and `renderedTranscript.drafts`. Add the rendering mode to `layoutStale`, to the request's identity (`findRequest.wants` and the check in `applyFindResult`) and to `layoutTranscript`, whose `draft` argument already lays every body out as escaped source. A final layout started from another one reuses rows by `elementKey` and takes no stand-in (`displayElement.draft`). A width change reuses nothing: the worker lays the whole transcript out again, 12–13 ms in the FTS5 build and 75–80 ms in the tagged build on the 10,000-line workload. A hidden element still keeps no rows. `findViewState.normal` keeps the layout a request started from until the next one replaces it. Glamour caches one renderer for one width, so two frames reflowing at different widths rebuild it in turn: a cancelled job finishes at most the call it is in. Owner: whoever implements Task 12. Verified by its layout-call counts and its retained-memory check after nested returns.

### Execution context

2026-12-24 · Started at `e51ddedb109a4dda1eb6cab96458374510ec158b` with Tasks 1–11 complete and no staged, unstaged or untracked changes. `m` was bound to nothing in the reader. A layout reused rows by `elementKey` at one width, a hidden element kept no rows, and rendered rows held the padding Glamour fills its width with. `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed on that revision in a detached worktree before any edit (run `aa108cef-01fe-46f3-b09d-6903f5b59ed0`), which also recorded the Markdown benchmark and the latency checks compared below.

**Observed on 2026-12-24.** With the production change in place, `TestAppProgressPreference` failed: it compares a layout made from another one with a fresh layout, and such a layout now keeps the rows of what it hides. `TestRefilteredMatchesFreshLayout` makes the same comparison and was changed with the production code, before it ran. Both now compare what a layout paints (`withoutKept`), and `TestLayoutKeepsHiddenRows` checks the rows it keeps. The corrections changed one more assertion: `TestGlamourRenderStartsNoCallWhenCancelled` expected the escaped source for a cancelled call and now expects no rows. No other existing assertion changed.

The final candidate works as follows.

- **Mode.** `readerPrefs.plainText` is false at opening. `m` toggles it in the root model beside the other reader keys, in a build with a Markdown renderer (`canRenderMarkdown`). A query, the fuzzy picker and a rename editor take `m` as text. The default build binds nothing to `m` in the reader. Its list keeps its own `m`.
- **One set of rows per element.** `bodyForm` records what an element's own rows are: literal text that no mode changes, the escaped source of text the rendered mode shows as Markdown, rendered Markdown, or the escaped source of a rendering that failed. `layoutTranscript` reuses rows of the layout it starts from only where their form is what it wants (`bodyForm.serves`). The plain mode takes the escaped source as final, and a final rendered layout takes none. Rows of the other mode are dropped: an element never holds both, and every return to Markdown renders each document again.
- **Hidden rows.** A hidden element keeps the rows it had (`displayElement.kept`), copied out of the layout that painted them, and the layout that shows it again reuses them. A marker, a group header and a heading are made on every layout, as before. A width change starts from nothing, so kept rows go with the width. A run of prose that a newly shown call splits is no element of the new layout: its rows go, the fragments are literal, and hiding the call lays the document out again.
- **Changing the mode.** `m` lays nothing out on Update. The rows stay, the header says `laying out…` and the help line names the mode the reader asked for. The rows record the other mode, so the scheduler queues a reflow (`layoutStale`), whose result lands where the reader is by then. A result for a mode the reader has left again does not apply, and going back before it arrives drops the request.
- **Update keeps the mode.** A layout made on Update keeps the mode of the rows on screen, as it keeps their width (`filterOnUpdate`). A filter chosen while the other mode is pending applies on its key to the rows the frame has, also where it retires a reveal.
- **Search.** A plain find view has the same rows in both modes: its projections record none, and `m` during a committed search only sets the mode for the return. Rows of the other mode count as the reader's rows for copy and enter (`rowsFollowReader`). A search cleared after `m` returns to its normal rows at once, in the mode they have, and the other mode follows like any mode change (`clearFindTo`). Normal rows that a cleared search still waits for, after a filter or width change, are prepared again in the mode the reader chose meanwhile. Other pending search work goes on.
- **Details and returns.** A tool detail holds no prose. Its filter records no mode (`frameFilter`), so `m` gives it nothing to lay out and its help line shows no hint. A suspended frame catches up on return: its rows are reused as they are when nothing changed, laid out in the other mode when the reader switched it elsewhere, and laid out from nothing at another width.
- **Padding.** Rendered rows lose the spaces Glamour adds on the right (`unpadded`). A space is padding only where no style paints it: one under a background, an underline or a reversed style stays, with tabs and everything before the last cell that shows. A row whose style is open where it now ends is closed with a reset, and the rows of an element share one compact copy. This runs after `safeMarkdownOutput` accepted the complete output. A message whose source has a line ending in a space or tab keeps its padding (`endsLineInSpace`). Rows from `wrapBody` are not touched.
- **Release.** `refilter` points the search state at the rows it installs, so the layout before them is not kept (`find.view.normal`). A normal layout at a new width drops the plain rows a cleared search left behind and keeps the corpus. `loadSession` starts from nothing, also for the same session ID.
- **Cancellation.** A job cancelled while its renderer call was in progress does nothing with the output: `renderMarkdownBody` returns no rows and no failure, and the layout is discarded whole.
- **Hint.** The help line reads `m Markdown` or `m plain text` after the filter hints, in the tagged build and outside a tool detail.

**Carried notes, discharged on 2026-12-24.**

- **From Task 7.** The mode is no part of `elementKey`: an element has the rows of one mode, and their form says which. `TestToolsKeepProseIdentity` still holds. A mode change lands like any reflow, on the element and the reader's row within it, clamped (`TestAppRenderingMode`).
- **From Task 8.** Group headers are still made on every layout. `TestViewerRepeatedTogglesRenderNothing` cycles the tool modes and opens and closes a group: no renderer call and no worker job.
- **From Task 10.** Hiding commentary keeps its dimmed rows, so `p` renders nothing the second time, and `T` renders nothing: the same test counts both. The progress filter in the tagged build went from 2.06 ms at the median and 8.41 ms at most to 1.44 and 2.31 ms. A tool detail still depends on `hideTimes` alone, and its filter now records no mode either.
- **From Task 11.** The mode is in `layoutStale`, in `findRequest.wants` and in the check in `applyFindResult`, through the filter they compare. `layoutTranscript` reads it from that filter. A width change still reuses nothing. `findViewState.normal` follows `refilter`. One renderer per width is unchanged.

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these.

- **The padding guard is per message.** Glamour pads a code line like any other, so in its output a code line's own trailing spaces cannot be told from the padding: both are plain spaces without styling, and a one-space token can carry the color of a padding unit with it. The guard therefore reads the source and skips the whole message. A counts-only scan of the maintainer's archives found a line ending in whitespace in 80 of 17,306 Claude assistant texts (0.5%), 968 of 33,076 Codex assistant texts (2.9%), 244 of 4,521 Claude prompts and 9 of 168 Codex prompts (5.4% each). No content was copied. Both Codex reviews hold this against the [plan](implementation.md#12-reuse-layouts-when-switching-modes) at P2, and the Claude roles read it as the conservative choice. Smallest alternative: keep the padding only on rows whose text ends a whitespace-terminated source line. Not built: [Task 13](#task-13-pan-intact-code-and-tables) takes code away from Glamour, after which the guard is deleted. Remaining case: an inline code span that ends in a space at the end of a line loses that space in output without styling, where it is invisible.
- **Only the renderer's padding goes.** Rows from `wrapBody` are padded with plain spaces to the wrap width by lipgloss, since before this feature: tool output, diffs, system text, literal prose and every row of the plain mode. The plan names renderer-added padding. Recorded for [Task 21](#task-21-copy-displayed-selections).
- **A hidden element keeps every row it had,** not only rendered Markdown, until the width or the mode changes or the frame is released. The plan lets it. Cost: after `t` showed the tool activity once, hiding it frees nothing until the next width change.
- **One set of rows per element** means each switch back to Markdown renders every document again: 75–80 ms at the median on the 10,000-line workload, in the worker. Keeping both sets would make `m` instant and double the retained prose.
- **The hint** stands after the filter hints, also after `s`, and shows in every transcript frame of the tagged build. The mock-up puts it after `p` and has no `s`.
- **A cleared search returns at once in the mode its rows have** when only the mode differs. Waiting for the other mode first is what a filter or width change still does.
- **A rendering that failed is tried again** after a round trip through the plain mode: failed rows are the escaped source and are not kept apart there.

**Timings on 2026-12-24.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate (run `c688f9d0-06fe-4002-9cbf-7fe2a97ea3f1`). `TestReaderModeLatency` is new and runs in the tagged build. It presses `m` in the middle of each transcript and records the frame the key paints, which is held to the limit, and the completed layout, which is recorded without one, in both directions. Each sample checks that the rows stayed, that the frame says what is pending and that the completed rows are the wanted ones on the reader's element. It then scrolls under a held mode change and delivers the result. Base rows come from the starting revision under the same conditions (run `aa108cef-01fe-46f3-b09d-6903f5b59ed0`).

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Mode to plain, first frame, Claude, Glamour | 0.122 | 0.458 | 1.068 | 253642 |
| Mode to plain, completed, Claude, Glamour | 12.789 | 13.345 | 13.848 | 7424458 |
| Mode to Markdown, first frame, Claude, Glamour | 0.120 | 0.455 | 1.199 | 261102 |
| Mode to Markdown, completed, Claude, Glamour | 80.352 | 81.848 | 85.179 | 48354176 |
| Held mode change, scroll, Claude, Glamour | 0.112 | 0.298 | 0.537 | 224368 |
| Mode to plain, first frame, Codex, Glamour | 0.162 | 0.340 | 1.087 | 254778 |
| Mode to plain, completed, Codex, Glamour | 12.363 | 12.888 | 13.150 | 7376370 |
| Mode to Markdown, first frame, Codex, Glamour | 0.122 | 0.371 | 0.908 | 261380 |
| Mode to Markdown, completed, Codex, Glamour | 75.164 | 77.074 | 82.429 | 43474749 |
| Held mode change, scroll, Codex, Glamour | 0.140 | 0.261 | 0.361 | 224780 |
| Progress filter, Codex, Glamour, base | 2.057 | 6.764 | 8.408 | 2637506 |
| Progress filter, Codex, Glamour | 1.442 | 1.956 | 2.306 | 922288 |
| Progress filter, Codex, FTS5 | 1.456 | 1.886 | 2.037 | 1159039 |
| Tools cycle, Claude, Glamour, base | 1.856 | 2.548 | 2.630 | 1160084 |
| Tools cycle, Claude, Glamour | 1.795 | 2.380 | 2.529 | 1164719 |
| Tools cycle, Claude, FTS5 | 1.808 | 2.448 | 2.788 | 1293405 |
| Open, first frame, Claude, Glamour | 17.835 | 18.453 | 19.269 | 11083569 |
| Open, completed, Claude, Glamour, base | 96.100 | 97.516 | 102.219 | 58446808 |
| Open, completed, Claude, Glamour | 97.736 | 99.175 | 101.793 | 59103319 |
| Resize, completed, Claude, Glamour, base | 79.316 | 80.085 | 85.499 | 47525465 |
| Resize, completed, Claude, Glamour | 81.356 | 83.155 | 88.073 | 48161330 |
| Resize, completed, Claude, FTS5 | 12.721 | 13.184 | 14.664 | 7482939 |

A first show of progress after a first hide took 1.46 ms in the tagged build, against 4.78 ms at the base: the notes are no longer rendered again. Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit: 37.841 ms (Glamour) and 30.515 ms (FTS5). The plain layout has 7,900 rows for the Claude fixture and the rendered one 5,300, so the reader's row is restored within its element.

`BenchmarkReaderMarkdownLayout`, row bytes per source byte, same host, `-benchtime=3x` on the candidate and `1x` at the base for the existing cases. A test run has no terminal, so the renderer styles nothing there: the new `list_dark` case renders the list with the dark theme, and its base figure comes from the starting revision with the candidate's benchmark file (run `17694fe5-8d24-4cba-8f81-b2fd8c97eb87`).

| Workload | Width | Base | Candidate |
| --- | ---: | ---: | ---: |
| Lists | 99 | 2.440 | 1.075 |
| Lists | 79 | 1.948 | 1.075 |
| Lists, dark theme | 99 | 26.98 | 3.588 |
| Lists, dark theme | 79 | 19.10 | 3.588 |
| Tables | 99 | 16.89 | 8.581 |
| Tables | 79 | 13.41 | 6.842 |
| Many short fences | 99 | 5.115 | 0.799 |
| Many short fences | 79 | 4.062 | 0.799 |

A table keeps the padding between its columns, which aligns them. The dark-theme list took 643 ms per layout against 604 ms at the base, in the worker: trimming reads every sequence of the padded output once and allocates nothing per sequence (5,751,224 allocations against 5,750,653).

`TestReaderRetainedHeap` is new and opt-in. It reads the heap the open reader retains after rounds of the three tool modes, `p`, `T`, both rendering modes and two widths, each round ending where it began. Bytes after a collection, with every command retired:

| Workload and build | Opened | After 2 rounds | After 10 rounds |
| --- | ---: | ---: | ---: |
| Claude, Glamour | 3840272 | −56 | −105416 |
| Codex, Glamour | 3693792 | −4304 | −109728 |
| Claude, FTS5 | 2940072 | −11240 | −116608 |
| Codex, FTS5 | 2857592 | −3664 | −105120 |

**Verification on 2026-12-24.** Same host and settings, captured execution, on the final candidate (tracked patch of `internal/` `1e7c12c8`, new files `1c7ad5e7`, run `c688f9d0-06fe-4002-9cbf-7fe2a97ea3f1`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. The whole TUI package passed `go test -race -count=1 -tags fts5,glamour`, and `go test -race -count=1 -tags fts5 -run 'Layout|Unpadded|RenderingMode|Nested|Replaced|FilterReleases|ResizeDrops|Reflow|Conceal|RestoredFrame|FirstMeasured|JumpResolves|Viewer|AppFind|Reader|Progress|Refiltered'` passed. The same commands passed on the reviewed candidate before the corrections (run `46bda539-e098-4150-8ae9-62a7e8f9f99c`). `./internal/vault` is not changed by this task and ran without the race detector only. The full repository suite, `cmd/capy`, macOS and a real terminal were not run: the styled padding and its removal were seen only through a dark-theme renderer in tests. No archive, index, export or MCP path changed.

What the new tests hold, by subtask 12.3:

- **Layout calls.** `TestViewerRepeatedTogglesRenderNothing`, `TestViewerSplitProseIsRenderedAgainWhenJoined`, `TestAppRenderingMode` and `TestAppRenderingModeAcrossChildReturn` count the texts the renderer is given, in the tagged build. `TestLayoutKeepsHiddenRows`, `TestLayoutDropsRowsOfReplacedProse` and `TestLayoutPlainMode` check in both builds that reused rows are the same strings in memory and that replaced ones are not.
- **Anchor.** `TestAppRenderingMode`, `TestAppClearAfterModeFollowsReader` and the held result of `TestReaderModeLatency`.
- **Release.** `TestAppNestedReturnReleasesLayouts` visits a child session and a detail inside it three times and checks by weak references that the garbage collector frees their rows, the rows a hidden element kept among them. `TestViewerFilterReleasesReplacedRows` and `TestViewerResizeDropsSearchRows` check what the search state holds on to.
- **Replaced source.** `TestAppReplacedSourceKeepsNothing` opens a session, replaces its content under the same ID and opens it again: the rows and the search are those of the new content, and the earlier layout is freed.

Faults were injected one at a time into the changed production lines, in a copy of the tree. Of 41 in the reviewed candidate, 39 made a test fail in the tagged build and one more in the default build, the only build it changes (run `4b4d6e9a-658b-4634-86a7-741ea2dfc088`, with one fault rerun in a compiling form). The survivor drops the resets from the size a buffer is grown to, which changes no row. Of 17 more in the corrections, all made a test fail (run `87fc89b5-3dd7-4b2c-9fe6-545bbace3a02`, one rerun likewise).

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task edits that file and not that literal.

**Reviews on 2026-12-24.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of one candidate (patch file `d6ff43b1`: nine production files and seven test files, of which two are new). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. The security reviewers were dispatched while the Claude behavior role was still reading its copies. Corrections were written in a scratch worktree meanwhile and applied after the last report.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, three P3 | REQUEST_CHANGES, two P2 and one inherited P2 | 1–6 below |
| Behavior | APPROVE, three notes | REQUEST_CHANGES, two P2 and one inherited P3 | 1, 3, 4 and 7 below |
| Security and privacy | APPROVE, one assumption left open | REQUEST_CHANGES, one inherited P3 | 8 and 9 below |

1. **One line ending in whitespace keeps the padding of its whole message (Codex quality and behavior, P2 each).** Traced as described. Not changed: see the first decision above and [Task 13](#task-13-pan-intact-code-and-tables). The two Codex conversations share a provider, so the finding is not corroborated. Both Claude roles noted it as deliberate.
2. **A cancelled job went on to check and trim the renderer's output (Codex quality, P2).** Fixed: `renderMarkdownBody` returns as soon as its context has ended. The reviewer also asked for checks inside the trimming of one message. Not added: that pass is linear in one message's output, and on the dark-theme list it added 40 ms to a layout whose renderer calls took 600 ms.
3. **Plain rows of an earlier width stayed with a cleared search (Codex quality P2, Codex behavior P3, inherited).** Fixed in the worker's normal layout at a new width.
4. **`m` in a tool detail started a job that changed nothing and showed `laying out…` (Claude quality P3, Claude behavior note).** Fixed by `frameFilter`.
5. **`sgrState` allocated for every sequence, and no styled layout was timed (Claude quality, P3).** Fixed: the parameters are walked in place and `TestUnpaddedRows` holds the scan to no allocation. The `list_dark` benchmark case above times a styled layout.
6. **A mode change reissued every pending search (Claude quality, P3).** Fixed: only normal rows that a cleared search or a return waits for.
7. **A search cleared after `m` waited for the other mode and then landed on its occurrence, undoing a `G` pressed meanwhile (Codex behavior, P2).** The fixed anchor of a waiting clear is inherited and recorded under [Task 11](#task-11-reflow-without-blocking-navigation) and [Task 15](#task-15-jump-by-turn-and-edit). The mode was a new way into it. Fixed for the mode: such a clear no longer waits. `TestAppClearAfterModeFollowsReader` holds the worker in both directions, with and without the `G`.
8. **Trimming judges each row alone, which is wrong if the renderer carries a style across a line break (Claude security, unverified assumption).** Checked: `TestMarkdownRowsDropRendererPadding` now renders bold, link and inline code spans that wrap, and lines that fill the width, with the dark theme, and requires every rendered row to end its styles.
9. **Plain find escapes with its own code (Codex security, inherited P3).** No new exposure from this task. Already an [open decision](#open-decisions) under Task 24. Not changed.

Both Codex reviews of quality and behavior asked for retained heap in bytes, and the Claude roles listed it as a prerequisite: `TestReaderRetainedHeap` above. No review was repeated. Each correction is the one its reviewer proposed or a narrower one, and each has a test that fails without it. Finding 7 took another way than the reviewer proposed and is held by its own held-worker test. Nothing qualified for indexing as a systemic P0 or P1 finding. One test pattern was indexed: `kk:test-patterns:capy:vault-tui-layout-release-weak-pointers`.

**Declined or deferred, 2026-12-24.**

- **The whole-message padding guard.** Finding 1. Owner: whoever implements Task 13. Next action and check are recorded there.
- **Periodic cancellation inside the trimming of one message.** Finding 2. Not added.
- **A clear that waits for a filter or width change keeps its anchor.** Inherited, Task 15.
- **Find rows escape with their own code.** Inherited, Task 24.

**Known limits and follow-up, 2026-12-24.** Follow-up for later tasks is recorded in those tasks: [Task 13](#task-13-pan-intact-code-and-tables), [Task 14](#task-14-style-the-conversation), [Task 16](#task-16-browse-prompts-and-help), [Task 17](#task-17-ship-markdown-by-default), [Task 18](#task-18-verify-the-keyboard-reader) and [Task 21](#task-21-copy-displayed-selections).

- **Not measured.** Multi-megabyte prose, the large fence opened and resized through the root, and retained heap after nested returns in bytes: release there is checked by weak references. Owner: whoever implements Task 18. Verified by the recorded heap after workers retire.
- **Not seen on a screen.** The mode switch, the hint and rows without padding were checked through `View` and a dark-theme renderer only. Owner: whoever implements Task 18. Verified by its real-terminal observations.

## Task 13. Pan intact code and tables

- **Status:** done
- **Depends on:** Task 12
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Pan intact code and tables](implementation.md#13-pan-intact-code-and-tables)

- [x] 13.1 Prove whole-document handling of a nested fence and a later reference definition using the [wide content policy](implementation.md#wide-content-policy). Verify escaped fallback on an unsupported structure.
- [x] 13.2 Keep code unwrapped and bypass expensive large blocks. Measure table columns before formatting and test styled row safety on both paths.
- [x] 13.3 Pan visible regions independently in `viewer.go`. Verify cell boundaries, reset, two overflow widths on a short page and a clamped bottom page.
- [x] 13.4 Add 5,000-line fence coverage beside 10,000 lines in `reader_markdown_bench_test.go`. Check that the benchmark consumes prepared rows and verify bypass on a real open and resize.

### Carried from earlier tasks

- **From Task 10, 2026-12-23.** A dimmed row starts with the faint sequence, repeats it after each reset and ends in a reset (`Styles.subdued`). Clipping a wide region of commentary between graphemes must keep those balanced. The Claude security reviewer of Task 10 named this. Owner: whoever implements Task 13. Verified by panning a wide table inside a commentary message with styling forced (`testFaint`).
- **From Task 11, 2026-12-24.** A layout is replaced in `withLayout`, on Update: by a filter (`refilter`), by a reflow or search result (`applyFindResult`) and by a restored frame. Pan offsets must be invalidated there. While a reflow runs the window paints rows of the earlier width, clipped by `fitRow`, and a draft holds escaped source where a fence or table will be: decide whether `h` and `l` act on such rows or wait for the final ones. `windowRows` decides which rows a window paints, which is not always the rows from its offset on (`concealed`). Owner: whoever implements Task 13. Verified by panning under a held worker.
- **From Task 12, 2026-12-24.** Rendered rows are no longer padded to the wrap width (`unpadded`), so a row's width is that of its text. The padding stays on every row of a message whose source has a line that ends in a space or tab (`endsLineInSpace` in `renderMarkdownBody`), because Glamour pads a code line like any other and its output cannot tell the line's own trailing spaces from the padding. That is 0.5% of the Claude assistant texts, 2.9% of the Codex assistant texts and 5.4% of the prompts in the maintainer's archives. Once fenced and indented code bypass Glamour, no trailing space of its output is the source's: delete `endsLineInSpace` and trim always. Both Codex reviews of Task 12 held the whole-message guard against the plan at P2. A hidden element keeps its rows (`displayElement.kept`) and the layout that shows it again reuses them: the identity and extent of a wide region must be derivable from kept rows, or be kept with them. A mode change replaces the layout through the worker like a width change, and the plain mode shows the escaped source, wrapped: it has no wide region. Owner: whoever implements Task 13. Verified by a message with both a trailing-space code line and padded prose, by its retained row bytes, and by panning after `p` hides and shows a note with a wide table.

### Execution context

2026-12-24 · Started at `b0a92be75948742282d39e3093f17e74fa3932e2` with Tasks 1–12 complete and no staged, unstaged or untracked changes. The tagged build gave every user and assistant message to Glamour whole. At 40 columns a spaced code line came back as three rows and a five-column table lost header text. `h`, `l` and `0` were bound in the raw view only. `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` passed on that revision (run `8197e17d-ac4a-4c0f-8874-cbd83e5d8ac5`), and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed in a detached worktree of it, which also recorded the Markdown benchmark and the latency checks compared below (run `1691c712-fa1c-42fc-9e05-cb25b149ef62`). The first run's tagged half compiled against edits already in progress and failed to build: it is no baseline.

**Two sessions.** One session implemented the task, had its first candidate reviewed, reworked it and verified the result (2026-12-24). It ended there and left a local handoff. The maintainer committed that candidate as `5b674ee1607618d8af983e288fbfc46a460bd1bd` ("WIP task 13 commit"). A second session (2026-12-25) took over from the handoff: it recomputed the candidate's fingerprint (`92d7127674df`, as the handoff defines it), read the verification run back while it was still retained, ran the three reviews on that commit, applied the corrections below and verified them. What this record says of 2026-12-24 beyond those runs and the source is the first session's account. This task's commit replaces the WIP commit.

**Observed on 2026-12-24.** A counts-only scan of the maintainer's local archives, by line patterns, read 21,832 Claude and 33,084 Codex assistant texts. A code block or a table stands in 1,108 and 1,390 of them: a top-level fence in 489 and 245, a table in 663 and 1,178, a fence inside a list or a quote in 13 and none, and no fence above 1,024 lines. No content was copied. Probes of the pinned libraries, outside the repository:

- Glamour v0.9.1 wraps a whole document at one width with `ansi.Wordwrap(…, " ,.;-+|")`, code lines included, and draws a table with `table.New().Width(width).Wrap(true)`: at 40 columns "Column one" became "Column on". Its table breaks a cell at a tab at every width.
- Glamour highlights a code block only where its style has a theme for it (`ansi/codeblock.go`). A test run has no terminal and gets the style without one, so the benchmark at the base never lexed a line.
- goldmark v1.7.13 records no position on a node. A fenced block records its content lines and its info string, and a reference definition only its label, destination and title as written. Where a paragraph held nothing but definitions the parser leaves an empty text block. A table cell records its trimmed source, also an empty one written with a space, but one written as nothing (`||`) and one the parser filled in record no line. Every row has one cell for each column of the delimiter row: a longer row is cut and a shorter one filled (`extension/table.go`, read again on 2026-12-25). Every line of code is given a final newline, also in a fence the document ends in (`ForceNewline`).
- x/ansi v0.11.6 keeps a wide grapheme that lies across the cut in `TruncateLeft`, so the reader cuts rows itself.

With the production change in place, existing tests of the tagged build failed. Each asserted what this task changes, and none was relaxed:

- `TestViewerSplitProseIsRenderedAgainWhenJoined` counted one renderer call for a document with a fence. It now expects the prose before the fence and the prose after it, and one call of the highlighter for the fence.
- `TestMarkdownRowsDropRendererPadding` compared a message with a table and a fence against the renderer's rows for the whole message, and ended on a source with a trailing-space code line keeping every row padded. The table left the body, since the reader draws it. The fence has a case of its own, which holds the opposite: the prose is trimmed and the code line keeps its two spaces. Its assertion that a tab of the source stays in a code row now reads four spaces.
- `TestReaderJoinedProse_GlamourRendersOneDocument` failed on a defect of the first candidate, not on its own expectation: the empty text block above made every document with a definition fall back to source.
- `TestReaderScrollLatency` compared a painted row with the row's bytes. A table's row now holds its blanks as lengths, so the check reads the row as a window draws it.

The `endsLineInSpace` cases of `TestUnpaddedRows` went with the function.

**Observed on 2026-12-25.** A second counts-only scan, of tables alone, read each distinct assistant text once: 21,340 Claude and 30,175 Codex texts hold 754 and 1,347 tables. Of those 2,101 tables:

| What a cell holds, or the table is | Claude | Codex |
| --- | ---: | ---: |
| A code span | 615 | 948 |
| Strong emphasis | 355 | 415 |
| Emphasis | 66 | 27 |
| An inline link | 14 | 172 |
| A reference link, or a row ending in an escaped pipe | 0 | 0 |
| No wider than 99 cells as source | 128 | 239 |
| Inside a list, a quote or an indent | 13 | 5 |
| Largest table | 9 columns, 30 rows, 180 cells | 9 columns, 90 rows, 378 cells |

No content was copied. Probes on the candidate, with the whole document given to the renderer as the base gave it:

- Under Glamour's "dark" style a cell `**Regression** tests` is shown as `Regression tests`, `` `124` passed `` as `124 passed` and `[docs](https://example.com/d)` as `docs https://example.com/d`. Its style without a terminal keeps the emphasis marks, in prose too. A cell `[manual][ref]` shows the destination of `ref`.
- A row `x | tail\|` written without outer pipes loses its last pipe in the parser, which drops a closing pipe before it looks whether it is escaped. Glamour shows `tail\` as well.
- The Go lexer reads `1` and a combining mark after it as two tokens of different types.
- A table of N delimiter columns and N one-cell rows costs the parser alone 10 MiB at 256 × 256 (1 KB of source) and 160 MiB at 1,024 × 1,024 (4.1 KB). The reviewed candidate added a tenth to that, and the renderer given the whole document took 52 MiB and 140 ms at 256 × 256, against 11 MiB and 7 ms.
- Highlighting 64 KiB of `!` in a Go fence allocated 324 MiB in all through `chroma.Coalesce` and 52 MiB from the lexer's own tokens. 1,024 lines of ordinary Go took 27 MiB and 75 ms either way. Glamour highlights through the same coalescer (`quick.Highlight`).

The final candidate works as follows.

- **Structure first.** `planMarkdown` (`markdown_blocks.go`, tagged build) parses the escaped message with goldmark and the options of the pinned renderer, when the text can hold a code block or a table at all (`mayHoldBlocks`: a fence, four spaces, a tab, a pipe, or a colon beside a dash). A message with no such block is rendered whole, as before.
- **Kept apart.** Every top-level code block, fenced or indented, and every top-level table is a piece of its own. The runs of other blocks between them go to the renderer one by one (`partition`, `rows`), a blank row between two pieces. A run that holds a `[` is given the document's reference definitions first, written out again from what the parser kept, in a stable order, and read back before use (`referenceDefinitions`). Where the copies would add up to more than 1 MiB the document is not cut (`maxDefinitionCopies`).
- **Code** (`codeRows`, `highlightedRows`). One row for each line, never wrapped, with the renderer's four-cell margin and a tab as four cells (`tabCells`). A block of at most 64 KiB and 1,024 lines is highlighted by the reader with chroma, token by token, in `Styles.CodeComment`, `CodeKeyword`, `CodeString` and `CodeNumber`, the lines of a diff in `DiffAdd` and `DiffDel`, everything else in the body style. The tokens are the lexer's own, not joined first. They must add up to the source, or the block is shown as plain lines. Styles that tell no token apart, as in a terminal without colors, lex nothing. A larger block is shown as its escaped lines in the body style. Lexing is serialized (`lexMu`). `lexCode` is the seam tests observe.
- **Tables** (`tableRows`). Drawn by the reader from the escaped source of the cells, at every width: aligned as declared, the header bold, a rule of `─` under each column in the status style, two cells between columns and the document's margin of two. The table is read twice, for the widths and for the rows. A row holds the blanks between two cells as their length between two tabs (`gap`, `pan.go`), and the blanks are made only where a window paints them. The last cell of a row written without a closing pipe keeps an escaped pipe it ends in (`cellSource`).
- **Source for what cannot be cut.** A code block or a table inside a list, a quote or another container, a block whose lines the parser does not record (an empty fence without an info string, a table with no text at all) and a document over the definition budget: the whole message is shown as its escaped source, wrapped, with its code and table lines one row each (`literalRows`). No renderer call, and no failure.
- **Safety.** The reader's rows of code and tables pass `safeMarkdownOutput` row by row before they are kept (`safeRows`). A row that fails shows its message as escaped source and counts as a renderer failure. The numeric-reference check still runs before anything is parsed.
- **Cancellation.** A layout looks at its context before each piece, every 256 rows of a block or a table, every 256 tokens of highlighted code and once the highlighter is free (`layoutCheckRows`). A cancelled layout keeps nothing.
- **Regions.** Every code block and every table is a region, whatever its width, and so is each run of code or table lines in a message shown as source: `renderedTranscript.wide` and `displayElement.wide` hold `wideSpan{first, limit, width, gaps}`, carried with reused and kept rows. Whether a region pans is decided against the window as it is when it is painted (`maxPan`).
- **Panning** (`pan.go`, `viewer.go`). `h` and `l` move every region the window paints by one cell, each held to its own extent, and `0` puts them back (`viewerModel.panned`). Offsets belong to a frame (`viewerTargetFrame.pan`), are replaced and never written in place, and are dropped where other rows are installed (`withLayout`). `paintWide` paints a region's rows through `panRow` and `cutCells`: by grapheme, in the style the row has at the window's left edge, a grapheme across an edge as blank cells, a style still open closed. A mark without a cell of its own goes where the cell before it goes, also where a change of style stands between the two. The cues `‹` and `›` take the first and the last cell of a window of at least four (`cueWindow`), and the bound gives the cue its cell, so the last cell of a region can always be reached. The help line reads `h/l pan · 0 reset` only where the window shows a region it cannot hold (`overflows`).
- **Removed.** `endsLineInSpace`, the padding guard of Task 12: rendered prose is always trimmed (`unpadded`), and no code reaches the renderer.
- **Dependencies.** `go.mod` lists `github.com/yuin/goldmark v1.7.13` and `github.com/alecthomas/chroma/v2 v2.14.0` as direct requirements, at the versions glamour already resolved. `go mod tidy -diff` reports no difference.

**Carried notes, discharged.**

- **From Task 10.** `TestViewerPansDimmedTable` pans a table inside a progress note through every offset with styling forced: every cell of every slice is dim, and no slice leaves a style open.
- **From Task 11.** Offsets are dropped in `withLayout`, which every installed layout passes. `h` and `l` act on the rows on screen, also rows of an earlier width while a reflow runs, within the window as it is now. A draft is wrapped source and has no region. `panned` and `overflows` read `windowRows`. `TestViewerPanFollowsItsRows` and `TestViewerPansBlockTheWindowOutgrows` hold the worker.
- **From Task 12.** `endsLineInSpace` is deleted. `TestMarkdownRowsDropRendererPadding` has a message with padded prose and a code line that ends in two spaces. Regions are kept with kept rows (`TestViewerKeptRowsKeepTheirRegions` hides and shows a note with a wide table and pans it). The plain mode and a search have no region. Row bytes per source byte of the table workload fell from 8.581 to 1.233.

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these.

1. **Table cells show their Markdown source at every width.** Moved to [Open decisions](#open-decisions) under Task 24 with the counts above. It is the most visible cost of this task.
2. **A code block or a table inside a list or a quote sends its whole message to source,** as the [plan](implementation.md#document-boundaries) allows. That was a fence in 13 of 21,832 Claude texts and none of 33,084 Codex texts, and 18 of 2,101 tables. An empty fence without an info string does the same.
3. **One cell for each key press,** as the plan says. Offsets go back to the first cell on every installed layout, also on a filter that reuses the rows.
4. **`h` and `l` act on the rows on screen** while a reflow runs.
5. **Every code block and table is a region, whether the width holds it or not.** A block that fitted its width pans as soon as the window is narrower. Came from the second review round.
6. **A cue from the first step,** also where only the margin left the window. No cue in a window narrower than four cells.
7. **Highlight colors are a first mapping onto the ANSI 16 colors** that follows no theme of the renderer. [Task 14](#task-14-style-the-conversation) owns the look. A highlighter that fails falls back to plain lines without a note.
8. **A document whose definitions would be copied more than 1 MiB in all is shown as source.**
9. **Lexing is serialized by a mutex,** as it was under the renderer's lock.

**Timings.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, temporary home, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View. Base rows are from the starting revision (run `1691c712-fa1c-42fc-9e05-cb25b149ef62`), the others from the corrected candidate (run `7a185143-eaf9-46c7-8523-f0134d1696fd`). `TestReaderPanLatency` is new. Its workload is `readerWideFixture`: 200 records, 1,799,100 bytes, SHA-256 `9051d89a281444049354ddb2fedbdf54498de9f176d32e31de724d6bfe357028`, 10,000 logical lines, 8,900 rows and 200 regions, a code block of 294 cells and a table of 138 in each of 100 turns. Each sample checks that no work was scheduled, that the window and the rows stayed, each region's own offset and slice, and the prose between them.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Pan right, wide workload, Glamour | 0.256 | 0.502 | 1.072 | 285299 |
| Pan left, wide workload, Glamour | 0.251 | 0.489 | 0.898 | 288851 |
| Pan reset, wide workload, Glamour | 0.221 | 0.577 | 0.999 | 1905143 |
| Open, first frame, Claude, Glamour, base | 18.018 | 18.554 | 22.918 | 11082144 |
| Open, first frame, Claude, Glamour | 17.924 | 18.500 | 20.098 | 11147433 |
| Open, completed, Claude, Glamour, base | 98.424 | 100.087 | 103.566 | 59131520 |
| Open, completed, Claude, Glamour | 100.062 | 101.472 | 104.261 | 62441990 |
| Open, completed, Codex, Glamour, base | 92.747 | 94.292 | 101.702 | 53461385 |
| Open, completed, Codex, Glamour | 95.268 | 97.649 | 110.109 | 57192619 |
| Resize, completed, Claude, Glamour, base | 81.740 | 82.860 | 92.700 | 48274225 |
| Resize, completed, Claude, Glamour | 84.215 | 86.085 | 88.565 | 51820947 |
| Resize, completed, Codex, Glamour, base | 76.157 | 87.391 | 101.489 | 43456933 |
| Resize, completed, Codex, Glamour | 78.866 | 80.633 | 83.623 | 47195068 |
| Mode to Markdown, completed, Claude, Glamour, base | 80.350 | 81.423 | 90.110 | 48392271 |
| Mode to Markdown, completed, Claude, Glamour | 83.067 | 84.804 | 87.280 | 51501064 |
| Mode to plain, completed, Claude, Glamour, base | 12.830 | 13.616 | 14.654 | 7426593 |
| Mode to plain, completed, Claude, Glamour | 12.978 | 13.618 | 14.158 | 7535504 |
| Held worker, scroll, Claude, Glamour, base | 0.126 | 0.322 | 0.489 | 228282 |
| Held worker, scroll, Claude, Glamour | 0.145 | 0.359 | 0.684 | 244566 |
| Held filter in a committed search, scroll, Claude, Glamour, base | 0.341 | 0.653 | 0.819 | 861460 |
| Held filter in a committed search, scroll, Claude, Glamour | 0.327 | 0.723 | 0.784 | 1000724 |
| Tools cycle, Claude, Glamour, base | 1.850 | 2.512 | 2.775 | 1164741 |
| Tools cycle, Claude, Glamour | 1.884 | 2.455 | 2.727 | 1290420 |
| Claude scroll, Glamour | 0.132 | 0.500 | 0.691 | 241521 |
| Claude focus, Glamour | 0.131 | 0.520 | 0.905 | 240644 |
| Open, completed, Claude, FTS5 | 17.645 | 18.664 | 19.715 | 11131793 |
| Resize, completed, Claude, FTS5 | 12.704 | 12.969 | 13.263 | 7558382 |

Every 100 ms check passed in both builds. The largest of the limited classes was an existing fuzzy edit: 29.991 ms (FTS5) and 32.927 ms (Glamour). The classes that paint a frame while rows wait allocate 7% to 16% more than at the base (244,566 against 228,282 bytes for a scroll under a held worker). Not profiled. The completed layouts run in the worker and have no limit: the structure of every message that can hold a block is read once more than at the base.

`BenchmarkReaderMarkdownLayout -benchtime=3x`, same host, width 99. The benchmark now fails where a layout leaves a draft or a failure, or has not one row for each line of code, so it reads the rows it times.

| Workload | Base ms | Base bytes allocated | Base row bytes per source byte | Candidate ms | Candidate bytes allocated | Candidate row bytes per source byte |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Lists | 150.5 | 72958085 | 1.075 | 148.3 | 72960864 | 1.075 |
| Lists, dark theme | 646.6 | 271088013 | 3.588 | 642.7 | 271086165 | 3.588 |
| Tables | 119.8 | 88907477 | 8.581 | 19.8 | 10016632 | 1.233 |
| 2,500 one-line fences | 21.2 | 24532709 | 0.799 | 16.7 | 3983357 | 0.799 |
| One fence of 10,000 lines | 611.9 | 4393821725 | 1.070 | 11.6 | 6928240 | 1.070 |
| One fence of 5,000 lines | — | — | — | 5.9 | 3316464 | 1.070 |
| Ten fences of 1,024 lines | — | — | — | 10.5 | 5492829 | 1.111 |
| Ten tables with a 64 KiB cell over 1,000 rows | — | — | — | 53.8 | 22333613 | 3.496 |

The fence of 5,000 lines allocates half of what the one of 10,000 does: the layout of a fence is linear in it. At width 79 the base's table workload took 107.1 ms and 6.842 row bytes per source byte, and the candidate's figures are those of width 99: code and tables no longer depend on the width.

A test run has no terminal, so neither side lexes in this benchmark. The first session measured highlighting in a one-off benchmark outside the repository, with forced ANSI styles and Glamour's "dark" style for the base: 2,500 one-line Go fences 504 ms whole through the renderer and 106 ms by the reader, ten 1,024-line Go fences 773 and 351 ms, 100 messages of prose and a small fence 47 and 24 ms. Not repeated.

**Verification on 2026-12-25.** Same host and settings, captured execution, on the corrected candidate (patch of `go.mod` and `internal/` against the start `56094fdfa5bc`, run `7a185143-eaf9-46c7-8523-f0134d1696fd`): `go test -count=1 -tags fts5 ./internal/vault ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for both tag sets and `git diff --check` was clean. The whole TUI package passed `go test -race -count=1 -tags fts5,glamour`, and `go test -race -count=1 -tags fts5 -run 'Pan|CutCells|Wide|Layout|Unpadded|RenderingMode|Nested|Replaced|FilterReleases|ResizeDrops|Reflow|Conceal|RestoredFrame|FirstMeasured|JumpResolves|Viewer|AppFind|Reader|Progress|Refiltered'` passed. The latency checks passed in both builds. Both binaries build: the default one has no symbol naming glamour or goldmark, and its one match for "chroma" is `go-colorful.maxChromaForLH`. The tagged one links all three. After that run one comment in `cutCells` was completed and two of the new tests were given named subtests. The suites, vet, both race runs and the linkage check were repeated on the committed tree (patch `32a888d2783f`, run `b22a3741-dd72-4db5-b276-7025b5cc6372`) and passed. The timings above are those of the run before it. The same commands passed on the reviewed candidate `5b674ee` on 2026-12-24 (run `d663cf69-626f-44c5-b6e5-be7f58b5df3a`). `./internal/vault` is not changed by this task and ran without the race detector only. The full repository suite, `cmd/capy` tests, macOS and a real terminal were not run: styled rows, cues and a panned highlighted block were seen only through `View`, forced styles and Glamour's "dark" style in tests. No archive, index, export or MCP path changed.

What the new tests hold, by subtask:

- **13.1.** `TestMarkdownBlocksAreKeptApart` (tagged build): a fence inside a longer fence, a reference defined after a table, the first definition of a label winning in every run, definitions alone, a fence never closed, indented code, a diagram, empty fences, and for the fallback a fence inside a list, a table inside a quote and tables beside nested code. Each case pins the documents the renderer is given and the regions. `TestReferenceDefinitionsReadBack`, `TestReferenceDefinitionsAreBounded`, `TestMarkdownPiecesAreOneBlankRowApart` and `TestMayHoldBlocksCoversEveryBlock` hold the parts.
- **13.2.** `TestCodeBlocksKeepTheirLines` (a spaced and a punctuated line at 40 columns, tabs, trailing spaces, tokens over two lines, a diff, an unclosed fence under styling), `TestLargeCodeBlocksAreNotHighlighted` (at and one above 1,024 lines and 64 KiB, one long line, an indented block, a block inside a list), `TestCodeHighlightingFallsBack`, `TestHighlightingCopiesNoTokenAgain`, `TestTablesKeepEveryCell` (the five-column table at 40 and 120 columns, empty cells, escaped pipes also at the end of a row, alignment, cells counted in cells, a header without text, hostile cells under styling) and `TestTableRowsHoldNoPadding` (a 256 KiB cell over 2,000 rows, and 256,000 cells of which 1,001 have text). Row safety on both paths: `TestBlockRowsAreCheckedLikeRendererOutput` sends a style that writes more than SGR through a table and a highlighted line, and `TestCodeRowsEscapeControlSequences` sends hostile text through highlighted code, code above the limits and code in a message shown as source, at every offset, and numeric references through a definition and a fence.
- **13.3.** `TestCutCells` and `TestPanRowReachesEveryCell` (both builds): every offset of four rows in four windows shows another slice, every cell and every grapheme is shown whole at some offset, no cell hides under a cue, and a slice of an 8 MiB row copies less than 1 MiB. `TestViewerPansVisibleRegions` (both builds) and `TestViewerPansCodeAndTables` (tagged): two regions of different widths around prose, on a page that does not scroll and on a clamped last page, to both ends, with `0` and with the prose unchanged. `TestViewerPanFollowsItsRows`, `TestViewerPansBlockTheWindowOutgrows`, `TestViewerFramesKeepTheirOffsets`, `TestViewerPansDimmedTable`, `TestViewerKeptRowsKeepTheirRegions` and `TestPannedCodeKeepsGraphemesWhole` hold the transitions. `TestViewerWithoutWideRowsDoesNotPan` holds the default build, which lays out no region.
- **13.4.** `BenchmarkReaderMarkdownLayout` has the 5,000-line fence beside the 10,000-line one, ten fences at the line limit and a wide table. `TestAppLargeFenceBypassesRenderer` opens a 5,000-line fence through the root model at 100×30, pans to the end of its long line, resizes the same viewer to 80×30 and lets one more resize overtake another: the fence reaches neither the renderer nor the highlighter, the reader stays on its line and the overtaken job lays out nothing. `TestMarkdownPiecesStopWhenCancelled`, `TestLongBlocksCheckTheirContext` and `TestHighlightingStartsNoBlockWhenCancelled` hold cancellation.

Faults were injected one at a time into the changed production code, in a copy of the tree, against the tagged suite. The first session's pass over its first candidate had 175 faults, 21 survivors and 9 that did not compile. That led to stronger tests and to the removal of guards that no input reaches. Its pass over the reworked candidate had 172 faults, all compiling, and 165 made a test fail. Of the seven survivors one is killed by an assertion added since and one changes nothing a caller can see. Five are left:

- The early exit of `cutCells` right of the window saves work and changes no slice.
- The look at the context in `markdownRows` saves work after a cancellation, which the caller reads again.
- The `start < at` guard in `partition`: no input was found whose block extents overlap.
- The two comparisons of a read-back definition's destination and title: no reference was found that reads back under its label with another value.

Of twelve more faults in the corrections of 2026-12-25, all made a test fail (run `62957767-c3aa-4226-8a01-5fbe4450c577`). An earlier pass of the twelve left one survivor, a pipe taken into every cell it follows, which a row of cells without spaces now kills.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task does not edit that file.

**Disk and scratch on 2026-12-24 and 25.** The volume that holds the home directory filled to zero bytes during the first session, from downloads unrelated to this work. That session moved its build cache and a working copy under `/tmp` and made several runs outside capture. No file or cache of the maintainer was deleted. `/tmp` did not survive to the second session, which lost the scratch worktree of the base, the review bundle and the fault lists. Nothing of the candidate lived only there. The second session rebuilt its bundle under `/tmp/t13b`, pruned the worktree records whose directories were gone and removed its own scratch worktree when it was done.

**Reviews, first round, 2026-12-24.** On the first candidate, which is superseded. An isolated code review ran a Claude role and a Codex conversation through clink. PAL had no API provider, Claude was excluded as the authoring provider, agy was unavailable and Gemini is retired. The first Codex attempt failed before reading anything ("Not inside a trusted directory": its working directory was no git repository) and was sent once more with the project root as working directory.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, one P2 and five P3 | REQUEST_CHANGES, two P1 and four P2 | Below |

- Codex P1: a wide table held the padding of every row, and every run of prose was given every reference definition. Both products of two sizes of the input. Fixed by the gaps, by giving definitions only to a run that holds a `[`, and by the budget.
- Codex P2 and Claude P2: a bounded block still went through the renderer's accumulation. Fixed by the reader's own highlighting.
- Codex P2: no look at the context in the new long loops, cues that could take a window of one to three cells, and tables that fit left to the renderer instead of the row builders. Fixed by `layoutCheckRows`, by `cueWindow` and by drawing every table.
- Claude P3: `cutCells` copied every sequence left of the window, definitions were prepended to every run, a table with an empty header could not be placed, the tab width stood in several literals, and no test pinned offsets across a frame's return. All fixed.

The rework was material, so the second round reviewed the result from the start. Behavior and security did not run on the first candidate.

**Reviews, second round, 2026-12-25.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of the committed candidate `5b674ee` (patch `17a65bd20d0d`: nine production files, of which `markdown_blocks.go` and `pan.go` are new, `go.mod` and eight test files), one review after another. Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, agy was unavailable and Gemini is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. The go profile has checklists for the code review only. Corrections started once all six had been dispatched, while the security role was still reading its copies.

| Review | Claude role | Codex | Findings |
| --- | --- | --- | --- |
| Code quality | COMMENT, three P3 after one was withdrawn | REQUEST_CHANGES, four P2 | 1–4, 9–11 below |
| Behavior | COMMENT, one P2 for a ruling | REQUEST_CHANGES, five P2 | 1, 2, 5–7 below |
| Security and privacy | COMMENT, one P3 | REQUEST_CHANGES: first one P1 and two P2, then for finding 5 alone | 3, 5, 6, 8 below |

1. **A mark parted from its base (Codex quality and behavior, P2).** The highlighter writes a digit and a combining mark after it in two styles, and `cutCells` read graphemes only inside text between two sequences. A window that started after the digit showed the mark on the cue. Against "clip between graphemes" of the [plan](implementation.md#13-pan-intact-code-and-tables). Reproduced by the implementing agent with the Go lexer. Fixed in `cutCells`: a mark goes where the cell before it goes. `TestPannedCodeKeepsGraphemesWhole` and five cases of `TestCutCells` fail without it.
2. **A block that fitted, in a narrower window (Codex quality and behavior, P2).** A code block no wider than the width it was laid out for was no region, so in a narrower window it was clipped without a cue and out of reach until the reflow delivered, or for as long as the rows stayed after a reflow that failed. Fixed: every block is a region and `maxPan` decides against the live window, as it did for tables. `TestViewerPansBlockTheWindowOutgrows` holds the worker.
3. **A second set of a table's cells (Codex quality P2, Codex security P2 after its follow-up).** `tableRows` kept a slice of strings for every row, one for each declared column, between measuring and drawing. Codex first held it against "do not allocate a rectangular padded matrix" and withdrew that reading: the slices held no padding. Fixed all the same, by reading the table twice. `TestTableRowsHoldNoPadding` bounds the allocation.
4. **A layout overtaken while it waited for a lock (Codex quality, P2).** It went on to lex its block, and a parse could start likewise. Fixed for the highlighter, which can hold its lock for a 64 KiB block: one look once it is free and one every 256 tokens. Not changed for the parser, see below.
5. **An escaped pipe at the end of a row (Codex behavior and security, P2).** Inherited from the parser and shown the same way by the renderer at the base, but against "preserve empty cells and escaped delimiters" of the [plan](implementation.md#code-and-tables). Codex security kept its verdict for this alone. Fixed in `cellSource`.
6. **Joined tokens (Codex behavior and security, P2).** `chroma.Coalesce` copies a run of short tokens again for each of them: 324 MiB in all for 64 KiB of `!`. The renderer at the base used the same coalescer on blocks of any size. Fixed: the lexer's own tokens are read, and the rows already join what is written alike. `TestHighlightingCopiesNoTokenAgain` bounds the allocation.
7. **Table cells as source (Claude behavior P2 for a ruling, Codex behavior P2 for one consequence).** The Claude role holds the source of `**bold**` and code spans in a table that fits against the design's rendered elements and asks for a ruling before Task 17. Codex found that a reference link in a cell shows neither its destination nor its definition, where the renderer showed the destination. No such cell was found in 2,101 tables. Not changed: [Open decisions](#open-decisions).
8. **Sparse tables (Codex security, P1, then inherited).** The parser makes a cell for every declared column of every row: 160 MiB for 4.1 KB of source. Codex first rated the candidate's share a P1 regression and, given the renderer's source and the measurements above, withdrew that: the base took five times the memory at the size both were measured at. The candidate's own share went with finding 3. The parser's cost stays: [Open decisions](#open-decisions). Indexed as `kk:review-findings:vault-tui-reading-experience:goldmark-sparse-table-amplification`.
9. **No hostile text through code (Claude security, P3).** The escaping holds by construction, and only a table cell was tested with hostile text. Added `TestCodeRowsEscapeControlSequences`.
10. **The last line of an unclosed fence (Claude quality, P3, withdrawn by the reviewer).** `highlightedRows` drops a last line without a newline. The parser's source shows that no such code reaches it. A styled unclosed fence is now a case of `TestCodeBlocksKeepTheirLines`, for the day the parser changes.
11. **Declined (Claude quality, P3).** Below.

No review was repeated. Findings 1, 5 and 6 came from Codex in two reviews and count as one provider. No finding is corroborated by a Claude role and Codex together. Each correction is the one its reviewer proposed or a narrower one, each has a test that fails without it, and the twelve faults above cover them. Finding 2 changes which blocks are regions and not how a region is painted: the tests of every region case were changed with it and pass. One more systemic pattern from the first round was indexed as `kk:review-findings:vault-tui-reading-experience:layout-products-over-untrusted-markdown`.

**Evidence requests.** The Claude quality role asked for the parser's code and table sources and the lexer's, received them and withdrew finding 10. Codex quality asked for the table parser and the Go lexer, received them, withdrew the hard-requirement reading of finding 3 and raised its confidence in finding 1. Codex security asked for the renderer's table and code paths, received them with the measurements, and changed the attribution of all three of its findings to inherited. Its request for `Model.requestCopy` was not supplied: no file of this task touches copying. The behavior reviewers' requests for the renderer's table output, lipgloss tab conversion and x/ansi widths were not supplied. The probes above answer the first, and neither verdict depended on the others.

**Declined or deferred, 2026-12-25.**

- **A look at the context once the parser's lock is free (Codex quality, part of finding 4).** A layout that was overtaken while it waited parses one message more, which is the grain the [plan](implementation.md#11-reflow-without-blocking-navigation) cancels at. Not added.
- **Tabs on two paths rely on the body style (Claude quality, P3).** The plain lines of a block and the lines of a message shown as source get their tabs as four cells from lipgloss, where highlighted code and cells replace them. The same four cells today. Recorded under [Task 14](#task-14-style-the-conversation), which may change that style.
- **The window's rows are worked out twice for a frame (Claude quality and behavior, P3).** Once to paint and once for the help line. Measured instead of changed: a pan took 0.25 ms at the median, and the scroll and focus classes did not move.
- **One file for the block structure, the highlighting and the tables (Claude quality, P3).** Not split. Recorded under Task 14, which reworks the highlighting part.
- **Offsets are dropped when a pending reflow lands,** also where it lands on rows of the same width (Claude quality and behavior, noted as a product decision). Decision 3 above.

**Known limits and follow-up, 2026-12-25.** Follow-up for later tasks is recorded in those tasks: [Task 14](#task-14-style-the-conversation), [Task 16](#task-16-browse-prompts-and-help), [Task 17](#task-17-ship-markdown-by-default), [Task 18](#task-18-verify-the-keyboard-reader), [Task 20](#task-20-activate-mouse-targets), [Task 21](#task-21-copy-displayed-selections) and [Open decisions](#open-decisions) under Task 24.

- **Not measured.** Multi-megabyte prose, retained heap with regions after nested returns, and highlighting in the repository's own benchmark, which runs without a terminal. Owner: whoever implements Task 18. Verified by the recorded heap after workers retire and a benchmark case with forced styles.
- **Not seen on a screen.** Cues, a panned highlighted block and a table drawn from its cells were checked through `View` and forced styles only. Owner: whoever implements Task 18. Verified by its real-terminal observations.
- **A lexer cannot be stopped inside a token,** and one match may take up to 250 ms before chroma gives up (`regexp.go`). Inherited from the renderer, and bounded here by the block limits. No action.

## Task 14. Style the conversation

- **Status:** done
- **Depends on:** Task 10, Task 12
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Style the conversation](implementation.md#14-style-the-conversation)

- [x] 14.1 Style prompts, assistant continuations, progress and monochrome cues in `styles.go` and `render.go`. Apply the terminal palette to Markdown and highlighting.
- [x] 14.2 Check the mockup at 100×30 and 40×9 with ANSI colors and no color. Keep borders and status text outside copy.

### Carried from earlier tasks

- **From Task 8, 2026-12-23.** A group header whose first call heads an entry stands directly above that entry's heading, with no blank row between them, and a header that closes an entry is followed by the entry's separator. The Claude behavior reviewer of Task 8 noted the first as cosmetic. Decide the spacing around headers with the rest of the conversation styling. A header must keep its row when its group is toggled (`markEnds`). Owner: whoever implements Task 14. Verified by its mockup comparison in grouped mode.
- **From Task 10, 2026-12-23.** Commentary is dim by the faint attribute alone (`Styles.Progress`), which some terminals ignore, and a terminal without styling shows it like any prose: the cue without color is still to do. The time stands in the heading in `Styles.Time` (ANSI gray), where the [design](design.md#what-the-reader-sees) puts it at the right edge of the first row. `subdued` relies on the renderer ending its spans with `ESC[0m`, which the pinned termenv and chroma do (`TestSubduedCoversStyledMarkdown`, tagged build): a palette style of its own for progress would remove that dependency. The plain find view does not dim. Owner: whoever implements Task 14. Verified by its mockup comparison with commentary, in color and without.
- **From Task 11, 2026-12-24.** The first frame of an opening is a draft in the tagged build: prompts and answers are escaped Markdown source in the body style until the worker delivers, 80 ms later on the 10,000-line workload. Prompt borders, role cues and spacing must hold for both, and the rows of a draft and of the rendered text differ in number, so the reader's row is restored within its element. The header carries a note while rows are stale (`layoutNote`: `laying out…`, `layout failed`, `Markdown failed · N as plain text`), before the session ID. Decide its place and style with the header. Owner: whoever implements Task 14. Verified by its mockup comparison on a draft frame and on a narrow window during a reflow.
- **From Task 12, 2026-12-24.** The help line reads `m Markdown` or `m plain text` after the filter hints, in every frame but a tool detail, and only in a build with a renderer (`canRenderMarkdown`). The [mock-up](design.md#what-the-reader-sees) puts `m Markdown` after `p` and shows no `s`. The plain mode shows prompts and answers as escaped Markdown source in the body style, the rows a draft shows: role cues, prompt borders and spacing must hold for it as a lasting state, not only while the worker runs. While a mode change is pending the header says `laying out…` over rows of the other mode. Owner: whoever implements Task 14. Verified by its mock-up comparison in the plain mode.
- **From Task 13, 2026-12-24.** The reader draws every top-level code block and table itself, and the renderer is given neither (`markdown_blocks.go`). A table (`tableRows`) has the look of the [mock-up](design.md#what-the-reader-sees): the header in the body style in bold, a rule of `─` under each column in the status style, columns two cells apart (`tableGutter`) and the renderer's document margin of two cells (`markdownMargin`). Its cells are their escaped source at every width, so `**bold**`, a code span and a link are shown as written, where the tagged build rendered them in a table the width held. Decide whether a cell's inline markup is rendered, at least in a table that fits: it is the most visible cost of this task. Code (`highlightedRows`) has a margin of four cells, the renderer's for code. Its tokens are in `Styles.CodeComment`, `CodeKeyword`, `CodeString` and `CodeNumber`, the lines of a diff in `DiffAdd` and `DiffDel`, and everything else in the body style (`codeClassOf`): a first mapping onto the ANSI 16 colors that follows no theme of the renderer. Styles that tell no token apart ask for no highlighting, so a terminal without colors lexes nothing (`codeInks`). A block above the limits and every line of a message shown as source are in the body style. The overflow cues `‹` and `›` are in the help style. Decide all of these with the rest of the conversation styling. A style may write SGR sequences only: the rows of code and tables are checked like the renderer's output (`safeRows`), and one that fails shows its message as source. Two kinds of rows get their tabs as four cells from the body style, by lipgloss's default: the plain lines of a block above the limits or of a highlighting that failed (`codeRows`), and the code and table lines of a message shown as source (`literalRows`). Highlighted code and table cells replace their tabs themselves (`tabCells`). A body style with another tab width would make those rows measure and paint apart: replace the tabs there too if the style changes. `markdown_blocks.go` holds the block structure, the highlighting and the table drawing: split it if the styling grows the highlighting part. Both from the Claude quality review of Task 13. Owner: whoever implements Task 14. Verified by the mock-up comparison with a table, a highlighted block and a panned region, and by `TestCodeBlocksKeepTheirLines` and `TestTablesKeepEveryCell` under the new styles.

### Execution context

2026-12-25 · Started at `da5fb8dc7cb5114cb8221745140287ad404fe9c3` with Tasks 1–13 complete and no staged, unstaged or untracked changes. Every message that is no marker starts with a heading row (`▌ You`, `▌ Codex · 14:32`) and ends in a blank row, user and assistant prose is wrapped at the content width from its first cell in the default build and in a draft, the tagged build renders it with Glamour's automatic style (256 colors and backgrounds on a terminal, the `notty` style elsewhere), and `Styles.Body` is ANSI white. `go test -count=1 -tags fts5 ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed on that revision before any edit (run `b6b69b33-652b-47cf-a690-c5a6ff2d1239`).

**Observed on 2026-12-25.** With the production change in place and before any test was touched, 28 tests of the default build failed (run `7e94d41c-100a-443f-906d-552a33e8c5cb`). Each asserts what this task changes: a `▌ You`, `▌ Claude` or `▌ Codex` heading row, a blank row after a message and before the marker that follows it, or prose wrapped from the first cell. They now expect the border of a prompt, no heading for an assistant message, the blank row after the activity and the gutter. Seven more failed in the tagged build, each comparing a message shown as its escaped source with `wrapBody`: such rows now leave the gutter (`wrapProse`). Three tagged tests told rendered Markdown from its source by the backticks of inline code, which the plain look now keeps: they use the list marker instead. Three opt-in latency checks compared a painted row with the row's bytes or counted three rows for a hidden note and one for a hidden edit: they read the text beside the decoration (`ownText`) and take their counts from a fresh layout. `TestViewerFilterReleasesReplacedRows` has a shorter window, because the transcript lost its heading rows and its end no longer lay below the result. No assertion was relaxed.

**Resumed on 2027-01-01** by another session, from a handoff kept outside the repository. The maintainer had committed the candidate as `83a59f8062d59ac50a8c0b029fa6d462c9edfb77` ("WIP task 14 commit") on 2026-12-25 and pushed it. Observed: its tree is the candidate that was verified and reviewed on 2026-12-25. Against `da5fb8d` the files that existed then have the recorded patch `a2e84ab99f70` and the three new files the recorded `a2dbcf1ce6cc`, and the worktree was clean. The review corrections below are edits on top of that commit: ten files under `internal/vault/tui/` (patch `fd50622f0a6c` against `83a59f8`) and this file. Against `da5fb8d` the corrected candidate is patch `ac38720f8f87` with new files `162555a9f07f`. Nothing is committed.

The candidate works as follows. Where a correction of 2027-01-01 changed it, the sentence says so.

- **Prompt.** A user message is a box. Its top border is the row that was its heading: `╭─ You · 14:32 ───╮`, with ` · queued` after the label and the time dropped where the width cannot hold it (`promptTop`). The rows of its text follow, then a bottom border row (`promptBottom`, `footRows`). The side borders are in no row: `paintPrompt` paints `│` over the first cell of the gutter and in the last cell of the content width, at the window's width as it is now, also over rows of an earlier width. A row of an earlier width is clipped one cell before the right border. Corrected: the rows of the top and the bottom border are painted as the layout made them while the window has the layout's width, and made again only for another width.
- **Assistant.** An assistant message has no heading row (`displayElement.headed`). The first run of its prose carries a cue in the first cell of its first row: `●` for an answer and `·` for a progress note (`cueKind`, `paintLead`). A later run of the same message, after a shown call, has none. Corrected: the run is marked where it is made (`displayElement.opens`, `addEntry`), and the recorded time belongs to the element that leads the message, whatever it is (`displayElement.timed`, `arrange`): the first row the message shows ends in it, in the last five cells of the content width, where the row as it is painted leaves two cells before it (`withTime`). That row is the cue's row, or the row of a call where the call leads the message: an entry of calls alone in full mode, or one whose note `p` hides. Before the correction only the cue's row of wrapped prose could carry the time. A message that shows no row of its own carries none: an entry of calls inside a closed group, whose header is synthetic. The platform is named by the viewer's header alone.
- **Gutter.** Every row of user and assistant prose leaves its first two cells blank (`proseGutter`): rendered Markdown by its margin, as before, and escaped source by padding on both sides (`wrapProse`), which is new for a draft, the plain mode, a failed rendering and the default build. Prose therefore wraps four cells short of the content width in every build. Calls, tool output, markers, system text and headings still start in the first cell.
- **Painting.** Borders, cues and times are painted beside the rows and never into them (`paintRow`, `conversation.go`): the row is cut from its second cell (`cutCells`) and the decoration takes the first. A layout keeps its rows through `T`, and `c` copies the decoded message as before.
- **Every element shown owns a row.** Corrected: a message whose Markdown lays out no row, such as a code block without a line, is shown as its escaped source (`renderMarkdownBody`), and is no renderer failure. Before the correction such an assistant message had no row, and the marker after it stood on the row the message started on.
- **Blocks.** A blank row separates blocks, not messages (`arrange`). One follows the last element shown of a prompt, a tool result or a system message, and one precedes the element that leads a message. A marker or a group header begins no block, so an edit, a launch, a collapsed result and a group of calls stand directly under the message they follow, and the blank row comes after them. The first member under an open header follows it directly. A transcript that ends in a block ends in a blank row. The plain find view is not arranged: it keeps a heading for every message and a blank row after each.
- **Regions.** A code block or a table inside a prompt pans between the borders (`wideSpan.framed`, `regionWindow`): its window starts at the row's second cell and ends before the right border, and `panRow` takes that base. Corrected: a region that starts an assistant message's prose has the same base (`wideSpan.cued`). Its first row shows the message's cue in the first cell at every offset, with the cue of a pan in the second, and its other rows leave the first cell blank (`paintWide`), so its rows keep their columns and its window is one cell narrower than the terminal. Before the correction a pan replaced the message's cue. The first row of such a region ends in the time like a row of prose, unless the window cannot hold the region.
- **Palette.** `Body`, `Title`, `Snippet` and `ResultSelected` no longer name ANSI white: ordinary text has the terminal's own foreground, also in the list and the search pane. No style sets a background. New styles: `Prompt` (cyan) for the border, `System` (faint) for system text, and `Heading` (bold blue), `InlineCode` (yellow) and `Link` (blue, underlined) for rendered Markdown. The four syntax-token styles of Task 13 stay.
- **Markdown look.** The renderer's style is made from those styles (`Styles.markdownLook`, `markdownLook.config`) in place of Glamour's automatic one, which used 256 colors and two backgrounds and asked the terminal for its own. Colors are named by their number in the 16-color palette. Headings keep their `#` marks in bold blue, emphasis is weight and slant, inline code and link targets are colored, and rules are in the status color. The bar of a quote has the color of the text (corrected: the comment in `styles.go` said the status color). Styles that write no sequence, as under `NO_COLOR` or a redirected output, get the renderer's `notty` style, with the backticks of inline code where the renderer reads them. Corrected: that look names the gutter as its document margin too, where it relied on the `notty` style having the same two cells. The cached renderer serves one width and one look, and the `renderMarkdown` seam takes the look.

**Carried notes, discharged on 2026-12-25.**

- **From Task 8, spacing around headers.** Decided by the block rule above. A header stands directly under the message it follows and a blank row follows the activity. A header whose first call leads an entry is followed by a blank row and then that entry's text while it is closed, and by its call while it is open. Its own row does not move when it is toggled (`TestConversationBlocks`, `TestViewerToolGroupBeforeProse`).
- **From Task 10, the cue without color and the time.** `·` against `●`, and the time at the end of the first row the message shows (as corrected on 2027-01-01). `subdued` still dims rendered rows by the faint attribute and still relies on the renderer's resets: a style of its own for progress was not built.
- **From Task 11, drafts.** A draft has the same gutter as rendered text, so borders, cues, times and spacing are those of the rendered frame (`TestConversationMarkdownMockup`, which reads the frame before the worker delivers). The layout note keeps its place: see the note under [Task 15](#task-15-jump-by-turn-and-edit).
- **From Task 12, the plain mode.** The same rows as a draft, as a lasting state (the same test). The help line is unchanged: see [Task 16](#task-16-browse-prompts-and-help).
- **From Task 13.** The mock-up test has the table, a highlighted block and a panned region under the standard styles of a color terminal (`TestConversationMarkdownMockup`, `TestConversationPansInsideBorders`). The body style kept its tab width. `markdown_blocks.go` grew by a gutter in `literalRows` and was not split. Table cells still show their source: that stays the maintainer's [open decision](#open-decisions).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Status of each: proposed, not accepted by the maintainer. Items 12 to 15 were decided while applying the review corrections on 2027-01-01.

1. **No heading for an assistant message.** The [design](design.md#what-the-reader-sees) asks for no repeated role headings on consecutive responses, and its mock-up shows none. The platform is in the header only.
2. **The time of an assistant message shows only where its first row leaves room.** An answer whose first paragraph fills the row shows no time: the prompt above it has one. Smallest alternatives: accept it, or wrap the first row of every answer six cells shorter, which the renderer cannot do for one row of a document.
3. **Blank rows separate blocks.** Activity now reads with the message before it, as in the mock-up. A reader on a row that disappears below a marker lands on the blank row after that marker, where they landed on the marker.
4. **Prose wraps four cells short of the content width in every build.** The default build, a draft and the plain mode lose four cells of text width to the gutter that rendered Markdown already had.
5. **The box is complete, in the user's color.** The design allows a border or a background. A background assumes the theme.
6. **No rules under the header and above the footer.** The mock-up has them. They cost two rows, and the plain find view shares the viewport height with the normal view. Recorded under Tasks 15 and 16 with the header and the footer.
7. **Ordinary text is uncolored in the whole TUI,** not in the reader alone: white text on a light theme is the same defect in the list and the search pane.
8. **Headings keep their `#` marks in color too.** The levels stay readable without a background, and a heading reads the same with and without styling.
9. **Inline code keeps its backticks without styling.** Glamour's `notty` style names them where its renderer does not read them, so inline code had no mark in a terminal without colors. Smallest alternative: drop the one line, and inline code is plain text there.
10. **System text is dim by the faint attribute,** under its `▌ System` heading.
11. **Syntax tokens keep the four classes of Task 13.**
12. **In full mode the row of a call that leads its entry ends in the entry's time.** Where an archive records one call per entry, which the Claude behavior reviewer says Claude often does and which was not counted here, most call rows in full mode end in `HH:MM`. This is the time the entry's heading carried until this task, which [Task 10](implementation.md#10-style-and-filter-progress-and-times) asks to be used once. Smallest alternative: show the time on rows of prose alone, which loses it for those entries, as the candidate of 2026-12-25 did.
13. **A message whose Markdown lays out nothing shows its source.** The Codex quality review proposed one blank structural row, and the Codex behavior review preferred the source. The source says what the message holds, is what a draft and the plain mode show for it anyway, and applies to a prompt as well.
14. **A block that starts an answer pans behind the cue.** Its window is one cell narrower than that of any other block, on all its rows, and the two cues stand side by side while it is panned (`●‹`). Smallest alternative: keep the full width and lose the cue while panned, as before.
15. **A block the window cannot hold ends in no time,** also where its first row is short: the time would otherwise come and go with the offset of a pan. Its message then shows no time.

**Timings on 2027-01-01.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the corrected candidate (run `303abc68-d50a-450c-bdf3-122956b28308`). Base rows are from `da5fb8d` in a detached worktree, in the same run. They supersede the table of 2026-12-25 (run `fccfce1a-dc50-4c53-a84f-8f1ce8889bb4`). No interaction class was added: the task adds no key. Painting a frame looks up the element of each row and cuts decorated rows, and prose that a mode change lays out again is padded on both sides.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Claude scroll, Glamour, base | 0.135 | 0.563 | 1.011 | 241525 |
| Claude scroll, Glamour | 0.187 | 0.631 | 0.987 | 279833 |
| Claude scroll, FTS5, base | 0.179 | 0.642 | 1.050 | 243318 |
| Claude scroll, FTS5 | 0.176 | 0.566 | 1.009 | 280994 |
| Claude focus, Glamour, base | 0.129 | 0.478 | 0.880 | 240651 |
| Claude focus, Glamour | 0.179 | 0.628 | 1.039 | 276892 |
| Held worker, scroll, Claude, Glamour, base | 0.154 | 0.268 | 0.894 | 244564 |
| Held worker, scroll, Claude, Glamour | 0.194 | 0.457 | 0.694 | 281756 |
| Tools cycle, Claude, Glamour, base | 1.839 | 2.533 | 2.664 | 1290425 |
| Tools cycle, Claude, Glamour | 2.930 | 3.858 | 4.464 | 1741791 |
| Tools cycle, Claude, FTS5, base | 2.312 | 3.490 | 4.307 | 1402919 |
| Tools cycle, Claude, FTS5 | 2.959 | 3.683 | 4.161 | 1854062 |
| Group toggle, Claude, Glamour, base | 2.025 | 2.720 | 2.871 | 1558487 |
| Group toggle, Claude, Glamour | 3.246 | 3.886 | 4.081 | 2028716 |
| Open, first frame, Claude, Glamour, base | 17.845 | 19.113 | 20.571 | 11149417 |
| Open, first frame, Claude, Glamour | 20.450 | 21.066 | 23.232 | 14134741 |
| Open, first frame, Claude, FTS5, base | 17.740 | 18.239 | 19.124 | 11126972 |
| Open, first frame, Claude, FTS5 | 20.133 | 22.633 | 24.010 | 14111539 |
| Open, completed, Claude, Glamour, base | 105.708 | 115.115 | 129.160 | 62432518 |
| Open, completed, Claude, Glamour | 105.502 | 107.282 | 110.222 | 65890401 |
| Resize, first frame, Claude, Glamour, base | 0.223 | 0.487 | 0.809 | 338028 |
| Resize, first frame, Claude, Glamour | 0.289 | 0.644 | 1.756 | 392790 |
| Resize, completed, Claude, Glamour, base | 86.686 | 89.715 | 98.486 | 51820968 |
| Resize, completed, Claude, Glamour | 86.671 | 88.412 | 91.345 | 52236112 |
| Pan right, wide workload, Glamour, base | 0.263 | 0.511 | 1.077 | 285299 |
| Pan right, wide workload, Glamour | 0.552 | 1.117 | 1.743 | 318035 |
| Edit filter, Claude, Glamour | 2.538 | 3.048 | 3.491 | 1468713 |
| Times toggle, Claude, Glamour | 2.539 | 3.075 | 3.243 | 1558398 |

Every 100 ms check passed in both builds. The largest maximum outside the completed layouts was 32.388 ms (FTS5, the first frame of an opening) and 30.867 ms (Glamour, an existing fuzzy edit). A scroll took 0.05 ms more than the base at the median and a tools cycle 1.1 ms more. The first frame of an opening took 2.6 ms and 3 MB more: its prose is padded. Not profiled. The completed layouts run in the worker and have no limit.

The pan row of that run is an outlier and not a cost of the corrections. Observed in three interleaved rounds of `TestReaderPanLatency` on the base, on `83a59f8` and on the corrected candidate (run `ab158b83-fb27-4558-93b0-8e59f99a63c6`): a pan to the right took 0.254 to 0.270 ms at the median on the base, 0.346 to 0.350 ms on `83a59f8` and 0.346 to 0.374 ms on the corrected candidate, with the same 318,0xx bytes per operation in both candidates. The run of 2026-12-25 had 0.342 ms. Not measured: retained heap, multi-megabyte sessions, macOS and a real terminal.

**Verification on 2027-01-01.** Same host and settings, captured execution, on the corrected candidate, whose patch was the same at the start and at the end of the run (`fd50622f0a6c` against `83a59f8`, run `303abc68-d50a-450c-bdf3-122956b28308`): `go test -count=1 -tags fts5 ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault ./internal/vault/tui` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `git diff --check` was clean. The whole TUI package passed `go test -race -count=1 -tags fts5,glamour`, and `go test -race -count=1 -tags fts5 -run 'Conversation|StylesAssume|Pan|CutCells|Wide|Layout|Reflow|Conceal|Viewer|AppFind|Reader|Progress|Refiltered|ToolGroup|Edits|Tools'` passed. The latency checks passed in both builds. `go build ./...` with both tag sets and `go vet -tags fts5 ./cmd/capy ./internal/vault/...` were clean (run `e9da1fff-560b-431a-ba88-87430a023136`). The capture environment sets `NO_COLOR`, so every suite ran without styling in the default renderer: the styled look is exercised through `terminalStyles(t, true)`, which binds its own renderer. This supersedes the verification of 2026-12-25 on `a2e84ab99f70` (run `fccfce1a-dc50-4c53-a84f-8f1ce8889bb4`), which passed the same commands.

Not run on 2027-01-01: the tests of `./internal/vault`, which no correction touches. On 2026-12-25 they passed with an isolated HOME (run `4c8278ba-101a-437a-aec3-7e4ab3ff741a`), and with the maintainer's own HOME `TestCodexCanary` failed on a truncated line in one local Codex rollout of 2026-12-10 (run `e817ea9f-42af-4f7c-8f89-c9484cac3c97`), which is local data and no code of this task. Owner: unassigned. Next action: look at that rollout, or add it to the canary's reviewed corruptions. Verified when the canary passes with that HOME. Also not run: the full repository suite, the tests of `cmd/capy`, macOS and a real terminal. The look was seen only through `View`, with forced 16-color styling and with none. A light theme, a dark theme and a terminal that draws `●` two cells wide were not looked at: see the note under [Task 18](#task-18-verify-the-keyboard-reader).

What the tests hold, by subtask:

- **14.1.** `TestConversationBlocks` (the block rule in each tool mode, an open and a closed group, a call that leads its entry, a launch inside a message, the end of a transcript, the plain find view left alone), `TestConversationCues` (both cues, the two cells before a time, a later run, a call that leads once `p` hides its note, `T`, rows that stay the same strings), `TestConversationTimeEndsTheLeadingRow` (an entry of a call alone, a call before the prose, a call one cell too long for a time and its untimed twin over rows of an earlier width, a first row of prose that is blank, a closed group, `T`), `TestConversationEmptyDocumentOwnsItsRows` (a prompt and an answer of an empty code block before a marker: rows, cue and time, `c` from each row, a cleared search and a reflow), `TestConversationPromptBorders` (borders at the window's width, also over rows of an earlier width, widths of one to eight cells, the styled border), `TestWrapProseLeavesTheGutter`, `TestConversationSystemTextIsDimmed`, `TestStylesAssumeNoBackground` and, in the tagged build, `TestMarkdownLookFollowsThePalette`, `TestGlamourRendererIsRebuiltForAnotherLook`, `TestConversationPansInsideBorders` (a block inside a prompt, one that starts an answer and one that starts a progress note, at rest, after one step, at the end, after `0` and in a window that was not measured) and `TestConversationTimeOnARegionRow` (a code block and a table that fit, one that leaves one cell too few and one the window cannot hold, styled and not).
- **14.2.** `TestConversationMockup` compares the mock-up's conversation, decoded from a Codex rollout, with exact frames at 100×30 and 40×9, with the 16-color palette and with no styling, in both builds. `TestConversationMarkdownMockup` does the same at 100×30 with a heading, emphasis, inline code, the table and a highlighted block, and for a draft and the plain mode. `requirePalette` fails on any sequence that is no weight, slant, underline, reverse or one of the sixteen foreground colors. `TestConversationCopyLeavesDecorationOut` presses `c` on every row of the prompt and on both cue rows, and `TestConversationRowsEscapeControlSequences` sends hostile text through the painting at three widths, over rows of an earlier width and at an unmeasured width. `TestConversationStyledMarkdownStaysInert` does so under the styled look, in a heading, a paragraph, a code block and a table, inside a prompt and beside a cue, at rest, panned and over rows of an earlier width, with a message of encoded controls shown as its source.

**Faults, 2026-12-25.** Faults were injected one at a time into the changed production lines, in a copy of the tree, against the tagged suite and then the default one (runs `8e3b99f1-c53c-4fb4-a478-da52fde4d68a`, `d20dfc07-ad91-4a09-acda-40c321516574`, `fd6aa73d-84e7-45c4-8b89-2d5e24f6d3d9` and two more faults outside capture). Of 96 faults over four rounds, 75 made a test fail, 10 did not compile and were run again in a compiling form, and 11 survived. Four survivors led to a test: wrapping at a width that cannot hold the gutter, a transcript that ends in a marker, a cue on a message without a row and the styled border without a time. Six led to simpler code, where a condition no input reaches was removed: a second preference in `timesShown`, a prompt guard in `timelessHeading`, a reset the cut already writes, and two conditions of the last blank row. One changes nothing a caller can see: `timelessHeading` reads `headed` where `leads` says the same for every row it is asked about. The test for a cue on a message without a row pinned what the Codex reviews then found to be a defect: it is replaced by `TestConversationEmptyDocumentOwnsItsRows`, and the guard it covered is gone.

**Faults, 2027-01-01,** into the lines the corrections changed, the same way (runs `ed173e13-98d8-4747-9c80-24bfa843be65` and `e5ce8463-5792-4863-bdbc-209a95bec30f`). Of 44 faults in the first round 37 made a test fail, 2 did not compile and 5 survived. The second round ran the 2 in a compiling form and 3 faults in the lines changed since: all 5 made a test fail. Of the survivors, one led to simpler code: a region on the row of a time without a cue, which no layout produces, since only the run that is all the prose of its message lays out a region. One led to an assertion: a block that starts a prompt is framed and not cued (`TestConversationPansInsideBorders`). Three change nothing a caller can see, by the nature of the correction: making a border again at the layout's width gives the stored row (two faults, the correction saves only the work), and the `notty` style already has the margin the plain look now names. Before the fault pass, four boundaries the first tests missed were added from reading the corrections: a block the window cannot hold whose first row is short, a call whose time does not fit over rows of an earlier width, a block behind a cue in a window that was not measured, and an empty document counted as no failure.

**Reviews, 2026-12-25,** of the candidate that is now `83a59f8` (patch `a2e84ab99f70`, new files `a2dbcf1ce6cc`), each isolated, in the order quality, behavior, security, before any correction. Backend: clink. Roster: Codex eligible and dispatched. Claude was excluded from clink as the authoring provider, so the internal reviewer agent stood for it. `agy` was not installed and `gemini` is retired. The reviewers read source and ran nothing. No finding was P0 or P1, so nothing was indexed as `kk:review-findings`.

| Review | Claude reviewer agent | Codex through clink |
| --- | --- | --- |
| Quality | COMMENT, four P3 | REQUEST_CHANGES, two P2 and two P3 |
| Behavior | COMMENT, one P3 | REQUEST_CHANGES, three P2 |
| Security and privacy | COMMENT, one P3 and one question | COMMENT, one P2 and one P3 |

Findings, with the parent's check and what was done on 2027-01-01. Each correction was verified by the tests named, in both builds where the path exists in both, and by the fault pass above.

- **An assistant message whose Markdown lays out no row shares its row with the marker after it (Codex quality P2, Codex behavior P2).** Confirmed in source: `markdownPlan.rows` skips a piece without rows and `codeRows` returns none for a block without a line, so the element started on the row of the next one, and `paintedAt` gives a shared row to the later element. Corrected: such a document is shown as its escaped source, so every element shown owns a row, and the guard in `paintRow` that covered the case is removed. Verified by `TestConversationEmptyDocumentOwnsItsRows`.
- **The recorded time is lost for an entry that starts with a call and for an answer that starts with a code block or a table (Codex quality P2, Codex behavior P2, Claude behavior P3).** Confirmed in source: the time was painted with the cue, on a row of wrapped prose alone. [Task 10](implementation.md#10-style-and-filter-progress-and-times) asks for the recorded time of an owning entry once, and until this task the heading carried it. Corrected: the time belongs to the element that leads the message (`timed`), apart from the cue. Verified by `TestConversationTimeEndsTheLeadingRow`, `TestConversationTimeOnARegionRow` and the changed case of `TestConversationCues`, which had pinned the loss. Limits: items 12 and 15 above.
- **A pan replaces the cue, so an answer and a progress note read alike without color (Codex behavior P2).** Confirmed: `TestConversationPansInsideBorders` expected the replacement. Corrected: `wideSpan.cued`, as described under Regions. Verified by that test, which now pans an answer and a note side by side.
- **`proseCue` scans the parts before each run of prose (Codex security P2).** Confirmed in source: work proportional to leading calls times runs, on Update as well. Not measured, and the decoder's bound on parts was not established: the reviewer asked for it. Corrected: the first run is marked when it is made, and `proseCue` reads the mark. The request is moot. Verified by the cue tests.
- **The time stands one cell too far right on a cue row that is blank (Claude quality P3).** Confirmed by the arithmetic of `cutCells`. Corrected: the room is computed from the row as it is painted (`withTime`). Verified by the blank first row in `TestConversationTimeEndsTheLeadingRow`.
- **The plain look relies on the margin of the renderer's `notty` style (Claude quality P3, Claude security P3).** Hypothetical: the pinned Glamour has two cells. Corrected: the plain look names the margin. The output is the same, as `TestMarkdownLookFollowsThePalette` compares.
- **Two tagged tests assert backticks and depend on the runner's color environment (Codex quality P3).** Reproduced on 2027-01-01: without `NO_COLOR` and with `CLICOLOR_FORCE=1`, `TestViewerOpensPlainThenRendersMarkdown` and `TestAppJumpHeldThroughRendering` fail on `83a59f8` and pass on the corrected candidate (run `a148896d-317f-4d47-afc7-73f6febb73c1`). Corrected: both compare the text without backticks. Only those two were run that way: the rest of the suite under a color environment is not checked.
- **Prompt borders are built at layout and again at every paint (Codex quality P3).** Confirmed. Corrected in painting: the stored rows serve at the layout's width. Not measured on its own.
- **Comments that no longer match, and one line over 120 cells (Claude quality P3, and the quote bar from the Claude behavior review).** Corrected: `renderMarkdownBody`, `markdownRows`, `regionWindow` and `styles.go`. The line is gone with the time's correction.
- **No hostile-text test under the styled look (Claude security, missing evidence).** Added: `TestConversationStyledMarkdownStaysInert`.
- **`c` on the blank row after a collapsed marker copies the marker's body, which may be off screen (Codex security P3, as hardening).** Not applied: the proposed correction is to decline the copy there, which is a new prohibition. See the first entry under the deferred items.
- **Noted as inherited, not acted on.** Color 8, the gray of times, rules and the status bar, is hard to see on some themes, such as Solarized Dark (Claude behavior). Transcript text in rows that start in the first cell can imitate a border or a cue, as it could imitate `▌ You` (Claude security). `EscapeText` keeps Unicode formatting characters, so bidirectional text can mislead (Codex security, the [open decision](#open-decisions) on find rows records the same for `findGlyph`). The layout note in the header was not styled by this task (Claude quality): it is carried to [Task 15](#task-15-jump-by-turn-and-edit).

Evidence requests. Two were settled by the parent from source. User messages never carry `Parts`, so no prompt is split into several boxes: `Parts` is assigned only in `assistantBodyAndDetails` (`internal/vault/transcript_inputs.go`, Claude quality). No user or assistant message carries a `Heading` that the normal view now drops: the only assignments are `internal/vault/transcript_changes.go:19`, `transcript_inputs.go:84` and `transcript.go:210`, all on tool messages (Claude security). The third, the decoder's bound on the parts of a message (Codex security), was not supplied and no longer bears on the candidate.

No review was repeated on 2027-01-01. Each correction is the one a reviewer asked for or a narrower one, stays in the files and paths the three reviews read, and is checked directly by a test that fails without it. None adds a destination for transcript text, a dependency or a state that outlives a frame: the rows that `paintLead` and `paintWide` now cut are rows the painting already cut, and the source shown for an empty document takes the path a failed rendering takes. Recorded as the six verdicts above with the verified corrections.

**Deferred, declined and open on 2027-01-01.**

- **`c` on a blank row after a collapsed marker.** Owner: the maintainer. Declined as a correction, because declining the copy there adds a prohibition the [copy rules](design.md#mouse-and-clipboard) do not have: `c` copies the decoded message at the viewport top, and a blank row belongs to the element before it. Hypothetical: reported from reading the code, and no unwanted copy was observed. The flow it would block works today: with the window's top on the blank row under `▸ Edit …`, `c` copies that edit's diff. The same has held for the blank row after any message since before this task. What this task changed is which element such a row follows. Smallest alternatives: do nothing. Or copy from a blank row only while the row of its marker is on screen. Or decline with a status line that names the marker. Next action: the maintainer decides, with the [copy rules of Task 21](#task-21-copy-displayed-selections). Verified by a case in `TestConversationCopyLeavesDecorationOut` for that row, whichever way it is decided.
- **The hostile heading in `TestTranscriptRowsEscapeControlSequences` checks nothing in the normal view.** Owner: unassigned. Observed by the Claude security reviewer and confirmed: the test gives an assistant message a `Heading` with control sequences (`escape_test.go`), and the normal view shows no assistant heading since this task. Headings of tool messages still go through `singleLine`, and the plain find view still shows every heading. Not corrected on 2027-01-01: it was not among the corrections the maintainer had listed. Next action: put the hostile heading on a tool message and lay the transcript out with tools shown. Verified when the test fails with `singleLine` bypassed in `transcriptMessageHeader`.
- **An entry whose calls are all inside a closed group shows its time nowhere.** Owner: the maintainer. Observed (`TestConversationTimeEndsTheLeadingRow`). The group header is synthetic and can stand for calls of several entries. Smallest alternatives: accept it, since opening the group shows each call with its time. Or end the header's row in the time of its first member. Next action: decide with the help text of [Task 16](#task-16-browse-prompts-and-help). Verified by a grouped case in that test.
- **The fifteen decisions above** wait for the maintainer. None blocks a later task. Items 6 and the layout note are carried to Tasks 15 and 16.
- **The real-terminal look** is carried to [Task 18](#task-18-verify-the-keyboard-reader), with the documentation of the look.
- **Table cells show their Markdown source:** unchanged by this task, the maintainer's [open decision](#open-decisions).

No project convention was indexed for this task. The gutter invariant is written at `renderedTranscript` in `render.go`, and the test helper `terminalStyles` documents itself in `helpers_test.go`.

**Completion, 2027-01-01.** Subtasks 14.1 and 14.2 are done as code and tests, with the three reviews and their verified corrections above. This is no release and needs no migration: the rendered look ships behind the `glamour` tag until [Task 17](#task-17-ship-markdown-by-default), and the keyboard reader is verified as a whole in [Task 18](#task-18-verify-the-keyboard-reader). One step of the [plan](implementation.md#14-style-the-conversation) is met by construction only: the comparison in light and dark terminals. Every frame is checked to hold nothing but the terminal's own sixteen foreground colors and no background (`requirePalette`), at both sizes, and no frame was seen on a screen. Owner: whoever runs the real-terminal checks of Task 18. Next action: open the mock-up conversation in a light and a dark theme and without colors, at 100×30 and 40×9. Verified by those observations in Task 18's record. The changes are uncommitted on top of `83a59f8`.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task edits that file and not that literal.

## Task 15. Jump by turn and edit

- **Status:** done
- **Depends on:** Task 9
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Jump by turn and edit](implementation.md#15-jump-by-turn-and-edit)

- [x] 15.1 Index canonical prompt and edit targets in `navigation.go`. Wire `{}` and `()` in `viewer.go`, preserving visible-marker keys and temporarily revealing a hidden edit.
- [x] 15.2 Show current turn and scroll progress in the header. Indicate a clamped jump target, focus an edit for Enter and prevent pending find clear from overriding a jump.
- [x] 15.3 Test duplicate and queued prompts, preamble, no targets, last-page wrapping and return from a child. Include eventless Codex edits with `d` off.

### Carried from earlier tasks

- **From Task 4, 2026-12-22.** An opened detail has `Edit` set and `Collapsed` cleared. The `d` filter must keep an explicitly opened detail visible and edit jumps must skip tool-only detail frames. Owner: whoever implements those tasks. Verified by their own detail-frame tests.
- **From Task 4, 2026-12-22.** `TestReaderFixture` counts `Diff`. Every edit in the frozen fixture carries hunks, so the count equals the edit count today. Count `Edit` alongside it if a hunkless outcome joins the fixture.
- **From Task 6, 2026-12-22.** A result on an edit's line opens the diff detail, because an edit is a collapsed tool message. Edit jumps focus the marker instead. No test pins the global case. Owner: whoever implements Task 15.
- **From Task 9, 2026-12-23.** `TestViewerHiddenEditOutcomes` now pins the global case of the note above with edits hidden, for every recorded outcome: the result opens the detail, and the frame behind it shows the marker revealed and focused. With `d` off an edit has no row and no marker (`markerOf` returns none), so an edit jump must set the frame's reveal first (`readerPrefs.revealFor` on the edit's position) and then focus the marker. The reader's own scroll retires that reveal, and `d` pressed again does. Owner: whoever implements Task 15. Verified by its jump tests with `d` off.
- **From Task 11, 2026-12-24.** A reflow lands where the reader is when it applies (`readingPlace` in `applyFindResult`), so a jump made while one runs wins by moving the window. A reflow keeps a reader on the last page on the last page (`land`), and otherwise the element and row of the top row. A logical target that the last page clamps is neither: keep it apart from the window, so that a reflow cannot replace it with the clamped row. A clear that waits for normal rows still lands on its own anchor, also after the reader scrolled the plain rows (`clearFindTo`, inherited): a prompt or edit jump from a committed search must cancel that. The turn and progress in the header share its row with the layout note. Owner: whoever implements Task 15. Verified by a jump under a held reflow and under a held clear.
- **From Task 14, 2026-12-25.** A prompt starts on the top border of its box (`msgRowStart`, `promptTop`), which carries `You`, the queued note and the time: a jump to a prompt lands on that row, and the indication of a clamped target can use it. An assistant message has no heading row, so its first row is its text, with the cue beside it, or the row of a call that leads it. Every element shown has at least one row: a message whose Markdown lays out nothing is shown as its source (corrected 2027-01-01). The header still gives the title what the location segment leaves: at 40 columns the title is cut to `…` while the session ID, the platform and the project stay, where the [design](design.md#what-the-reader-sees) shortens the title and drops optional metadata first. The mock-up's rules under the header and above the footer are not drawn: the plain find view shares the viewport height with the normal view (`viewportHeight`, `findView`), so two more chrome rows change both. The layout note keeps its place before the session ID. Decide all three with the turn counter. Owner: whoever implements Task 15. Verified by the header at 100×30 and 40×9 in `TestConversationMockup`, which today pins only that the header names the platform.

### Execution context

2027-01-01 · Started at `4d88b0d8429fc2168642aab2f656b901db8f4df7` with Tasks 1–14 complete and no staged, unstaged or untracked changes. `{`, `}`, `(` and `)` were bound nowhere in the reader, a frame knew no prompt or edit targets, and the header held the title and the location segment without the reader's place. `go test -count=1 -tags fts5 ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed on that revision before any edit (run `006e7f7f-2e3e-4c15-8497-044d364e3d23`).

**Observed on 2027-01-01.** With the types and the frame's fields declared and the keys bound to nothing, the new tests of `navigation_test.go` failed (run `ec513b2e-5ec2-4aa2-8161-31c6266f84ce`). Three existing tests changed with the production code, and no assertion was relaxed.

- `TestViewer_HeaderIsPlatformAware` read the header of a Codex session straight after loading. In the tagged build such a frame is a draft and says `laying out…`, and at 80 columns the row no longer holds the session ID beside that note and the reader's place. The test runs the first reflow before it reads the header.
- `TestConversationMockup` asserted only that the header names the platform. It now compares the whole header row at 100×30 and 40×9, as the note carried from Task 14 asked.
- `TestViewerPreparedScrollBounds` compared `ScrollPercent` with a fraction. The method returns whole percent now: three assertions.

The final candidate works as follows.

- **Targets.** `navIndex` (`navigation.go`) holds the canonical messages of a scope that are prompts and those that are edits. A prompt is every human entry, a queued one too. An edit is a tool message with `Edit` set, with or without hunks. `setActive` derives the index once when a scope is opened, and frames share it. A tool detail uses none.
- **Keys.** `{` and `}` go to the previous and the next prompt, `(` and `)` to the previous and the next edit. Both wrap. A scope without a target of the kind leaves the reader and a committed search as they are. The keys do nothing in a tool detail, also one a search opened. A search draft, the fuzzy picker and the rename editor take them as text, and the list does not bind them.
- **Where a jump starts.** From the target of the reader's last jump while it stands, or else from the first row the window paints (`jumpFrom`). That is not always the row at the window's offset: rows that await the worker are painted without what the reader has just hidden. Places are compared in display order, so a Codex call shown below an edit has that edit before it. A reader on the first row of a target is on it. A reader below it has it before them.
- **Where a jump ends.** The target's first row is the window's first, or as near as the last page allows. The frame keeps the target (`goal`). An edit jump focuses the edit's marker, so enter opens it. A prompt jump leaves the marker focus where it is.
- **How long the target stands.** Until the reader scrolls the window, presses `g` or `G`, moves the marker focus with `]`, `[`, Tab or `n`/`N`, opens or closes a group, or a search takes the frame. A scroll key that cannot move the window leaves it standing, so `j` on the last page does not undo a clamped jump. `g` and `G` give it up also where the window is already at that end. A filter, a resize, a rendering mode and a detail or child the reader returns from do not give it up: every layout the frame installs, and every change of the window's height, lands on the target again (`landOnGoal` in `withLayout`, `setSize`, `restoreTarget`, `cancelFind`). A reflow therefore cannot put the clamped row in the target's place.
- **Hidden edits.** With `d` off an edit jump sets the frame's one reveal to its target and lays the rows out on the key (`refilter`). The next jump replaces the reveal, with none where its target needs none. The reader's own scroll retires it once it is off screen, and `d` does. No preference changes.
- **From a search.** A jump ends a committed search, a pending fuzzy selection, a clear that was waiting and a search error (`leaveFind`, `viewer_find.go`). The frame's normal rows are on screen on the same key, as they are: rows of an earlier width are clipped until the reflow the scheduler queues arrives, and rows of an earlier filter are laid out under the current one on Update. No clear waits, so no result of one can bring the reader back to the occurrence the search had selected, and scroll, esc and enter pressed after the jump act on its rows. The marker focus is carried from the rows on screen to the rows the jump ends on.
- **Header.** The row ends in the reader's place at the right edge of the content width: `Turn 7/24 · 32%`, `Preamble · 3%` before the first prompt, and the progress alone for a transcript without prompts and for a tool detail. While a target stands the counter names the target's turn. Progress is whole percent of the scroll range, rounded down, and 100% only on the last page (`readerViewport.ScrollPercent`). A row that cannot hold everything cuts the title to 24 cells, then drops the session ID, then the parent of a child session, then the project, cuts the title to 8 cells, then drops the platform and last the reader's place. The layout note is never dropped.
- **Clamped prompt.** A prompt that is the target and is not on the window's first row has `▶` in the second cell of its top border: `╭▶ You · 14:32 ──╮`. It is painted (`paintPrompt`) and is in no row. An edit target is shown by its focused marker.

**Carried notes, discharged on 2027-01-01.**

- **From Task 4.** Jumps do nothing in a tool detail, whose frame can hold its owner's targets (`goTo`, `TestViewerEditJumps`, `TestViewerSearchOpenedDetailHasNoTurns`). The frozen fixtures did not change, so `TestReaderFixture` still counts `Diff`.
- **From Task 6 and Task 9.** An edit jump focuses the marker and does not open the detail, with edits shown and hidden. With `d` off it sets the reveal first (`TestViewerEditJumpsRevealHiddenEdits`, `TestViewerEditJumpReachesHiddenOutcomes` for every recorded outcome in each tool mode).
- **From Task 11.** The target is kept apart from the window and every installed layout lands on it (`TestViewerJumpHeldThroughReflow`). A jump from a search no longer queues a clear with an anchor: it leaves the search on the key, and a clear that was waiting is stale when its result arrives (`TestViewerJumpOverridesPendingClear`). The inherited rule that an ordinary clear keeps its anchor after the reader scrolled the plain rows is unchanged. The turn and the progress stand at the right edge of the header's row and the layout note before the session ID.
- **From Task 14.** A prompt jump lands on the top border of the box, which carries the mark of a clamped target. The header shortens the title and drops optional metadata first, as above, and `TestConversationMockup` pins its row at both sizes. The rules under the header and above the footer are still not drawn: decided with the footer in [Task 16](#task-16-browse-prompts-and-help).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Status of each: proposed, not accepted by the maintainer.

1. **A jump puts its target on the first row,** for edits as for prompts. The [design](design.md#navigation) says a focused marker opens "even when the viewport cannot put them on its first line". Smallest alternative: leave the window where it is when an edit's marker is already visible, as `]` does.
2. **The jump keys do nothing in a detail a search opened,** while its search is still committed. The [design's search table](design.md#search-and-temporary-reveal) says a jump from committed find clears find and lands on the target. Its [navigation section](design.md#navigation) says tool details have no turns and the reader returns to the owning transcript, and the [plan](implementation.md#15-jump-by-turn-and-edit) excludes jumps in tool-only details. The second was applied to every tool detail: the reader presses esc or `q` first. Both Codex reviews read the plan the same way, and the Claude quality and behavior roles ask for the maintainer's word. Smallest alternative: from a search-opened detail, return to the owner and jump there.
3. **What gives the target up,** as listed above. In particular a scroll key that cannot move the window does not, and `g` and `G` always do.
4. **The counter names the target's turn while a target stands,** for an edit target too. The design asks for it where the last page clamps the target.
5. **The `▶` mark on a clamped prompt's border.** The design asks that the target be indicated. The counter alone does not say which of several prompts on the last page it is.
6. **Header order and floors.** The title stays first and the platform follows it in the location segment, where the [mock-up](design.md#what-the-reader-sees) leads with the platform. The session ID goes before the project because the design's keep-list names the project and not the ID. 24 and 8 cells are judgments. At 80 columns a title of 25 cells keeps everything.
7. **While rows are laid out again the note takes room from the metadata,** so the session ID, and on a narrow row the project, come back when the reflow applies. The Claude behavior role noted the shift.
8. **Progress is rounded down,** so 100% means the last page.
9. **No hint for the four keys on the help line.** [Task 16](#task-16-browse-prompts-and-help) owns help and the footer.
10. **A jump replaces the frame's reveal also where the revealed text is still in the window.** The [plan](implementation.md#5-hide-system-text-and-reveal-local-hits) retires a reveal that navigation supersedes.

**Timings on 2027-01-01.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate (run `8c4cf365-e947-4293-9e6c-81aeda0c845e`). `TestReaderTurnLatency` is new. From the middle of each transcript it jumps through the prompts and the edits in both directions, hides the edits and jumps through them again, and jumps from a committed search of the answers. Every sample checks the target, the window, the focus, the turn the header names and the row the window paints for the target. Each first jump is timed on its own through Update and View, against a target worked out before the key. The fixtures have 100 prompts and 100 edits (Claude) and 100 and 200 (Codex).

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Next prompt, Claude, FTS5 | 0.206 | 0.564 | 1.077 | 291324 |
| Previous prompt, Claude, FTS5 | 0.204 | 0.561 | 0.831 | 291334 |
| Next edit, Claude, FTS5 | 0.183 | 0.583 | 0.954 | 289131 |
| Next hidden edit, Claude, FTS5 | 2.325 | 2.752 | 2.809 | 1605497 |
| Next hidden edit, Codex, FTS5 | 1.382 | 1.833 | 2.258 | 1329608 |
| Prompt from a committed search, Claude, FTS5 | 0.220 | 0.278 | 2.541 | 2095681 |
| Hidden edit from a committed search, Claude, FTS5 | 2.428 | 2.890 | 3.054 | 7519560 |
| Next prompt, Claude, Glamour | 0.213 | 0.570 | 0.882 | 289364 |
| Next edit, Claude, Glamour | 0.182 | 0.376 | 0.416 | 286959 |
| Next hidden edit, Claude, Glamour | 2.324 | 2.788 | 3.044 | 1391063 |
| Hidden edit from a committed search, Claude, Glamour | 2.341 | 3.047 | 3.220 | 7305089 |
| Claude focus, FTS5, base | 0.176 | 0.503 | 1.054 | 278659 |
| Claude focus, FTS5 | 0.174 | 0.590 | 1.018 | 279398 |
| Claude scroll, FTS5, base | 0.175 | 0.597 | 0.985 | 279883 |
| Claude scroll, FTS5 | 0.184 | 0.654 | 0.929 | 280740 |
| Tools cycle, Claude, FTS5, base | 2.977 | 3.633 | 3.764 | 1854066 |
| Tools cycle, Claude, FTS5 | 3.069 | 3.515 | 3.849 | 1854902 |
| Claude focus, Glamour, base | 0.175 | 0.386 | 0.740 | 276893 |
| Claude focus, Glamour | 0.180 | 0.535 | 1.136 | 277635 |
| Claude scroll, Glamour, base | 0.189 | 0.596 | 1.081 | 279095 |
| Claude scroll, Glamour | 0.194 | 0.569 | 0.798 | 281013 |

First jumps took 0.18 to 2.8 ms. The allocations of the two search classes include committing the search before each sample. Base rows are from `4d88b0d` in an exported copy of that revision (run `8b2fbadb-9a00-46d5-93ab-f5f7b2b8fba5`). The header works out the turn on every frame, which is the 0.3% of allocation a scroll gained. Every 100 ms check passed in both builds in that final run. The largest of the limited classes was an existing fuzzy search class in both builds: 36.2 ms (FTS5) and 33.6 ms (Glamour). Not measured: retained heap, multi-megabyte sessions, macOS and a real terminal.

**One missed limit, and its disposition.** In an earlier run on the candidate before the last two corrections (run `8b2fbadb-9a00-46d5-93ab-f5f7b2b8fba5`), the existing class `raw/selected-tool/fuzzy=false/80x30` of `TestFindLatency` had a largest sample of 107.1 ms in the FTS5 build and failed its gate. Every raw class of that run was slower than usual, with the same bytes per operation as in the run before it, and the tagged-build run that followed on the same candidate had 12.2 ms for that class. The same command passed on a rerun (run `d1e748a9-9db3-473d-baa7-5d2c8f52f5f0`, 26.1 ms) and in the final run. Two alternating runs of `TestFindLatency` on the base and on the final candidate, in the final run, gave 10.3 and 10.6 ms at the median with 12.2 and 12.7 ms at most for the base, and 10.2 and 10.3 ms with 11.7 and 14.0 ms for the candidate, with 4,795,7xx bytes per operation in all four. The class returns from the raw view and runs none of the code this task adds but the header. Concluded: load on the host during that one run. Not profiled further.

**Verification on 2027-01-01.** Same host and settings, captured execution, on the final candidate, whose tracked patch and new files were the same at the start and at the end of the run (tracked `cd0750c02590` against `4d88b0d`, new files `28c14a4f5fe6`, run `8c4cf365-e947-4293-9e6c-81aeda0c845e`): `go test -count=1 -tags fts5 ./internal/vault/tui` and `go test -count=1 -tags fts5,glamour ./internal/vault/tui` passed. `go vet` was clean for `./internal/vault/... ./cmd/capy` with `-tags fts5` and for the TUI with `-tags fts5,glamour`. `go build ./...` was clean for both tag sets and `git diff --check` was clean. The whole TUI package passed `go test -race -count=1 -tags fts5,glamour`, and `go test -race -count=1 -tags fts5 -run 'Nav|Jump|Header|SearchOpenedDetail|GroupToggle|Conversation|Pan|Layout|Reflow|Conceal|Viewer|AppFind|Reader|Progress|Refiltered|ToolGroup|Edits|Tools'` passed. The latency checks passed in both builds. The same commands passed on the candidate the reviews read (run `aef9aef6-9521-46c5-845a-4f609cc7fefb`) and, but for the one latency class above, on the candidate after the first corrections (run `8b2fbadb-9a00-46d5-93ab-f5f7b2b8fba5`). Not run: the tests of `./internal/vault` and `./cmd/capy`, which this task does not change, the full repository suite, macOS and a real terminal. The header's right edge, the mark on a prompt's border and a clamped last page were seen through `View` only. No archive, index, export or MCP path changed, and `go.mod` did not change.

What the new tests hold, by subtask:

- **15.1.** `TestNavIndex`, `TestViewerPromptJumps` (preamble, identical and consecutive prompts, a queued prompt, both directions around the ends, from a target, from its first row, from inside a turn), `TestViewerEditJumps` (focus, enter, back, the outcome without hunks, `]` beside the jumps, a focus scrolled out of sight), `TestViewerEditJumpsFollowDisplayOrder` (a Codex call displayed below an edit), `TestViewerEditJumpsRevealHiddenEdits` (to and from an eventless Codex patch and a failed one with `d` off), `TestViewerEditJumpReachesHiddenOutcomes` (every recorded outcome, each tool mode), `TestViewerJumpsWithoutTargets`, `TestViewerSearchOpenedDetailHasNoTurns`, `TestAppJumpKeysAreTextInEditors`.
- **15.2.** `TestViewerHeaderPosition` and the header rows of `TestConversationMockup`, `TestViewerPromptJumpsOnTheLastPage` and `TestViewerEditJumpsOnTheLastPage` (several targets on a clamped page, the counter, the mark, enter, `j`, `G`, `k`), `TestViewerJumpClearsCommittedFind`, `TestViewerJumpOverridesPendingClear`, `TestViewerJumpCancelsPendingSearch`, `TestViewerEditJumpFromFindFocusesAtOnce`, `TestViewerJumpFromFindKeepsTheFocus`, `TestViewerJumpRetiresTheSearchReveal`, `TestViewerJumpStartsFromThePaintedRow`, `TestViewerJumpHeldThroughReflow` (a held reflow, a jump, `G` and a scroll during it, a shorter window, a cancelled draft, a frame the reader returned to), `TestViewerGroupToggleGivesUpTheTarget`, `TestJumpMarkEscapesControlSequences`.
- **15.3.** The cases above, and `TestAppJumpSurvivesChildReturn`: a Codex child session without a prompt, the parent's target after the return at the same and at another width, and a Claude sidecar with its own turn.

**Faults.** Faults were injected one at a time into the changed production lines, in a copy of the tree under `/tmp`, against the new tests in the FTS5 build. The first round ran under capture (run `63441816-50a9-4011-aa42-245b22d20551`), the others outside it. Of 57 faults in the first candidate 47 made a test fail, 3 did not compile and 7 survived. Five survivors led to tests: a pending fuzzy selection, a target standing over plain rows, a search-opened detail, a focus moved without a scroll and a search after a jump. One led to simpler code, a reset of the targets in `clearFindAt` that nothing could observe. Rounds of 15 and 7 more, with the compiling forms, led to three more assertions (progress rounded down, a search error that a jump ends, a title with no room), to the removal of a `!m.ready` guard in `jump` and to the first two survivors below. Of 30 faults in the corrections after the reviews, 26 made a test fail and one did not compile. Two survivors led to assertions on what leaving a search leaves in the controller. Three survivors remain and change nothing a caller can see:

- The early return of `jumpFrom` for a scope without a target of the kind: the loop finds none either. It saves the pass.
- `max(2, …)` before the reader's place in `header`: the room worked out for the title already leaves two cells. It holds only if the two width measures ever disagreed on a title.
- Measuring `below` in `jumpFrom` from the window's offset instead of the first painted row: an element is concealed whole, so the first painted row of the next one is never below its own first row.

**Formatting.** `gofmt -l internal/vault/tui` still lists `visibility_test.go` for the `hiddenFindMessages` literal alone, as [Task 8](#task-8-expand-a-group) records. This task does not edit that file.

**Reviews on 2027-01-01.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of one candidate (patch `6ffc39ad4ade`: five production files, of which `navigation.go` is new, and four test files, with `navigation_test.go` new), before any correction. Backend: clink, the only one available. PAL had no API provider. Claude authored the task, so Codex is independent of the author and the internal reviewer agents stood for Claude. Codex's provider is assumed from the shipped client name. `agy` was not installed and `gemini` is retired. Codex returned its file reads for criteria and targets in every conversation. Reviewers read source and attributed every test result to the implementing run. The behavior and security reviews were dispatched while the quality reviewers were still reading their copies, and corrections started once all six had been dispatched. The go profile has checklists for the code review only.

| Review | Claude role | Codex, first candidate | Codex, corrected candidate |
| --- | --- | --- | --- |
| Code quality | COMMENT, three P3 | REQUEST_CHANGES, four P2 | REQUEST_CHANGES: three resolved, one in part, three more P2 and one P3 |
| Behavior | COMMENT, one P3 | REQUEST_CHANGES, five P2 | REQUEST_CHANGES: five resolved, two more P2 |
| Security and privacy | APPROVE | REQUEST_CHANGES, one inherited P2 | Not repeated. Two evidence requests answered in the same conversation, verdict unchanged |

Findings, with the parent's check against the source and what was done. Each correction is held by a test that fails without it.

1. **A jump from a search left plain rows on screen while its normal rows were prepared (Codex quality and behavior, four P2 between them).** Confirmed in source. In that state enter opened the marker that had the focus before the search instead of the edit the jump reached, a scroll was undone when the rows arrived, and esc removed the pending edit's reveal. Corrected by removing the state: `leaveFind` puts the normal rows back on the key. `TestViewerEditJumpFromFindFocusesAtOnce` and `TestViewerJumpOverridesPendingClear`.
2. **A jump started from a row the window no longer painted (Codex quality and behavior, P2).** Confirmed: under a pending filter `jumpFrom` read the raw offset. Corrected: the first painted row. `TestViewerJumpStartsFromThePaintedRow`.
3. **`G` on a clamped page kept the target, so a reflow landed on the prompt and not on the end (Codex quality and behavior, P2).** Confirmed. Corrected: `g` and `G` always give the target up. A key that cannot move the window otherwise still leaves it standing.
4. **The first-jump timings stopped before View and checked the target afterwards (Codex quality and behavior, P2).** Confirmed against the [protocol](implementation.md#interactive-checks). Corrected, and on the follow-up's word the check also reads the painted row of the target and the search classes are one Update and one View.
5. **Enter on a group header under a clamped target moved the header out of its row (Claude quality, P3).** Confirmed by the arithmetic of `landOnGoal`. Corrected: the toggle gives the target up. `TestViewerGroupToggleGivesUpTheTarget`.
6. **`goTo` relied on its caller for the tool-detail rule (Claude quality, P3).** Corrected: the guard is in `goTo`, which Task 16's outline will call.
7. **Two definitions of scroll progress (Claude quality, P3).** Corrected: `ScrollPercent` returns whole percent and the header uses it.
8. **The header dropped the project before the session ID (Claude behavior, P3), and a 12-cell title floor dropped the reader's place at 40 columns while rows were laid out (Codex behavior, as a challenge).** Corrected: the order and the floors above.
9. **Found in the corrections by the Codex follow-ups, both fixed.** Leaving a search went through the normal rows the search had kept, and where those were of an earlier filter the marker focus was lost or moved to a group header (quality and behavior, P2). The focus is now carried from the rows on screen to the final rows (`TestViewerJumpFromFindKeepsTheFocus`). A search's reveal survived a prompt jump while its text was still in the window (behavior, P2): a jump now replaces the frame's reveal (`TestViewerJumpRetiresTheSearchReveal`, both completion orders). Neither Codex conversation saw these two corrections. They were verified directly by those tests and by faults in their lines.
10. **Plain find rows escape with their own code (Codex security, inherited P2).** The one finding of that review. Already an [open decision](#open-decisions) under Task 24, where the new occurrence is recorded. Not changed.
11. **The platform label is not escaped (both security reviews, as an inherited question without a finding).** The store validates the platform on write and a merge resolves or rejects it, as the supplied source showed. Recorded under [Open decisions](#open-decisions).

No finding was P0 or P1, so nothing was indexed as `kk:review-findings`. No finding is corroborated by a Claude role and Codex together. The Codex quality and behavior reviews share a provider and count as one. One test pattern was indexed: `kk:test-patterns:capy:vault-tui-jump-from-find-states`.

**Evidence requests.** Codex quality and behavior asked for the latency drivers and received `find_bench_test.go` and `find_lifecycle_bench_test.go` with the follow-up. Codex security asked for `Platform.DisplayName` with the platform validation and for the Markdown validation, received `platform.go`, numbered excerpts of `store.go` and `merge.go`, `render_glamour.go` and `markdown_blocks.go`, and reported both settled: no supported path stores a platform outside the closed set, and every styled row is validated before it is kept, clipped or painted. The Claude quality and behavior roles asked for the results of the full run on the candidate they read: it passed (run `aef9aef6-9521-46c5-845a-4f609cc7fefb`), and they were not resumed for it. The Claude behavior role asked whether a user message can carry `Parts`: it cannot, as [Task 14](#task-14-style-the-conversation) established from `transcript_inputs.go`.

**Declined or deferred on 2027-01-01.**

- **`G` on a transcript that fits its window, before a reflow to rows that need scrolling, lands at the start (Codex quality P2, attributed as inherited by both Codex reviews).** [Task 11](#task-11-reflow-without-blocking-navigation) decided that a transcript that fits its window has no last page. Before this task the same key ended the same way. Owner: unassigned. Next action: keep the reader's wish for an end across a pending reflow if the maintainer wants it. Verified by a held reflow from rows that fit.
- **A focused marker the reader could see wins over the last page when a reflow applies (Codex behavior, noted as inherited).** Task 11's recorded rule. Not changed.
- **The allocations of the two search classes of `TestReaderTurnLatency` include committing the search (Codex quality, P3).** Labelled in the test and above. Not separated.
- **A hostile platform value and a rule under the header:** see the open decisions of Task 24 and the note under Task 16.
- **The ten decisions above** wait for the maintainer. None blocks a later task.

**Known limits and follow-up, 2027-01-01.** Follow-up for later tasks is recorded in those tasks: [Task 16](#task-16-browse-prompts-and-help), [Task 17](#task-17-ship-markdown-by-default), [Task 18](#task-18-verify-the-keyboard-reader), [Task 20](#task-20-activate-mouse-targets), [Task 21](#task-21-copy-displayed-selections) and [Open decisions](#open-decisions) under Task 24.

- **Not measured.** Retained heap with the index, multi-megabyte sessions and macOS. Owner: whoever implements Task 18.
- **Not seen on a screen.** The header's right edge, the mark on a prompt's border and a clamped last page. Owner: whoever implements Task 18. Verified by its real-terminal observations.
- **Not documented yet.** `docs/reference/vault.md` and `docs/architecture.md` do not describe the four keys or the header: the [plan](implementation.md#18-verify-the-keyboard-reader) documents the keyboard reader in Task 18, where the note is.

**Completion, 2027-01-01.** Subtasks 15.1 to 15.3 are done as code and tests, with the three reviews and their verified corrections above. This is no release and needs no migration. The changes are uncommitted on top of `4d88b0d`.

## Task 16. Browse prompts and help

- **Status:** done
- **Depends on:** Task 15
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Browse prompts and help](implementation.md#16-browse-prompts-and-help)

- [x] 16.1 Implement `outline.go` using `find_fuzzy.go` and the picker window conventions. Browse all prompts on empty input. Match full prompts, keep chronological turn numbers and handle accept or cancel without stale selection.
- [x] 16.2 Route input through `app.go`, including `o` and `?`. Add scrollable contextual help and a compact footer in `viewer.go`.
- [x] 16.3 Test truncated and duplicate prompts, overlay resize, narrow and monochrome terminals, action keys during input and cancelling above an active find.

### Carried from earlier tasks

- **From Task 8, 2026-12-23.** Help must name the three tool modes and say that enter on a group header opens or closes the group. The help line already reads `]/[ marker · enter open` whenever a header exists. Owner: whoever implements Task 16. Verified by its help tests.
- **From Task 9, 2026-12-23.** Help must name `d` and say that a hidden edit stays within reach of search. The key is bound in every viewer frame, also where the help line shows no hint for it: a transcript without an edit, and an opened tool detail. Owner: whoever implements Task 16. Verified by its help tests.
- **From Task 10, 2026-12-23.** Help must name `p` and `T`. `T` has no hint on the help line anywhere, so help is the only place the reader learns of it until then. Say that `p` hides the prose of progress notes alone and that a hidden note stays within reach of search. Owner: whoever implements Task 16. Verified by its help tests.
- **From Task 12, 2026-12-24.** Help must name `m`: it switches prose between rendered Markdown and its plain source, sets the mode for the return when pressed during a search, and does nothing in a tool detail. An overlay that takes printable keys must take `m` as text, as the query, the picker and the rename editor do (`TestAppProgressPreference`). Owner: whoever implements Task 16. Verified by its help tests.
- **From Task 13, 2026-12-24.** Help must name `h`, `l` and `0`: they move every code block and table on screen that the window cannot hold, one cell at a time and each to its own end, and `0` puts them back. Say that `‹` and `›` mark text beyond the window, that a search and the plain mode wrap everything and have nothing to pan, and that a message with code or a table inside a list or a quote is shown as its source. The help line names the keys only where the window shows such a region (`overflows`). An overlay that takes printable keys must take `h`, `l` and `0` as text, as a search draft does (`TestViewerFramesKeepTheirOffsets`). Owner: whoever implements Task 16. Verified by its help tests.
- **From Task 14, 2026-12-25.** Help must explain what the reader paints beside the text: `●` starts an answer and `·` a progress note, a prompt stands in a box with its time, and the time of an assistant message ends the first row it shows, prose or call, only where the text leaves two cells before it and never on a code block or table the window cannot hold (corrected 2027-01-01: the time was on the cue's row alone). `T` hides the time in both places. The help line is unchanged: its hints are joined by ` · ` and `m` follows the filter hints, where the [mock-up](design.md#what-the-reader-sees) separates them by blanks and ends in `? help`. The compact footer and the rule above it belong here (see the note under [Task 15](#task-15-jump-by-turn-and-edit)). An overlay drawn over the conversation must not rely on a row's bytes for what is on screen: borders, cues and times are painted in `paintRow`. Owner: whoever implements Task 16. Verified by its help tests and by the footer rows of `TestConversationMockup`.
- **From Task 15, 2027-01-01.** The outline's prompts are `viewerTargetFrame.targets.prompts` (`navigation.go`): canonical message indices in order, so a prompt's turn number is its position plus one, and identical prompts stay distinct. Accepting a row is `goTo(jumpTarget{kind: jumpPrompt, message: …})`, which already leaves a committed search on the key (`leaveFind`), replaces the frame's reveal, keeps the marker focus and does nothing in a tool detail. The turn the outline starts on is `turn()`: the target of the reader's last jump while it stands, otherwise the top row, and zero for the preamble. Esc must bring back the frame's `goal` with the rest of the opening state. An overlay that takes printable keys must take `{`, `}`, `(` and `)` as text, as a search draft, the picker and the rename editor do (`TestAppJumpKeysAreTextInEditors`). Help must name the four keys: both pairs wrap, a jump starts from the last target or else from the top row, the target is given up by a scroll that moves the window, by `g` and `G` always, by `]`/`[` and by enter on a group header, `(` and `)` show a hidden edit until the next jump, until the reader scrolls it away or until they press `d`, and none of them acts in a tool detail, also one a search opened. Help must also say what the header's right edge shows (`Turn 7/24 · 32%`, `Preamble`, the progress alone without prompts) and that `╭▶` marks the prompt a jump reached where the last page holds it below the first row. The help line names none of these keys: decide that with the compact footer. The rules under the header and above the footer are still not drawn: they would take two rows from both the normal view and the plain find view (`viewportHeight`). Decide them with the footer. Owner: whoever implements Task 16. Verified by its outline and help tests.

### Execution context

2027-01-01 · Started at `446a2083749a149cc34bc254eb14f42f82f268ac` with Tasks 1–15 complete and no staged, unstaged or untracked changes. `o` and `?` were bound to nothing in the reader, and the help line listed up to fifteen keys, most of them cut off in an ordinary window.

**Observed on 2027-01-01.** With the production change in place and before any test was touched, 12 tests of the tagged build failed (run `0911802c-cd51-4c14-b46e-e7d6c9c27caa`). Each asserted the text of the old help line: its ` · ` between hints, or `e rename` and `ctrl+g project` in it. They now expect the separator of the mock-up, and the two keys in the help. `TestConversationMockup` compares the whole footer at both sizes. No other assertion changed.

The final candidate works as follows.

- **Overlay** (`overlay.go`). The outline and the help are one state of the viewer (`viewerModel.overlay`). An open overlay is painted in place of the frame and takes every key but ctrl+c, which the root handles first (`takesKeys`). Any other message, a mouse event among them, is dropped. Worker results, resizes and status lines still reach the frame behind it.
- **Esc restores by construction.** Nothing an overlay does changes the frame, so there is no snapshot: closing it shows the same rows, search, reveal and jump target.
- **Outline** (`outline.go`). `o` lists the prompts of the transcript with their turn numbers, starting on the reader's turn or on the first prompt from the preamble. Typing keeps the prompts whose full text matches (`matchFindFuzzy`, 256 characters), in order. The highlight stays on the prompt the reader chose while the query lists it, otherwise on the next one listed or the last, and returns to it when the query is erased. Arrows, ctrl+p, ctrl+n and the page keys move it. Enter closes the outline and jumps (`goTo`), which ends a search. A list without rows says `no prompts` or `no matches` and accepts nothing. A tool detail has no outline.
- **Filtered on the key.** The filter runs on Update, so the rows always belong to the query beside them. That is how obsolete results are never accepted: there are none.
- **Preview.** The start of the prompt on one line, at most 1 KiB of it read, through `terminal.EscapeField`.
- **Small windows.** The query has the first claim, then one prompt, then the footer, then the header (`outlineRows`). A narrow window shortens the editor's prompt and then drops the counter (`outlineInput`).
- **Help.** `?` lists the keys and signs of the frame on screen: a transcript, a search or a tool detail, and only what the build binds. Each toggle shows its state. It scrolls with the reader's own keys, and esc or `?` closes it. Below 50 columns each text stands under its key.
- **Footer** (`helpLine`). The toggles that change rows, the pan hint where it applies, what a detail returns to, `/ find`, `o prompts`, the marker keys, `q back` and `? help`, three blanks apart. A row that cannot hold them drops the actions first, then the toggles from the last, and keeps `? help`. The label of a search names `? help` before the hints a narrow window cuts.
- **First painted row.** `turn()` now counts from the first row the window paints (`topRow`), as `jumpFrom` did. The two differ only while a filter change waits for the worker during a search.

**Carried notes, discharged on 2027-01-01.** The help names the three tool modes and the group header (Task 8), `d` (Task 9), `p` and `T` (Task 10), `m` (Task 12), `h`, `l`, `0`, the cues and the source fallback (Task 13), the cues, the box and the time (Task 14), and the four jump keys, the header and `╭▶` (Task 15). `TestHelpFollowsTheFrame` checks each key in each kind of frame. Every printable key is text in the outline (`TestAppOverlaysOwnTheKeys`).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Status of each: proposed, not accepted by the maintainer.

1. **No rules under the header and above the footer,** which the [mock-up](design.md#what-the-reader-sees) draws and Tasks 14 and 15 left open. They take two rows from the normal view and the plain find view at every size, and a rule directly above the border of a prompt reads as a double line. Smallest alternative: draw them from a height of 24 rows on.
2. **Esc after a step that was still pending.** `n` pressed just before `o` delivers behind the outline, and esc shows the occurrence it reached: what the reader would see had they not opened the outline. The design says esc "restores the opening state, including any search". Codex reads that as the occurrence before the step and holds it at P2. Smallest alternative: cancel the step when the outline opens, which loses the reader's key. `TestOutlineOverPendingSearchStep` pins the present behavior.
3. **The filter is synchronous,** where the plan speaks of pending filtering. On the local archives the largest prompt has 60 KB. The 100 ms limit would be reached at about 30 MB of ASCII or 7 MB of Cyrillic prompts in one session, and ctrl+c waits for the key in progress. The Claude quality and security roles note it at P3. Smallest alternative: filter in the worker above a size.
4. **The footer names a few actions** where the window has room. The mock-up shows the toggles and `? help` alone.
5. **The keys do nothing in a tool detail,** as the jump keys do there. Its help says so.

**Timings on 2027-01-01.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, synthetic keys, GOMAXPROCS=2, 100×30, frozen fixtures with unchanged digests, 100 samples per class through root Update and View, on the final candidate. `TestReaderOverlayLatency` is new. Every sample checks a state only its own key can produce: the highlighted turn and its painted row, the number of prompts listed against a plain scan, the jump's target, or the first row of the help.

| Class and build | Median ms | p95 ms | Max ms | Bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Open the outline, Claude, FTS5 | 0.203 | 0.884 | 1.757 | 1130814 |
| Move the highlight, Claude, FTS5 | 0.184 | 0.715 | 0.817 | 998986 |
| Type a character, Claude, FTS5 | 0.221 | 0.637 | 0.843 | 1042731 |
| Open and accept, Claude, FTS5 | 0.635 | 1.037 | 1.223 | 2135042 |
| Open the help, Claude, FTS5 | 0.251 | 0.641 | 0.839 | 1016685 |
| Scroll the help, Claude, FTS5 | 0.483 | 0.996 | 1.177 | 1081983 |
| Open the outline, Codex, FTS5 | 0.201 | 0.886 | 1.316 | 1129968 |
| Move the highlight, Codex, FTS5 | 0.184 | 0.673 | 1.156 | 998967 |
| Type a character, Codex, FTS5 | 0.214 | 0.689 | 0.889 | 1041801 |
| Open and accept, Codex, FTS5 | 0.620 | 1.003 | 1.264 | 2132858 |
| Open the help, Codex, FTS5 | 0.250 | 0.679 | 1.076 | 1016684 |
| Scroll the help, Codex, FTS5 | 0.483 | 1.055 | 1.187 | 1081961 |
| Open the outline, Claude, Glamour | 0.202 | 0.928 | 1.357 | 1130794 |
| Move the highlight, Claude, Glamour | 0.184 | 0.504 | 0.668 | 998968 |
| Type a character, Claude, Glamour | 0.224 | 0.624 | 0.850 | 1042711 |
| Open and accept, Claude, Glamour | 0.487 | 1.233 | 1.507 | 2132829 |
| Open the help, Claude, Glamour | 0.264 | 0.643 | 0.818 | 1021273 |
| Scroll the help, Claude, Glamour | 0.538 | 1.176 | 1.268 | 1095815 |
| Open the outline, Codex, Glamour | 0.214 | 0.592 | 0.975 | 1129981 |
| Move the highlight, Codex, Glamour | 0.186 | 0.666 | 0.924 | 998947 |
| Type a character, Codex, Glamour | 0.213 | 0.622 | 0.890 | 1041777 |
| Open and accept, Codex, Glamour | 0.514 | 1.089 | 1.247 | 2130766 |
| Open the help, Codex, Glamour | 0.268 | 0.909 | 1.038 | 1021297 |
| Scroll the help, Codex, Glamour | 0.542 | 1.166 | 1.396 | 1095804 |

The outline opens on the key in these, so accepting includes opening it. Every 100 ms check of the whole protocol (`TestReader…Latency`, `TestFindLatency`) passed in both builds. The largest of the limited classes was 31.383 ms (FTS5, `open/result-detail`) and 31.666 ms (Glamour, `fuzzy/edit0/1`), both existing classes. No run of the base was made, so the existing classes are not compared with Task 15. Not measured: retained heap, multi-megabyte sessions, macOS and a real terminal.

**Verification on 2027-01-01.** Same host, on the final candidate (`82d4bb2d6866`, the SHA-256 prefix of the patch of `internal` followed by the three new files, unchanged from start to end). The whole TUI package passed in both builds (927 results, no failure, 32 opt-in skips) and again in both builds under the race detector (927, none). `go vet` was clean for `./internal/vault/... ./cmd/capy` with `-tags fts5` and for the TUI with `-tags fts5,glamour`, `go build ./...` for both tag sets, and `git diff --check`. `gofmt -l` lists `visibility_test.go` alone, as [Task 8](#task-8-expand-a-group) records. The suites ran as shards of one compiled test binary per build, outside capture. Not run: the tests of `./internal/vault` and `./cmd/capy`, which this task does not change, the full repository suite, macOS and a real terminal. `go.mod` did not change, and no archive, index, export or MCP path did.

What the new tests hold, by subtask:

- **16.1.** `TestOutlineListsEveryPrompt`, `TestOutlineWindowFollowsTheHighlight`, `TestOutlineFiltersFullPrompts`, `TestOutlineKeepsTheChoice`, `TestOutlineWithoutRows`, `TestOutlineFilterCancelled`, `TestOutlineQueryInput`, `TestPromptPreview`, `TestOutlineBelongsToTheTranscript`, and the outline cases of `TestViewerJumpStartsFromThePaintedRow`.
- **16.2.** `TestAppOverlaysOwnTheKeys`, `TestHelpFollowsTheFrame`, `TestHelpScrolls`, `TestFooterKeepsTheHelpKey` and the footers of `TestConversationMockup`.
- **16.3.** `TestOutlineOverCommittedFind`, `TestOutlineOverPendingSearchStep`, `TestOutlineResize`, `TestOutlineInASmallWindow`, `TestOutlineFitsEveryWindow` and `TestHelpFitsEveryWindow`, the last two at every size with the 16-color palette and without styling, with a hostile title and prompt.

**Faults.** Faults were injected one at a time into the changed production lines, in scratch worktrees. Of 47 in the first candidate 32 made a test fail, 5 did not compile and 10 survived. Two survivors led to tests (the width of the query, a tool result's footer), two to simpler code, two are held by tests outside the selection that ran and now also by `TestOutlineQueryInput`, and four change nothing a caller can see. A second round of 13 left two: a trim of leading blanks no decoder leaves in a prompt, which was removed, and the explicit drop of other messages, which the key handlers would ignore anyway. All 16 faults in the corrections after the reviews made a test fail.

**Reviews on 2027-01-01.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on the same checked copies of one candidate (patch `0c14b902a539`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, `agy` was not installed and `gemini` is retired. All six were dispatched together and read frozen copies. Codex returned its file reads for criteria and targets. Reviewers read source and attributed every test result to the implementing run.

| Review | Claude role | Codex |
| --- | --- | --- |
| Code quality | COMMENT, four P3 | REQUEST_CHANGES, three P2 and two P3 |
| Behavior | COMMENT, three P3 | REQUEST_CHANGES, three P2 and two P3 |
| Security and privacy | COMMENT, one P3 and one inherited P3 | REQUEST_CHANGES for two inherited P2, one P3 and one inherited P3 |

Findings, with the parent's check against the source. Each correction is held by a test that fails without it.

1. **The outline opened on the turn before the one on screen (Codex quality and behavior, P2).** Confirmed: with a filter change pending during a search, `turn()` read the window's offset and not the first painted row. Corrected in `turn()`, which the header shares.
2. **A narrow outline hid the query (Codex quality P2, behavior P3).** Confirmed: at 20 columns the prompt and the counter left no cell for it. Corrected, also for windows of two and three rows, which accepted a prompt they did not show.
3. **Help that was not true of its frame (Claude behavior P3, Codex quality P3 and behavior P2 and P3).** Confirmed for the turn counter during a search, `n` and `N` after a fuzzy selection, esc while such a selection is being prepared, where a cleared search returns to, marker keys and hidden text in a tool detail, and the conditions of a time. Corrected.
4. **The outline's header could name a tool detail (Claude behavior P3, Codex security P3).** Confirmed for a step that opens one behind the outline. Corrected: the title is taken when the outline opens.
5. **Latency samples that an unchanged frame could pass (Codex quality P2, behavior as a note).** Confirmed for moving, filtering and scrolling. Corrected, and the timings above are from the corrected check.
6. **`? help` was the first thing a narrow search label lost (both behavior reviews, as a note).** Corrected.
7. **Positional literals and the order the footer's ranks rely on (Claude quality P3).** Keyed fields and a comment.
8. **Only ASCII was measured (Claude quality P3).** Cyrillic added to the benchmark.

Findings 3 and 4 are supported by a Claude role and by Codex. No finding was P0 or P1, so nothing was indexed as `kk:review-findings`. No review was repeated: each correction is the one its reviewer asked for or a narrower one and stays in the paths the reviews traced.

**Evidence requests.** Codex security asked for the clipboard, rendering and widget source, received it and settled all three requests. Production copy still goes to a verified stderr alone. The requests of the other reviewers (the latency drivers, `tasks.md`, the restore and resume consumers, the renderer builds) were not supplied, and no verdict depended on them. The Claude quality role asked whether the default build can lay out a wide region: it cannot, as `TestViewerWithoutWideRowsDoesNotPan` holds.

**Declined or deferred on 2027-01-01.**

- **Esc after a pending step, and the synchronous filter.** Decisions 2 and 3 above.
- **A check that the accepted prompt belongs to the frame (Claude quality P3, unreachable today by its own account).** The overlay takes every key, so no frame of another transcript can replace the one behind it. Not added.
- **A preview that is blank for a prompt with 1 KiB of leading blanks (Claude quality P3).** Both decoders trim a prompt. Not changed.
- **The rename and project editor, and the filter's selectivity.** [Open decisions](#open-decisions) under Task 24.
- **Find rows escape with their own code (Codex security, inherited P3).** Already an open decision there.

**Known limits and follow-up, 2027-01-01.** Follow-up for later tasks is recorded in those tasks: [Task 17](#task-17-ship-markdown-by-default), [Task 18](#task-18-verify-the-keyboard-reader), [Task 19](#task-19-route-wheel-events), [Task 20](#task-20-activate-mouse-targets), [Task 22](#task-22-extend-a-drag-beyond-the-viewport) and [Open decisions](#open-decisions) under Task 24.

**Completion, 2027-01-01.** Subtasks 16.1 to 16.3 are done as code and tests, with the three reviews and their verified corrections above. This is no release and needs no migration. The changes are uncommitted on top of `446a208`.

## Task 17. Ship Markdown by default

- **Status:** done
- **Depends on:** Task 8, Task 13, Task 14, Task 16
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Ship Markdown by default](implementation.md#17-ship-markdown-by-default)

- [x] 17.1 Retain and compare plain and tagged binaries before switching defaults. Include [generated hooks](implementation.md#startup-comparison).
- [x] 17.2 Consolidate runtime rendering in the regular FTS5 build. Preserve both renderer test sets, terminal checks and the Markdown benchmark. Update `Makefile`, `go.mod` commentary and the CI linkage guard.
- [x] 17.3 Verify the issue's table, Mermaid source and heading plus a list in the release binary. Check role exclusions, fallback, terminal escaping and `m`.
- [x] 17.4 Cross all tool modes with `d` and `p`. Check grouped calls around hidden edits, search and jumps to hidden outcomes, manual expansions and same-width returns.

### Carried from earlier tasks

- **From Task 3, 2026-12-22. Fence heuristics.** A line scan cannot resolve list structure. Two inherited cases still promote inside code: an opener indented four or more columns at the top level followed by a real fence, and a nested opener closed at a shallower indent. Neither has observed input. Owner: unassigned. Next action: when Task 17 links the Markdown parser by default, decide paragraph boundaries from its block structure or keep the scan. Verified by a `TestProseBoundary` case for each.
- **From Task 9, 2026-12-23. For 17.4.** Already covered in `edits_test.go`, in both builds: the three tool modes with edits shown and hidden on a Claude and a Codex session, A → edit → B with the edit hidden in each mode, a search for call B in grouped mode, and search, a global result, enter, back and whole-detail copy on an eventless Codex patch, a failed patch beside its call and output and every recorded outcome, in each tool mode. Still for 17.4: `p` crossed with these, `(` and `)`, the rendered return view after a hit in B, and two manually expanded groups around a hidden edit. Owner: whoever implements Task 17.
- **From Task 10, 2026-12-23. For 17.4.** Already covered in `progress_test.go`, in both builds: the three tool modes with progress shown and hidden, two groups around hidden commentary each opened alone, a hit in a hidden note with clear, scroll and a group toggled elsewhere, a global result on a commentary line, and the reveal retired once an open group and `p` show all of it. Still for 17.4: `p` crossed with `d` on one transcript, which needs a Codex session with commentary, calls and an edit between them. `TestSubduedCoversStyledMarkdown` runs in the tagged build only and moves to the default build with the renderer. Owner: whoever implements Task 17.
- **From Task 12, 2026-12-24.** `canRenderMarkdown` is a constant per build (`render_default.go`, `render_glamour.go`): it gates the `m` key in `Model.updateView`, the help hint and `TestReaderModeLatency`. Remove it with the build constraint. `TestAppRenderingModeNeedsRenderer` (`render_default_test.go`) goes with the default build's one mode, and the two branches of `TestLayoutPlainMode` become one. `layouts_glamour_test.go` and the `list_dark` case of `BenchmarkReaderMarkdownLayout` run in the tagged build only and move to the default build with the renderer. The full `m` round trip asked for here is `TestAppRenderingMode`. Owner: whoever implements Task 17.
- **From Task 13, 2026-12-24.** `markdown_blocks.go` is in the tagged build and imports goldmark and chroma directly: `go.mod` lists both as direct requirements, at the versions glamour pinned, and the linkage guard in CI still looks for glamour symbols only. `wide_glamour_test.go` and the dark-style helpers of `layouts_glamour_test.go` run in the tagged build and move with the renderer. `TestReaderPanLatency` skips where `canRenderMarkdown` is false, and `TestViewerWithoutWideRowsDoesNotPan` has a branch for the build that wraps everything: both go with the constant. `pan.go` and its tests are in both builds already. For 17.3: the reader draws the issue's table from its cells at every width, and its code block keeps its lines. Two [open decisions](#open-decisions) from Task 13 weigh more once every release renders Markdown: table cells show their Markdown source, and the parser's cost for a sparse table is not bounded. Settle both before the default changes. Owner: whoever implements Task 17.
- **From Task 14, 2026-12-25.** The renderer's style is made from the reader's styles (`Styles.markdownLook`, `markdownLook.config` in `render_glamour.go`), which imports `glamour/ansi` and `glamour/styles`: both move with the renderer, and the linkage guard should know them. `glamour.WithAutoStyle` is gone, so the renderer no longer asks the terminal for its background and follows `NO_COLOR` and a redirected output through lipgloss, as the rest of the reader does. `conversation_glamour_test.go` runs in the tagged build only and moves to the default build with the renderer. `TestRenderBody_DefaultIsLipglossOnly` goes with the default build's one path. `proseGutter` (`conversation.go`) and `markdownMargin` are one number: the margin of rendered Markdown is the gutter the reader paints cues in. For 17.3: check the issue's table, Mermaid source and heading under the styled look, whose headings keep their `#` marks. Owner: whoever implements Task 17.
- **From Task 15, 2027-01-01. For 17.4.** Already covered in `navigation_test.go`, in both builds: `(` and `)` to every recorded outcome with edits hidden, in each tool mode, with enter and the detail (`TestViewerEditJumpReachesHiddenOutcomes`), to and from an eventless Codex patch and a failed one, with enter, back, the reader's scroll and `d` (`TestViewerEditJumpsRevealHiddenEdits`), and from a committed search (`TestViewerJumpClearsCommittedFind`). Still for 17.4: the jumps crossed with `p` hidden and with two manually expanded groups around a hidden edit. Owner: whoever implements Task 17.
- **From Task 16, 2027-01-01.** Two more places follow `canRenderMarkdown`: the help lists `m`, `h`, `l`, `0` and the section on wide code only where `canRenderMarkdown` is true (`helpSections`), and the footer shows `m Markdown` under the same constant (`helpLine`). Remove both conditions with it. `TestConversationMockup`, `TestFooterKeepsTheHelpKey` and `TestHelpFollowsTheFrame` branch on the constant too. For 17.4: the outline accepts through `goTo`, so the jump cases cover it. Owner: whoever implements Task 17.

### Execution context

2027-01-02 · Started at `bdc6f8656857a69f49dab756c0f87ea197142873` with Tasks 1–16 complete and no staged, unstaged or untracked changes. The standard build showed prose as plain text and only `-tags glamour` rendered Markdown.

**Decided by the maintainer on 2027-01-02,** before the edits each of them covers.

1. **Table cells render their inline markup** from the parsed nodes, in every table, also one that pans. This replaces the escaped source in cells and the design's rule for a table that overflows. `design.md` and `implementation.md` say so.
2. **A limit of 65,536 table cells** for one message, estimated before parsing. A message above it is its escaped source.
3. **Slow prose is recorded and decided later.** See [Open decisions](#open-decisions). No limit was added for it.

The final candidate works as follows.

- **One build.** `render_default.go`, its test, `canRenderMarkdown` and the build constraints are gone. `bodyRows` alone decides what is rendered: prose at a measured width. `make build-glamour` is an alias of `make build`, and the `glamour` tag selects nothing. The CI job `markdown` checks that the release's tags link glamour, goldmark and chroma and that the alias builds the same bytes. No required check named the old job (GitHub API, 2027-01-02).
- **Cells** (`cellReader`, `cellRuns`, `cellInk` in `markdown_blocks.go`). Emphasis, strikethrough and code take the reader's styles, and their Markdown marks where the terminal takes none. A link is its text and destination, also a reference link. Escaped pipes lose their backslash. Inline HTML, a link to a place in the same document and a bare URL are shown once, as written. Columns are measured on what is drawn.
- **Cell limit** (`tableCells`). Each line after a possible delimiter row counts for the widest one above it since the last blank line. Header cells are not counted: the parser makes no more of them than the source writes or the row declares.
- **Destinations in cells** share the 1 MiB budget of reference definitions (`cellDestinations`, `maxDefinitionCopies`). Above it the message is its source with its table lines whole.
- **HTML outside code and tables** makes a message its escaped source, with code and table lines whole. Glamour drops tags and comments without a trace: `Vec<String>` read `Vec`. Observed, counts only, in the maintainer's archives: at most 2,301 of 7,498 user messages and 618 of 56,192 assistant messages hold such a tag. They were counted in the raw records, and the decoder removes Claude's own command tags before the reader sees a prompt. This uses the fallback the [plan](implementation.md#document-boundaries) gives for what the renderer cannot preserve. Decided by the implementing agent, open to the maintainer. Alternative: escape inline tags and render the rest, which needs a second parse and offsets for the literal fallback.
- **References joined by markup** (`joinsControl`). Glamour decodes the text inside a strikethrough as one string, so `~~&#**27;**[8m…~~` produced a real escape sequence and the transcript could style or conceal text. Inherited from the tagged build and reproduced. Such a message is now its escaped source. OSC sequences were already rejected.
- **Prose boundaries** keep the line scan of Task 3. Deciding them from the parser would bring goldmark into `internal/vault` for two inputs nobody has seen: no message with more than one text part was found in local archives.

**Carried notes, discharged on 2027-01-02.** Every branch on `canRenderMarkdown` and every tagged test file moved to the one build (Tasks 10, 12, 13, 14 and 16). `go.mod` names why goldmark and chroma are direct. The two open decisions of Task 13 are settled. For 17.4 see `modes_test.go` below.

**Release binary on 2027-01-02.** Built with the flags of `release.yml` and opened on a synthetic vault in tmux (`tmux-256color`), at 100×48 and 60×48: heading with a list, a table with marks, code, a link and a struck cell, Mermaid source, highlighted Go, literal and encoded controls shown as text, a sparse table above the limit as source, `h`/`l`/`0`, an `m` round trip with an identical screen, `t` full with tool output left literal, search and return, and `NO_COLOR`. This is a terminal emulator and no desktop terminal.

**Startup on 2027-01-02.** Linux amd64, Intel i7-11800H, Go 1.27.5, `-trimpath`, three rounds of 30 per path, alternating order, one synthetic project with installed Claude and Codex hooks. Plain and tagged are the base revision. Answers and exit statuses were identical in every path.

| Path | Plain ms by round | Tagged ms by round | Candidate ms by round |
| --- | --- | --- | --- |
| version | 2.84, 2.79, 2.75 | 12.19, 11.94, 11.96 | 12.02, 11.87, 11.89 |
| claude direct | 3.05, 2.93, 2.89 | 12.33, 12.08, 12.10 | 12.36, 12.03, 12.04 |
| codex direct | 3.41, 3.48, 3.62 | 12.58, 12.87, 13.40 | 12.67, 12.76, 13.62 |
| claude generated | 5.04, 4.96, 4.91 | 14.78, 14.68, 14.70 | 15.04, 14.78, 15.11 |
| codex generated | 4.96, 5.46, 5.01 | 14.24, 15.18, 14.54 | 14.27, 15.12, 14.54 |

Sizes: 29,516,096, 39,531,752 and 39,558,144 bytes. SHA-256 of the plain and tagged references: `43aa32a68a97…` and `535b7d426b05…`. They are not kept in the repository. To rebuild them: `CGO_ENABLED=1 go build -trimpath -tags fts5[,glamour] -ldflags "-X github.com/serpro69/capy/internal/version.Version=v0.0.0-probe" ./cmd/capy/` in a checkout of `bdc6f86`. The increase of 9 to 10 ms is within the accepted 9.5 ms (version) and 11.6–11.9 ms (hooks). Initialization tracing attributes 4.0 ms to chroma's styles and 3.6 ms to its lexers. Not measured: macOS.

**Timings on 2027-01-02.** Same host, GOMAXPROCS=2, 100×30, each build alone on the machine, base built with the tag.

| Class | Base median / p95 / max ms | Candidate median / p95 / max ms |
| --- | --- | --- |
| First frame of an opening, Claude | 20.6 / 22.9 / 24.7 | 20.4 / 21.2 / 23.0 |
| Completed opening, Claude | 109.3 / 113.7 / 118.7 | 107.7 / 111.2 / 114.1 |
| Completed opening, Codex | 99.5 / 112.9 / 145.6 | 101.6 / 104.2 / 107.7 |
| Completed resize, Claude | 87.6 / 93.1 / 96.7 | 88.0 / 89.7 / 93.7 |
| Completed `m` to Markdown, Claude | 88.4 / 94.5 / 97.7 | 88.4 / 92.4 / 99.9 |
| Pan one cell | 0.4 / 0.9 / 1.8 | 0.4 / 0.9 / 1.8 |

Every 100 ms check of the protocol passed in both (182 classes each). The largest limited class took 35.8 ms in the candidate (`fuzzy/rapid-final`) and 34.4 ms in the base (`open/first-frame`). Completed layouts run in the worker and have no limit. Retained heap after ten rounds of filters, modes and widths was below that of the opening (4.1 and 3.9 MB). A table with one cell of 64 KiB over 1,000 rows, ten times: 44 ms against 43 ms and 24.0 against 19.9 MB allocated, for reading the nodes of each cell twice.

An earlier run of both builds side by side, with reviews running, failed the 100 ms gate in fuzzy search for both (base up to 309 ms, candidate up to 309 ms). It is not used.

**Verification on 2027-01-02.** On the final candidate the TUI package passed (518 tests, 2,240 results with subtests, no failure, 16 opt-in skips) and again under the race detector. `go vet -tags fts5 ./...`, `git diff --check` and `go mod tidy -diff` were clean. The vault and TUI tests of `./cmd/capy` passed on the candidate before the review fixes and the TUI, show, list and search ones again after them. `./internal/vault` has one failure, `TestCodexCanary`: a local Codex rollout of 2026-12-10 ends in a torn line. The test and that package are unchanged from the base. Two probes outside the repository: 300,000 generated documents never had more table cells than `tableCells` counts, and 250,000 with hostile fragments never styled the screen. Not run: the full repository suite, the CI workflow and macOS.

What the tests hold, by subtask:

- **17.2.** All former tagged tests and `BenchmarkReaderMarkdownLayout` in the standard build, `TestTableCellsShowTheirMarkup`, `TestTableCellCopiesNoTextAgain`, `TestSparseTablesAreNotParsed`, `TestTableCellsCoversEveryTable`, `TestTableDestinationsAreBounded`.
- **17.3.** `TestJoinedReferencesStayInert`, `TestHTMLIsNotDropped`, and the release binary above.
- **17.4.** `modes_test.go`: the twelve combinations of `t`, `d` and `p` in two orders (`TestReaderFiltersAreIndependent`), a hit in call B in the plain view and after the return, also in a window of one row, and jumps to both edits with enter, copy and back (`TestReaderSearchAndJumpsInEveryMode`), two open groups around a hidden edit (`TestReaderOpenGroupsAroundHiddenEdit`), and a return at the same width with changed preferences (`TestReaderReturnsWithChangedFilters`). No production change was needed for them.

**Reviews on 2027-01-02.** Each of the three reviews ran an isolated Claude role and a fresh Codex conversation through clink on one frozen candidate (patch `85b66503040d`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, `agy` was not installed and `gemini` is retired. A first Codex request did not start because its working directory was no Git repository. Codex returned its file reads for criteria and targets. Reviewers read source and ran nothing.

| Review | Claude role | Codex |
| --- | --- | --- |
| Code quality | COMMENT, one P2 and four P3 | REQUEST_CHANGES, one P1, four P2 and two P3 |
| Behavior | COMMENT, three P3 | REQUEST_CHANGES, one P1, two P2 and one P3 |
| Security and privacy | COMMENT, one P2 | REQUEST_CHANGES, two P1, one P2 and one P3 |

Findings, with the parent's check. Each correction is held by a test.

1. **References in cells multiplied a long destination (all three Codex reviews at P1, Claude security at P2).** Corroborated and reproduced: 36 KB of source became 67 MB of rows. Introduced by this task. Corrected with the existing definitions budget: 1 ms and 1 MiB.
2. **One-column tables were not counted (all three Codex reviews, P2).** Confirmed against the accepted rule, without amplification. Corrected.
3. **References joined inside a strikethrough (Codex quality and security, as an open question).** Reproduced as a real bypass. Corrected.
4. **The search test could not see a wrong landing (Codex quality and behavior, P2).** Confirmed. A window of one row was added and passed without a production change.
5. **Runs joining into one grapheme without styling were measured apart (Codex quality, P2).** Confirmed by reading. Corrected.
6. **Links without text ran together (Codex security, P3).** Corrected.
7. **Rendered prose drops HTML (Claude behavior, P3).** Reproduced and raised by the counts above. Corrected.
8. **Regenerated definitions were parsed without the cell limit (Claude quality, as a question).** Link references are read before tables, so no bypass was shown. The check is one line and was added.
9. **CI step name, stale wording, a long comment, the second dispatch check and the header cells missing from the wording (both, P3).** Corrected.

**Corrections were checked directly,** by the tests and probes above, and no review was repeated: each is the one a reviewer asked for, or uses a fallback that the reviews traced.

**Deferred on 2027-01-02.** The renderer's and the parser's own superlinear cases, which Codex quality and security and Claude quality and security raise at P1 and P2, by the maintainer's decision: [Open decisions](#open-decisions). Those two Codex reviews and the quality role's P2 stay open on that point. Explicit `permissions` for the CI jobs `check` and `markdown` (inherited, P3, both security reviews): not changed, no failure observed. Follow-up for documentation is under [Task 18](#task-18-verify-the-keyboard-reader).

**Completion, 2027-01-02.** Subtasks 17.1 to 17.4 are done as code and tests. This is no release: macOS startup and the CI run are still to be seen, and the full documentation belongs to Task 18. Archives need no migration.

## Task 18. Verify the keyboard reader

- **Status:** done
- **Depends on:** Task 17
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Verify the keyboard reader](implementation.md#18-verify-the-keyboard-reader)

- [x] 18.1 Run the keyboard classes and compare the release candidate to the retained baseline. Record interaction, first-frame, live resize, allocation, startup and suite results.
- [x] 18.2 Update build and keyboard documentation. Confirm the keyboard reader works with native selection and mouse capture off.
- [x] 18.3 (not triggered: no independent release was decided) If shipping the keyboard reader independently, follow [24.1–24.7](#task-24-final-verification) for the keyboard scope only. Review Tasks 1–17 while Task 18 is in progress and record the results here. Keep Task 24 pending and the feature in WIP until the mouse milestone is complete.

### Carried from earlier tasks

- **From Task 5, 2026-12-22.** `docs/reference/vault.md` does not yet describe `s`, the hidden default or the reveal. Describe `s` as a reading filter: hidden text stays in search, the raw view and exports.
- **From Task 6, 2026-12-22.** Document that a global result on a collapsed result opens its detail and that back returns to its marker. Describe the behavior as implemented. The multi-result case stays an [open decision](#open-decisions) until Task 24.
- **From Task 7, 2026-12-22.** `docs/reference/vault.md` still describes call summaries, results and the `exec · input` and `apply_patch · output` markers as always shown. Document `t`, the hidden default and what counts as tool activity. Hidden text stays in search, the raw view and exports. Describe the reveals: a hit shows one hidden call or result in place until the reader leaves its message, a global result shows everything recorded on its line, and the frame behind a search-opened detail keeps that marker. An opened detail ignores the preferences, and `t` pressed inside one changes the preference without a hint there.
- **From Task 8, 2026-12-23.** Document grouped mode in `docs/reference/vault.md`: the cycle hidden, grouped, full, the header text and its categories by tool name, enter on a header, that a frame remembers its open groups through the cycle, that a hit inside a closed group shows only its own element, and that `c` on a header copies nothing. Add the group toggle to the recorded keyboard classes.
- **From Task 9, 2026-12-23.** Document `d` in `docs/reference/vault.md`: edit markers are shown at opening, `d` hides and shows them independently of `t`, and what counts as an edit is the decoded evidence, never a tool name. A hidden edit stays in search, the raw view and exports. A hit inside one opens its detail, a global result on its line does too, and the frame behind that detail shows the marker until the reader leaves it. An opened detail ignores the preference, and `d` pressed inside one changes it without a hint there. A hidden edit still separates two tool groups. Say that `d` is a reading filter and no way to keep text out of reach: search, an opened detail and `c` on it still give the whole edit. The Claude security reviewer of Task 9 asked for that sentence and the Codex one lists the same residual risk. Add the edit filter to the recorded keyboard classes (`TestReaderEditsLatency`).
- **From Task 10, 2026-12-23.** Document `p` and `T` in `docs/reference/vault.md`. Progress is a Codex assistant message recorded with the phase `commentary`, 42% of the assistant messages in the maintainer's archives. It is shown dimmed at opening. `p` hides its prose alone: its calls follow `t`, and Claude records no phase. A hidden note stays in search, the raw view and exports. A hit inside one shows that run of prose in place until the reader leaves it, and a global result shows everything recorded on its line. The recorded time of an entry stands in its heading as local HH:MM, `T` hides and shows it, and a record without a time shows none. Like `d`, `p` is a reading filter and no way to keep text out of reach. Add both toggles to the recorded keyboard classes (`TestReaderProgressLatency`).
- **From Task 11, 2026-12-24.** Document in `docs/reference/vault.md` that an opening shows the filtered conversation at once and renders Markdown afterwards, that a width change keeps the rows clipped under `laying out…` until the new ones arrive, and what `layout failed` and `Markdown failed · N as plain text` mean. `docs/architecture.md` says that a return from the raw view rewraps the transcript if the terminal changed size, and names the build seam, `renderMarkdownBody` since this task, without saying where it runs: describe draft and final layouts, `ensureLayout` and the one worker per frame. Record `TestReaderReflowLatency` with the keyboard classes: first frame and completed layout of an opening and of a resize, and the keys under a held worker. Not measured in Task 11: retained heap after repeated resizes and nested returns, multi-megabyte prose, the large fence opened and resized through the root, macOS and a real terminal. The [protocol](implementation.md#layout-and-memory) asks for the first three.
- **From Task 12, 2026-12-24.** Document `m` in `docs/reference/vault.md`: it switches user and assistant prose between rendered Markdown and plain text, for the whole invocation. The rows stay under `laying out…` until the other mode arrives. Pressed during a search it changes nothing on screen and sets the mode for the return. Tool output, diffs, markers and system text are the same in both modes. A renderer failure is tried again after a round trip through the plain mode. `docs/architecture.md`: one set of rows per element (`bodyForm`), rows kept for hidden elements until the width or the mode changes, and padding removed from rendered rows. Record `TestReaderModeLatency` and `TestReaderRetainedHeap` with the keyboard classes. Measured in Task 12: retained heap of the open reader over ten rounds of filters, both modes and two widths, on the 10,000-line workload, and release after nested returns by weak references. Still not measured: multi-megabyte prose, the large fence opened and resized through the root, retained heap after nested returns in bytes, macOS and a real terminal, where the styled padding and its removal were seen only through a dark-theme renderer in tests.
- **From Task 13, 2026-12-25.** Document in `docs/reference/vault.md`: a code block keeps one row for each line and a table keeps every cell, at any width. `h` and `l` move the ones the window cannot hold by one cell, each to its own end, `0` puts them back, and `‹` and `›` mark text beyond the window. A table shows the source of its cells, aligned, at every width: emphasis marks, the backticks of a code span and a link as written, unless the [open decision](#open-decisions) changes that. A code block above 1,024 lines or 64 KiB is shown without highlighting, and so is every block in a terminal without colors. A message with a code block or a table inside a list or a quote is shown as its source. A search and the plain mode wrap everything and have nothing to pan. `docs/architecture.md`: the structure pass before rendering (`planMarkdown`), the reader's own highlighting (`highlightedRows`) and table drawing (`tableRows`), regions recorded with the rows (`wideSpan`), blanks held as lengths (`gap`) and offsets that belong to a frame's rows. Record `TestReaderPanLatency` and its workload (`readerWideFixture`) with the keyboard classes. Measured in Task 13: the completed layout of the frozen Claude fixture took 100.1 ms at the median against 98.4 ms at the base, in the worker, for reading the structure of each message that can hold a block (a resize 84.2 against 81.7 ms, Codex 95.3 against 92.7 and 78.9 against 76.2). A pan took 0.26 ms at the median and 1.07 ms at most on the wide workload. In the layout benchmark the table workload fell from 119.8 to 19.8 ms and from 8.581 to 1.233 row bytes per source byte, and one fence of 10,000 lines from 611.9 ms and 4.39 GB allocated to 11.6 ms and 6.9 MB. Still not measured: multi-megabyte prose, retained heap with regions after nested returns, highlighting in the repository's benchmark, which runs without a terminal, macOS and a real terminal, where the cues, a panned highlighted block and a table drawn from its cells were seen only through `View` and forced styles in tests.
- **From Task 14, 2026-12-25.** Document the look in `docs/reference/vault.md`: a prompt stands in a box whose top border carries `You`, a queued note and the time. An assistant message has no heading: `●` starts an answer and `·` a progress note, which is also dim, and the time ends the first row the message shows, its prose or a call that leads it, where the text leaves room (corrected 2027-01-01). A code block or a table that starts an answer pans behind the cue, which stays. A message whose Markdown lays out nothing, such as an empty code block, is shown as its source. Edits, launches and tool groups follow the message they belong to without a blank row, and a blank row separates blocks. Tool results and system messages keep their `▌` headings, and system text is dim. The plain find view keeps a heading for every message. Colors are the terminal's own 16, no background is set and ordinary text has the terminal's foreground, so the look follows a light or a dark theme. Without colors (`NO_COLOR`, a redirected output) the borders, the cues, heading marks, emphasis marks and backticks carry the structure. `docs/architecture.md` says that assistant headings use `Platform.DisplayName()`: that now holds for the plain find view and `capy vault show`, and the viewer's header names the platform. Describe the gutter (`proseGutter`), `arrange` and `paintRow` there. Not seen on a screen in Task 14: the look was checked through `View` with forced 16-color styling and with none. A light theme, a dark theme and a terminal without colors were not looked at, nor glyph widths in a terminal that draws `●` two cells wide. Record those observations with the real-terminal checks. Timings of Task 14 are in its Execution context: painting a frame costs more than at its base, within the limit.
- **From Task 15, 2027-01-01.** Document in `docs/reference/vault.md`: `{` and `}` go to the previous and the next prompt and `(` and `)` to the previous and the next recorded edit, each around the ends. A jump puts its target on the first row, or as near as the last page allows, and the next jump goes on from it until the reader scrolls or moves the marker focus. An edit jump focuses the edit's marker, so enter opens it, and shows an edit that `d` hid until the reader scrolls it away or presses `d`. A jump from a committed search clears the search. The keys do nothing in a tool detail, and where the transcript has no prompt or no edit. The header ends in the reader's place: `Turn 7/24 · 32%`, `Preamble` before the first prompt, and the progress alone for a transcript without prompts and for a tool detail. After a jump the counter names the target's turn, and `╭▶` marks a prompt the last page holds below the first row. A header that cannot hold everything cuts the title to 24 cells, then drops the session ID, then the parent of a child session, then the project, cuts the title to 8 cells, and then drops the platform and last the reader's place. `docs/architecture.md`: the per-scope target index (`navIndex`), the frame's `goal`, `landOnGoal` in `withLayout`, and `leaveFind`, which puts the normal rows back on the key of a jump without waiting for the worker. Record `TestReaderTurnLatency` with the keyboard classes: prompt and edit jumps in both directions, jumps that move a reveal, and jumps from a committed search. Measured in Task 15: a jump took 0.2 ms at the median and one that moves a hidden edit's reveal 1.4 to 3.0 ms, on the 10,000-line workload. Not seen on a screen: the header's right edge, the mark on a prompt's border and a clamped last page were checked through `View` only. Record those with the real-terminal checks.
- **From Task 16, 2027-01-01.** Document in `docs/reference/vault.md`: `o` lists the prompts of the transcript with their turn numbers, starting on the reader's turn. Typing filters them by a fuzzy match of the whole prompt and keeps their order, enter jumps and ends a search, and esc leaves everything as it was. A tool detail has no outline. `?` opens the help, which lists the keys and signs of the frame on screen with the state of each toggle and scrolls with the reader's own keys. Esc or `?` closes it. The footer now holds the toggles, a few actions and `? help`. The keys it no longer names are in the help: `ctrl+f`, `v`, `e`, `ctrl+g`, `r`, `R`, `c`, `j`/`k` and `g`/`G`. Update any text there that quotes the earlier help line. `docs/architecture.md`: an overlay (`overlay.go`) stands over the frame, takes every key and changes nothing behind it, so closing it restores nothing. Record `TestReaderOverlayLatency` with the keyboard classes. Measured in Task 16: an outline key took 0.2 ms at the median, a help key 0.3 to 0.6 ms and accepting a prompt 0.5 to 0.7 ms. The filter runs on Update and reads about 300 MB of ASCII or 68 MB of Cyrillic prompt text a second (`BenchmarkOutlineFilter`). Not seen on a screen: both overlays were checked through `View` only, with 16 colors and with none. Record them with the real-terminal checks.
- **From Task 17, 2027-01-02.** The notes above that speak of two builds, `canRenderMarkdown`, the build seam or a tagged build describe what was: every build renders Markdown and `make build-glamour` is an alias. Correct two of them when writing `docs/reference/vault.md`. From Task 13: a table cell shows its inline markup, not its source. A link is its text and destination, an image reads `Image: alt → destination`, and HTML in a cell stands as written. Without colors emphasis and code keep their marks. And messages shown as their source now include one with HTML tags or comments outside code and tables, one whose tables could take more than 65,536 cells below their headers, one whose references would add more than 1 MiB of destinations to its tables, and one that encodes a control character. `README.md`, `AGENTS.md`, `docs/architecture.md` and `vault.md` have only the statements Task 17 made false corrected. Startup is measured on Linux only: macOS, and the first run of the CI job `markdown`, are still to be recorded. Seen in tmux, not in a desktop terminal: the styled reader, panned tables and `NO_COLOR`.

### Execution context

2027-01-02 · Started at `0ca88e8994cdff8db9e4172e7703f091ef7ba1d0` with Tasks 1–17 complete and no staged, unstaged or untracked changes. No production Go code changed: this task adds measurements and documentation.

**Scope.** The keyboard reader is not being shipped on its own here, so the feature-wide reviews of 18.3 were not run. They are due when the maintainer decides to release before the mouse milestone, and in [Task 24](#task-24-final-verification) otherwise.

**Interactions, 2027-01-02.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, GOMAXPROCS=2, 100×30, synthetic keys, `CAPY_FIND_BENCH=1`. The base is `301ff39` with the harness of `02d526f`. It can run 88 of the 182 classes: the search protocol and marker focus. Fixture digests are the pinned ones of [Task 1](#task-1-paint-marker-focus-on-visible-rows) and `9051d89a2814…` for the wide workload.

| Attempt | Base | Candidate |
| --- | --- | --- |
| Round 1, slowest limited class | passed, 31.4 ms | passed, 52.8 ms (`fuzzy/edit0/1`) |
| Round 2, slowest limited class | passed, 33.5 ms | **failed**, 264.5 ms (`open/first-frame`, Codex) |
| Round 3, slowest limited class | — | passed, 67.7 ms (`fence/first-frame`, 10,000 lines) |

Round 2 is a missed limit under load. Its other timings rose up to nine times in the same minutes, its allocations did not change, and a Kotlin build of another project started on the host within that round. The class took 24.2 to 36.2 ms at most in rounds 1 and 3.

| Class, median ms by round | Base | Candidate |
| --- | --- | --- |
| Marker focus, Claude / Codex | 2.3, 2.4 / 2.3, 2.2 | 0.3, 0.2 / 0.2, 0.2 |
| Find, first projection | 14.0, 13.6 | 11.6, 10.9 |
| Find, selected match after a resize | 14.1, 13.7 | 11.2, 11.6 |
| Find, next match | 0.3, 0.3 | 0.4, 0.3 |
| Fuzzy picker, one letter | 29.0, 28.8 | 32.7, 38.0 (round 2 under load) |

| Recorded without a limit, median ms, rounds 1 and 3 | Claude | Codex |
| --- | --- | --- |
| Opening, first frame (limited) | 21.0, 21.8 | 20.1, 21.2 |
| Opening, completed layout | 108.7, 116.3 | 101.9, 107.2 |
| Live resize, first frame (limited) | 0.4, 0.4 | 0.5, 0.4 |
| Live resize, completed layout | 90.4, 98.5 | 83.8, 87.1 |
| `m` to Markdown, completed layout | 89.9, 97.4 | 83.3, 90.0 |

An interaction allocates more than at the base: a search step 1.6 MB against 0.5 MB, and a frame about 0.8 MB, for painting the styled rows. Retained heap after ten rounds of filters, modes and widths was below that of the opening (4.1 and 3.9 MB).

**The cases that were still unmeasured** (`reader_large_bench_test.go`).

| Case, 2027-01-02 | Median / slowest ms | Allocated |
| --- | --- | --- |
| Code block of 5,000 lines: first frame (limited) | 22.8 / 24.3 | 27.5 MB |
| Code block of 10,000 lines: first frame (limited) | 45.6 / 50.0 | 54.0 MB |
| Completed opening, 5,000 and 10,000 lines | 28.2 / 29.4 and 56.5 / 59.4 | 33.8 and 66.7 MB |
| First frame of a resize from 100 to 80 columns, 10,000 lines (limited) | 0.4 / 1.5 | 1.1 MB |
| Completed resize, 5,000 and 10,000 lines | 6.2 / 7.6 and 12.2 / 14.1 | 7.7 and 14.1 MB |
| Pan, and leaving while the layout is pending, 10,000 lines (limited) | 0.4 / 1.2 and 0.2 / 0.4 | |
| 4.2 MB session of prose in 400 answers: first frame | 195 / 204 | 232 MB |
| The same: completed opening and completed resize | 1,950 / 1,963 and 1,590 / 1,600 | 1.39 and 1.13 GB |
| The same: scroll while the layout is pending, and leaving (limited) | 0.4 / 1.5 and 0.2 / 0.6 | |

Twice the code allocates 1.97 times as much for an opening and 1.83 times for a resize, so the quadratic cost of the renderer's own code blocks is gone: no code reaches it. The first and the last line of code, the end of a line by panning and the prose around the block were checked at both widths. Retained heap ended below that of the opening after ten rounds of two widths and two modes on the prose (18.0 MB opened), and after ten rounds of a child, a grandchild and a tool detail opened, resized and left (3.7 MB opened).

The first frame of the 4.2 MB session is above 100 ms. The limit is set for the 10,000-line workload and the [protocol](implementation.md#interactive-checks) records an opening's first view apart from it. It is decoding and the plain layout on Update, and grows with the session.

An attempt with the corrected tests at a host load near 70 failed twice: the first frame of 10,000 lines took 160 ms at most, and a prose layout passed the ten-second watchdog the harness then had. The table is the next attempt, on a quiet host.

**Startup, sizes and the layout benchmark** are those of [Task 17](#task-17-ship-markdown-by-default): the production code is the same. The release binary has the same size, 39,558,144 bytes.

**CI on 2027-01-02,** pull request #178 at `0ca88e8`. The job `markdown` passed on its first run, and so did the Linux execution proof. So did the macOS job, which had failed on the two commits before in `internal/execution` and `internal/runstore`, in another test each time. It builds the binary and runs no test of the reader. `check` runs the whole suite under the race detector and failed only on `TestMergedArtifactsAreIdempotent`, which fails on `master` too and is a [known baseline failure](review-resolution.md#verification-of-the-two-live-fixes).

**Repository checks on 2027-01-02.** `go vet -tags fts5 ./...` and `git diff --check` were clean. `gofmt -l` lists only the literal in `visibility_test.go` that [Task 8](#task-8-expand-a-group) records.

- **Full suite, FTS5.** The TUI package passed. Six tests of `./cmd/capy`, `./internal/runstore` and `./internal/server` failed in the run, which shared the host with race suites and another project's build. All six passed on their own afterwards, and the three packages passed whole under the race detector. This task changes no code they run. `TestMergedArtifactsAreIdempotent` and `TestCodexCanary` failed as at the base: generated settings that drifted, and a local Codex rollout of 2026-12-10 that ends in a torn line.
- **Race detector.** Every package passed but the same two tests. The first run of `./internal/vault` timed out after twenty minutes inside the canary, which walks the maintainer's own rollouts. Its other 468 tests then passed in two shards. The TUI package passed in four shards, and its search and reader tests again after the review corrections.
- **One unbroken passing run of the whole suite was not obtained.**

**Quality benchmark.** No retrieval or context-reduction metric differs from the feature base (`qualstat`, `HEAD.json` of the base against the branch).

**Release binary in tmux on 2027-01-02** (`tmux` 3.2a, 100×30 to 100×40 and 40×9), on synthetic Claude and Codex archives imported into a synthetic vault. Seen as documented: the opening without tools, `t` in three modes, `d`, `p`, `T`, `m`, a panned table, `(` to an edit that `d` hides with enter and back, the prompt list with a filter and a jump, the help, a hidden call and a hidden result found in place and hidden again after leaving, a collapsed result opened by a local and by a global search with its marker on return, the raw view, `NO_COLOR` without any color sequence, and copy refused with stderr redirected, which stayed empty. tmux reported no mouse mode in any of them, so native selection stays with the terminal.

**Documentation.** `docs/reference/vault.md` has the new section “Read a conversation” and a corrected search section. `docs/architecture.md` has “Conversation reader”, and its older statements on row joining, headings, caches and new marker kinds were corrected. `README.md` names the main keys. `AGENTS.md` already described the build. This discharges the carried documentation notes of Tasks 5 to 17.

**Review on 2027-01-02.** Code quality, isolated: one Claude role and one fresh Codex conversation through clink, on one frozen candidate (patch `44aa5d9d35af`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, `agy` was not installed and `gemini` is retired. Codex returned its file reads. Reviewers ran nothing. Behavior and security reviews were skipped: no outcome, state, access or data flow of the product changed.

| Reviewer | Verdict | Findings |
| --- | --- | --- |
| Claude role | COMMENT | twelve P3 |
| Codex | REQUEST_CHANGES | five P2 and three P3 |

Neither found a defect in the product. The parent confirmed the findings in source and corrected all of them.

1. **The fence test had no limit on the first frame of a resize, did not look at the last line of code and checked the block at one width only** (Codex, P2). Corrected.
2. **The prose rounds did not check the mode and width they reached** (both). Corrected for every step.
3. **Leaving a pending layout was timed on a model whose layout an earlier sample had cancelled** (Codex, P2). Each sample now has its own opening, and the layout must report its cancellation.
4. **The hang watchdog of ten seconds is close to a layout of megabytes** (Claude, P3). It failed under load during this task. It is a minute now, for every class. The 100 ms limits are unchanged.
5. **Heap growth was compared with the second round, the renderer hook had no positive control, and the allocation ratio was loose** (Claude, P3). Corrected.
6. **Statements that did not match the source:** exports as complete, a global result on a record the viewer omits, the two reference budgets, the cache keys, what ends a tool group, plain text that wraps code, and who applies the highlighting limits (both). Corrected.

The corrections were checked directly against the source and by running the corrected tests. No review was repeated: each is what a reviewer asked for, in tests and documentation.

**Not verified.** macOS, a desktop terminal and the maintainer's own sessions. Follow-up is under [Task 23](#task-23-verify-terminal-delivery-and-document-controls).

**Completion, 2027-01-02.** 18.1 and 18.2 are done. The condition of 18.3 does not apply yet, see Scope. This is no release.

## Task 19. Route wheel events

- **Status:** done
- **Depends on:** Task 18
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Route wheel events](implementation.md#19-route-wheel-events)

- [x] 19.1 Wire `--no-mouse` through `cmd/capy/vault.go`, `runVaultTUI` and `app.go`. Exercise cell motion through the options seam, reserving default activation for Task 22.
- [x] 19.2 Route wheel events to the active pane through existing scroll paths. Window global results in `search.go` for both keyboard and wheel movement. This fixes an existing keyboard defect and may land before the mouse milestone. Keep the outline cursor visible.
- [x] 19.3 Verify list, search, show and raw behavior with capture enabled and disabled, including editor and modal isolation.

### Carried from earlier tasks

- **From Task 16, 2027-01-01.** An open overlay drops every message that is no key (`updateOverlay`), so a wheel event does nothing there and never reaches the frame behind it (`TestAppOverlaysOwnTheKeys`). Route the wheel to the overlay: the outline moves its highlight (`updateOutline`) and the help its first row (`helpViewport`, `helpTop`). Owner: whoever implements Task 19. Verified by a wheel step over each overlay that leaves the frame behind it unchanged.

### Execution context

2027-01-02 · Started at `abab0c611d583d969f0d5f3367f3ab9febcf1c61` with Tasks 1–18 complete and no staged, unstaged or untracked changes. The viewer already had a wheel step of three rows, which nothing sent. The list and the global results ignored a wheel event, an overlay dropped it, and it reached the screen behind an open rename or project editor. Global results were always painted from the first one.

**Scope.** Reporting stays off: no invocation asks the terminal for mouse events until [Task 22](#task-22-extend-a-drag-beyond-the-viewport). What a release gains from this task is the window over the global results and the flag.

The final candidate works as follows.

- **Options** (`app.go`). `Options.NoMouse` carries `--no-mouse`, which `list`, `search` and `show` declare and `runVaultTUI` reads. `programOptions` adds cell motion only where its `capture` argument is set and `NoMouse` is not. `Run` passes the constant `captureMouse`, which is false. Tests pass true. Bubble Tea turns reporting off again with the rest of its teardown.
- **One wheel step is three rows** (`mouse.go`, `wheelStep`): three rows of text, three results, prompts or picker lines, and one session in the list, which is three rows high. A horizontal step, a shifted one, a click and a drag do nothing yet.
- **Where a step goes** (`updateMouse`, `viewerModel.wheel`). To the screen on top: the list, also while its finder is edited, the global results, the raw view, the transcript or a committed search, the fuzzy picker, the outline or the help. It takes the path of that screen's own arrow keys, so a scroll in the reader retires a reveal and gives up a jump target as before.
- **What stops it.** The editor of a title or project stops it over every screen, also while the edit is saved. A search draft holds the transcript where its matches put it. The deletion review scrolls its preview once it is ready and does nothing while it prepares or deletes.
- **Global results** (`search.go`). A window over the results follows the highlight, with `pickWindow` as in the picker and the outline. Keys, wheel, new results, a refresh and every change of size end in `window()`. At the base the highlight left the screen after the last visible row, and enter opened a result the reader could not see.

**Carried note, discharged on 2027-01-02.** The wheel moves the highlight of the outline and the first row of the help, and the frame behind them stays as it was (`TestWheelInTheViewer`).

**Decided by the implementing agent, open to the maintainer.** The plan does not settle these. Status of each: proposed, not accepted by the maintainer.

1. **Three rows a step also for a highlight,** so a wheel passes over two results of three. The arrows reach each. Smallest alternative: one line a step in the results, the picker and the outline.
2. **Nothing moves during a search draft,** where the arrows do nothing either.
3. **The deletion preview scrolls.** The plan asks only that clicks behind it are blocked. Many terminals turn the wheel into arrow keys in a full-screen program, so its preview scrolls today and would stop with capture.
4. **`--no-mouse` is listed in the command help now,** where it changes nothing until Task 22. Its text, “with --tui, leave the mouse to the terminal”, holds either way. Smallest alternative: hide the flag until then.

**Verification on 2027-01-02.** Linux amd64, Intel i7-11800H, Go 1.27.5, CGO, synthetic keys, on the final candidate. The whole TUI package passed (532 tests) and again under the race detector, both in parallel processes, outside capture. So did the 57 tests of `./cmd/capy` that name the vault, the TUI or deletion. `go vet -tags fts5 ./...` and `git diff --check` were clean. `gofmt -l` lists in the two packages only the literal in `visibility_test.go` that [Task 8](#task-8-expand-a-group) records and `cmd/capy/recovery_view_test.go`, which this task does not touch.

- **19.1.** `TestVaultTUINoMouse` (the flag through each command to the options), `TestProgramMouseReporting` (the sequences a program writes for each screen, with capture on, opted out and as released).
- **19.2.** `TestSearchResultsWindowFollowsTheSelection`, `TestSearchResultsWindowAfterNewResults`, `TestSearchResultsWindowOpensTheHighlightedResult`, `TestWheelMovesTheList`, `TestWheelScrollsRaw`, `TestWheelInTheViewer`. The results tests failed before the change, for keys as for the wheel.
- **19.3.** `TestWheelStopsAtTheMetadataEditor`, `TestWheelInTheDeletionReview`, `TestOtherMouseEventsDoNothing`.
- **Faults.** Of 25 faults injected one at a time, 24 made a test fail. The last, a wheel step taken on release, led to a case. They were run before the corrections below.
- **In tmux** (3.2a, 110×14, synthetic archives, before the corrections below). The candidate asked for no mouse mode in `list`, `search` and `show`. A scratch build with `captureMouse` set asked for it, and not with `--no-mouse`. With it, wheel reports scrolled each screen, the raw view and the outline, left an open editor and a draft alone, and the terminal had its mouse back after ctrl+c.
- **Timings,** 100×30, GOMAXPROCS=2, frozen fixtures, 100 samples a class (`TestReaderWheelLatency`, new). A step over the transcript, the outline and the help took 0.2, 0.2 and 0.4 ms at the median and 1.4 ms at most on both platforms, against a limit of 100 ms. The other search classes passed on the candidate before the corrections.

Not run: the full repository suite, the quality benchmark (no retrieval code changed), macOS and a desktop terminal.

**Reviews on 2027-01-02.** Quality and behavior, each with an isolated Claude role and a fresh Codex conversation through clink, on one frozen candidate (patch `fe1dc6f39a59`). Claude authored the task, so Codex is independent of the author. Its provider is assumed from the shipped client name. PAL had no API provider, `agy` was not installed and `gemini` is retired. All four were dispatched together. Codex returned its file reads. Reviewers ran nothing. The security review was skipped: mouse reporting stays off, and a wheel step carries no text and reaches no copy, session lookup, action or deletion.

| Review | Claude role | Codex |
| --- | --- | --- |
| Code quality | COMMENT, six P3 | COMMENT, one P2 and one P3 |
| Behavior | COMMENT, one P3 | APPROVE |

None found a defect in the product. Checked against the source:

1. **The results test claimed a status row it never set, and never pressed enter** (all but the Codex behavior review, which asked for the second). Confirmed and corrected.
2. **The help scrolled in two places, `listModel.step` took zero for a step down, the latency check skipped wide rows, a comment wrapped badly** (Claude quality, P3). Corrected.
3. **`NoMouse` does not drop a mouse event that arrives anyway** (Codex quality P2, Claude quality as a note). Declined: a terminal sends none unless it is asked, none was observed, and a filter would be a new guarantee. Carried to [Task 21](#task-21-copy-displayed-selections), where an event can copy.
4. **The raw view and the deletion preview are scrolled from the root, and the error of `GetBool` is dropped** (Claude quality, P3). Declined: their keys do the same there, and the flag is read as `--tui` is.

The corrections were checked directly by the tests above and no review was repeated. Nothing was indexed as `kk:review-findings`.

**Inherited, not changed.** Two defects of the global results are under [Open decisions](#open-decisions).

**Completion, 2027-01-02.** Subtasks 19.1 to 19.3 are done. This is no release and needs no migration.

## Task 20. Activate mouse targets

- **Status:** pending
- **Depends on:** Task 19
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Activate mouse targets](implementation.md#20-activate-mouse-targets)

- [ ] 20.1 In `app.go` and `viewer.go`, translate visible coordinates into marker and outline identities. Reuse keyboard actions only on stationary release over the original target.
- [ ] 20.2 Test scrolled and unfocused targets, blocked clicks behind overlays, stale release after resize and a drag beginning on a marker.

### Carried from earlier tasks

- **From Task 8, 2026-12-23.** A click on a group header must toggle that header, not the focused marker: `openFocusedMarker` acts on the focus, and `toggleGroup` takes the key of any group. A header keeps its row when toggled, so a second click on the same cell closes it. During a committed search the rows change only when the worker delivers: drop a pending click then, as for any layout replacement. Owner: whoever implements Task 20. Verified by a click on an unfocused header, twice.
- **From Task 11, 2026-12-24.** A window row is not always the row at its offset: rows that wait for the worker are painted without the elements the reader has just hidden (`windowRows`). Derive a click's row from `windowRows`, and refuse it on rows that await the reader, as enter and `c` are refused (`rowsAwaitReader`). A reflow or search result replaces the layout on Update at any time (`applyFindResult`): drop a pending click there. Rows of an earlier width are clipped, so a cell may show less text than its row holds. Owner: whoever implements Task 20. Verified by a click during a held reflow and on a concealed frame.
- **From Task 13, 2026-12-24.** A row of a wide region is painted from the region's offset (`paintWide`, `panRow`), with a cue in its first cell once it is panned and in its last cell where text follows: a cell under the pointer is cell `offset + column - 1` of the row behind a left cue, and a cue is no text. A window narrower than four cells shows no cue (`cueWindow`). A table's row holds the blanks between its cells as their length (`gap`), so a column maps to its text only through `cutCells`. Markers and headings are never inside a region. Every code block and table is a region, whether the window holds it or not, so a row of code that fits is painted through `panRow` at offset zero, without a cue. `h`, `l` and `0` change no layout, so they drop no pending click by themselves: decide whether a pan between press and release cancels the click. Owner: whoever implements Task 20. Verified by a click beside a panned region.
- **From Task 14, 2026-12-25.** What a cell shows is no longer the row's bytes at that column for the rows of a prompt, the first row of an assistant message's prose and the first row of a call that leads an assistant message (`paintRow`, `conversation.go`). A prompt's top and bottom borders are rows of its element (`headerRows`, `footRows`) and are painted at the window's width, not from the row. Its side borders stand in the first and the last cell of the content width, and the cells between them show the row from its second cell on (`paintPrompt`). A cue stands in the first cell of its row and the time in the last five cells of the content width (`paintLead`, `withTime`): neither is text of the row, and the time can end a call's row, which starts in the first cell. A code block or a table inside a prompt is painted from `regionWindow`, whose base is one cell and whose window ends before the right border, so a cell under the pointer maps to cell `base + offset + column - 1` behind a left cue. Corrected 2027-01-01: a region that starts an assistant message's prose has that base too (`wideSpan.cued`). Its first row shows the message's cue in the first cell and the cue of a pan in the second, and its other rows leave the first cell blank (`paintWide`). No marker lies inside a prompt, and a marker row is painted as before. Owner: whoever implements Task 20. Verified by a click on a marker below a prompt and beside a panned block inside one.
- **From Task 15, 2027-01-01.** The header row holds no target. The second cell of a prompt's top border shows `▶` in place of the rule while that prompt is the target of a jump the last page clamped (`goalBelow`, `paintPrompt`): painted, and no text of the row. A frame with a jump target lands on it whenever rows are installed or the window's height changes (`landOnGoal` in `withLayout`, `setSize`, `restoreTarget`, `cancelFind`), so the window can move without a key: drop a pending click there as for any layout replacement. The wheel goes through `scrolled`, which gives the target up. A click that moves the marker focus or toggles a group must give it up too, as `focusMarker` and enter on a header do: the focus is what `landOnGoal` restores for an edit target, and a group must open in place. Owner: whoever implements Task 20. Verified by a click on a marker after a clamped edit jump, followed by a resize.
- **From Task 16, 2027-01-01.** In a window of four rows or more, row `y` of an open outline holds the prompt `outline.matches[outline.top+y-2]` for `y` from 2 to the row before the footer (`outlineView`): a header and the query stand above the list. A window of two or three rows drops the header and shows one prompt on row 1 (`outlineRows`), and one of a single row shows the query alone. A click on a row sets the highlight and accepts it as enter does (`acceptOutline`). The list changes on a key and with the window's size only, so a pending click is dropped there. Owner: whoever implements Task 20. Verified by a click on a scrolled row of a filtered outline.
- **From Task 19, 2027-01-02.** Every mouse event enters through `updateMouse` (`mouse.go`), which returns at once for anything but a plain wheel step, and through `viewerModel.update`, whose mouse branch calls `wheel` and returns no viewer action. A click that opens a child session needs that action: handle it as `updateView` does. A highlighted result of the global search is row `cursor - top` of its window. Wheel steps move the window of every screen: drop a pending click there. Owner: whoever implements Task 20. Verified by a click that opens a child and a wheel step between press and release.

## Task 21. Copy displayed selections

- **Status:** pending
- **Depends on:** Task 20
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Copy displayed selections](implementation.md#21-copy-displayed-selections)

- [ ] 21.1 Add absolute grapheme-aware selection in `selection.go`. Paint only the visible intersection in normal and find views. Exclude layout decorations and honor horizontal offsets.
- [ ] 21.2 Route a completed drag and `c` through `app.go` and `actions.go`. Send one OSC-52 request, ignore superseded errors and retain the highlight through current status updates.
- [ ] 21.3 Check exact displayed bytes, reverse and multiline drags, Unicode, escaped controls, no hidden text, cancellation on pan or reflow, repeat copy and original Markdown without a selection.
- [ ] 21.4 Use `requestCopy` on both paths. Verify automatic and explicit requests are suppressed with terminal stdout and redirected stderr, including file and pipe cases.

### Carried from earlier tasks

- **From Task 8, 2026-12-23.** A group header is synthetic displayed text with no message behind it. Decide whether a drag over it selects its label or treats it as decoration, and keep `c` without a selection on a header a refusal with the hint. Owner: whoever implements Task 21. Verified by a drag across a header.
- **From Task 10, 2026-12-23.** The rows of commentary carry the application's faint sequences, which a selection must leave out with every other style sequence. The time in a heading is chrome: decide whether a drag selects it with the label. Owner: whoever implements Task 21. Verified by a drag across a dimmed note and a timed heading.
- **From Task 11, 2026-12-24.** A reflow replaces the rows under a selection without any key: cancel the selection where `applyFindResult` installs a layout. Selected text must come from the rows the window painted (`windowRows`, clipped by `fitRow` while a reflow runs), never from a concealed row or from the part of a row beyond the window. A draft row is escaped source, which is what a drag over it copies. Owner: whoever implements Task 21. Verified by a drag held across a reflow and over a concealed frame.
- **From Task 12, 2026-12-24.** Rendered Markdown rows end where their text ends, apart from the messages the padding guard skips (see [Task 13](#task-13-pan-intact-code-and-tables)), and may end in a reset the reader added. Rows from `wrapBody` are still padded with plain spaces to the wrap width by lipgloss: tool output, diffs, system text, literal prose and every row of the plain mode. A selection must leave that padding out on both paths. A mode change replaces the rows under a selection through the worker: cancel the selection there as for any reflow. Owner: whoever implements Task 21. Verified by a drag to the end of a plain-mode row and of a tool row.
- **From Task 13, 2026-12-24.** The text a region row shows is `cutCells(row, from, cells, gaps).text` between its cues: take the selection from that slice and leave the cues out. Never copy the bytes of a table's row: it holds the blanks between its cells as their length between two tabs (`gap`), which only `cutCells` turns into cells. Decide whether a copied table row keeps those blanks or joins its cells with one separator. A grapheme across an edge of the window is shown as blank cells and is not in the slice. Tabs in the rows of code blocks and of tables are already four spaces (`tabCells`). Code rows end where their text ends, and the spaces a code line ends in are its own. A message shown as source has wrapped rows, padded like any `wrapBody` row, around intact ones that are not. `panned` is where a horizontal pan happens: cancel the selection there. Owner: whoever implements Task 21. Verified by a drag across a panned code row and a table row, with a wide grapheme on the window's edge.
- **From Task 14, 2026-12-25.** Borders, cues and times are painted beside the rows and are in no row (`paintRow`): a selection must take its text from the row's own cells and leave them out, as `c` already does (`TestConversationCopyLeavesDecorationOut`). The text a prompt's row shows is `cutCells(fitRow(row, width), 1, width-3)` between its borders, and a cue row shows its row from the second cell on, up to the time. Corrected 2027-01-01: the row of a call that leads an assistant message shows all of its row up to the time, and every row of a region that starts an assistant message's prose shows its row from the second cell on, behind the cue or a blank cell. Every row of user and assistant prose now starts with two blank cells, in both builds and both modes: the margin of rendered Markdown, and the padding of wrapped source (`wrapProse`), which also pads two cells on the right before lipgloss fills the width. Decide whether a drag from the first column selects that gutter. A border row of a prompt has no text: decide whether a drag across it selects nothing or the label. Owner: whoever implements Task 21. Verified by a drag across a prompt, from its top border to the row below its bottom border, and along a cue row to its time.
- **From Task 15, 2027-01-01.** The mark on the top border of a jump's target (`glyphTarget`, `paintPrompt`) is decoration like the border it stands in, and the header is chrome: neither is selectable text. Owner: whoever implements Task 21. Verified by a drag across a marked border.
- **From Task 19, 2027-01-02.** `--no-mouse` works by not asking the terminal for events. Nothing drops one that arrives all the same, as from a terminal another program left in a reporting mode. That was harmless while an event could only scroll. Decide it when a release can copy archived text. Hypothetical, raised by both quality reviews. Smallest alternatives: accept it, or return from `updateMouse` when the option is set. Owner: whoever implements Task 21. Verified by a drag and release under `NoMouse`.

## Task 22. Extend a drag beyond the viewport

- **Status:** pending
- **Depends on:** Task 21
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Extend a drag beyond the viewport](implementation.md#22-extend-a-drag-beyond-the-viewport)

- [ ] 22.1 Add edge scrolling in `selection.go` and `app.go` with drag and layout identities. Stop on release, cancellation, re-entry or bounds.
- [ ] 22.2 Verify multiple pages in both directions, retained highlight during scroll, one copy on release and inert stale ticks after resize or a target switch.
- [ ] 22.3 Enable default capture with the complete interaction set and test the opt-out.

### Carried from earlier tasks

- **From Task 16, 2027-01-01.** The help says under "Session" that the reader leaves the mouse to the terminal (`helpSections`). Replace that remark when capture becomes the default: say what wheel, click and drag do, that a drag copies, and how `--no-mouse` gives the mouse back. Show the present remark when the flag is set. Owner: whoever implements Task 22. Verified by a case of `TestHelpFollowsTheFrame` for each.
- **From Task 19, 2027-01-02.** Default capture is the constant `captureMouse` (`app.go`). Remove it with the `capture` argument of `programOptions`, and change the last assertion of `TestProgramMouseReporting`, which holds that no invocation asks for reporting. A key clears a status line and a wheel step does not: with capture the wheel no longer arrives as arrow keys, so a message stays until the next key. Decide whether it should. Owner: whoever implements Task 22. Verified by that test and a wheel step over a status.

## Task 23. Verify terminal delivery and document controls

- **Status:** pending
- **Depends on:** Task 22
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Verify terminal delivery and document controls](implementation.md#23-verify-terminal-delivery-and-document-controls)

- [ ] 23.1 Record mouse and clipboard checks on both target platforms. Confirm no copy on stale release and no payload in redirected logs.
- [ ] 23.2 Extend the keyboard documentation with mouse controls, automatic copy, Shift+drag limitations and `--no-mouse`. Check the effects of capture on lists, global search, raw views and dialogs.

### Carried from earlier tasks

- **From Task 18, 2027-01-02. Still to be seen for the keyboard reader.** Owner: whoever implements Task 23, with the maintainer for a desktop terminal. Everything so far was seen in tmux and through `View`. In a desktop terminal with a light and a dark theme, look at: the colors of prompts, dimmed notes, tables and highlighted code, the width of `●` where a terminal draws it in two cells, a panned highlighted block, the right edge of the header, the `▶` on a prompt's border after a clamped jump, the prompt list and the help. On macOS: the same, the timings of `CAPY_FIND_BENCH=1`, and the startup of version and generated hooks against a plain build ([protocol](implementation.md#startup-comparison)). CI runs no test of the reader on macOS. Verified by a dated note here for each.
- **From Task 18, 2027-01-02. Documentation to change with the mouse.** `docs/reference/vault.md` says under “Copy” that the reader leaves the mouse to the terminal, and `docs/architecture.md` says under “Conversation reader” that mouse reporting is off. Owner: whoever implements Task 22 or 23. Verified by reading both against the default.
- **From Task 19, 2027-01-02.** Document that a wheel step covers three rows and where it does nothing (an open title or project editor, a search draft). Say that with `--no-mouse` many terminals turn the wheel into arrow keys, which scroll too. Look at the wheel in a desktop terminal on both platforms: tmux alone was seen. Owner: whoever implements Task 23. Verified by a dated note here.

## Task 24. Final verification

- **Kind:** final-verification
- **Status:** pending
- **Depends on:** Task 1, Task 2, Task 3, Task 4, Task 5, Task 6, Task 7, Task 8, Task 9, Task 10, Task 11, Task 12, Task 13, Task 14, Task 15, Task 16, Task 17, Task 18, Task 19, Task 20, Task 21, Task 22, Task 23
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Release verification](implementation.md#24-release-verification)

### Subtasks

- [ ] 24.1 Run `$kk:test` with synthetic keys and the [repository and release checks](implementation.md#24-release-verification). Include focused FTS5 and race coverage, build, vet, full tests, race tests and the quality comparison. Apply the [measurement protocol](implementation.md#performance-and-evidence) to keyboard and mouse interactions, live reflow, retained memory and hook startup. Broaden coverage if changes affect shared decoder output, concurrency or terminal teardown.
- [ ] 24.2 Run `$kk:document` across `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and `AGENTS.md`. Check the release build, Markdown defaults, keyboard controls, mouse capture, automatic copy and opt-out against the shipped behavior.
- [ ] 24.3 Run `$kk:review-code` with Go guidance across the decoders, reader and CLI changes. Check ownership of immutable layouts, worker cancellation, stale completions, cache lifetime and error handling.
- [ ] 24.4 Run `$kk:review-behavior` across Claude and Codex archives. Check default visibility, hidden search hits, navigation and returns through reflow, keyboard and mouse copy semantics, and `--no-mouse`. Verify compatibility with existing archives, indexing, CLI exports and MCP output.
- [ ] 24.5 Run `$kk:review-security` from untrusted transcript input through [terminal rendering](implementation.md#terminal-safety-on-every-path) and [clipboard delivery](design.md#terminal-safety). Check exact session identity, encoded controls and escaped fallback. Verify selections exclude hidden text and both OSC-52 paths write only to verified terminal stderr, with no payload in logs.
- [ ] 24.6 Run `$kk:review-spec` against the [design](design.md), [implementation plan](implementation.md) and Tasks 1–23 while Task 24 remains in progress. Check shared source identities and anchors across filtering, search, rendering and copy, plus both milestones’ acceptance criteria.
- [ ] 24.7 Record each review verdict separately. Resolve material findings and agree on follow-up for nonblocking items with the user. Track outstanding work and next actions in GitHub issues before closing.
- [ ] 24.8 Once verification is complete, move the feature documents to `docs/feat/done/` and repair Markdown references.

Record commands, all results, matched baseline comparisons and Linux and macOS terminal observations. Reuse evidence from Tasks 18 and 23 where it still applies to the candidate. A pseudo-terminal can show that a copy was requested. Actual clipboard delivery needs a real terminal check. Distinguish missing evidence from failed checks and leave unverified requirements open. Treat the [review record](review-resolution.md) as historical evidence and recheck baseline failures against the feature base.

### Open decisions

- [ ] **From Task 6, 2026-12-22. Several tool results on one line.** Owner: the maintainer. One Claude user record can carry several `tool_result` blocks, and the index has one row per block on the same line. A result that matched an earlier block opens the last block's detail when that block is collapsed, which does not contain the match. Both Claude reviewers noted it. It follows the plan as written ("open the chosen collapsed message") and `TestViewerJumpSameLineAnchors` pins it. Before this task the result landed on the last block's marker with the earlier blocks above the window. Hypothetical: no archive was checked for such a record. Smallest alternative: open the detail only when the collapsed message is alone on its line, and otherwise scroll as before. Next action: decide during final verification, with the review findings (24.7). Verified by the two-result cases in that test.
- [ ] **From Task 4 and Task 7, 2026-12-22. A Claude `Write` that creates a file is hidden by default.** Owner: the maintainer. Observed on 2026-12-22 in the implementing session's own Claude Code transcript, field names and lengths only: a `Write` that creates a file records `toolUseResult` with `type: "create"`, the `content`, a null `originalFile` and an empty `structuredPatch`. A `Write` that overwrites one records `type: "update"` with hunks. `diffBodyFromToolResult` returns no diff for the empty patch, so the creation is tool activity under the [design rule](design.md#transcript-and-identity) and Task 7 hides it at opening, while a Codex addition stays visible as an edit. The acceptance criterion says edit outcomes remain visible. Smallest alternatives: accept the gap, since `t` and search still reach the creation, or amend the design and derive an all-added diff from `content` when `type` is `create` in `claude_decoder.go`. The second changes which evidence counts as an edit and what `Entry.Diff` holds for Claude. Next action: the maintainer decides. Verified when a create-only `Write` has an explicit expected classification in `transcript_edit_test.go` and a default-preference case in the TUI tests.
- [ ] **From Task 7, 2026-12-22. Find rows escape with their own code.** Owner: unassigned. Inherited, raised by the Codex security review of Task 7 at P2 and already noted under Task 5. Plain find rows and the fuzzy picker make text safe with `findGlyph`, not with `terminal.EscapeText` or `terminal.EscapeField`. `findGlyph` shows C0 and C1 controls and invalid bytes as text. The reviewer reports that it lets Unicode format and directional controls through, which `terminal.EscapeField` rejects, so a line could be displayed misleadingly on a terminal that honors them. No escape sequence reaches the terminal. Not reproduced by the implementing agent. Next action: reproduce with a directional override in a transcript body, then decide whether the three surfaces share one policy while keeping original byte offsets for search. Verified by a case in `escape_test.go` for the find view and the picker rows. Raised again on 2027-01-01 by the Codex security review of Task 15, at P2 and as inherited: it is the one finding that kept that review at REQUEST_CHANGES, against the rule that transcript text reaches the screen through `terminal.EscapeText` or `terminal.EscapeField`. Task 15 changes no find row, so nothing was changed for it.
- [ ] **From Task 15, 2027-01-01. The platform label is not escaped.** Owner: unassigned. Inherited. The viewer's header and the assistant heading of the plain find view print `Platform.DisplayName()` as it is (`viewer.go`, `roleLabel` in `render.go`), and `DisplayName` returns a value outside the closed set as the stored string (`internal/vault/platform.go`). The store validates the platform on write and a merge resolves or rejects it, so no supported path stores such a value: only a corrupted or hand-edited row does. Hypothetical: found by both security reviews of Task 15 from reading the code, and the Codex reviewer raised no finding for it. Smallest alternatives: do nothing, or pass the label through `terminal.EscapeField` at both sites. Next action: decide with the security review of the complete feature (24.5). Verified by a row with a hostile platform value in `escape_test.go`.
- [ ] **From Task 16, 2027-01-01. The outline's filter is not selective on long prompts.** Owner: the maintainer. The [plan](implementation.md#16-browse-prompts-and-help) matches the query fuzzily against the full prompt and the [design](design.md#navigation) keeps the list chronological. The letters of a query occur in order in almost any long text. Observed, counts only, in 4,340 prompts of the maintainer's Claude archives (median 89 characters, 90th percentile 5,020): "middleware" matches 976 and stands in 13, "refactor" 1,245 and 28, "release notes" 1,221 and 7. Matching line by line, as ctrl+f does, gives 739, 1,091 and 1,051. Without a ranking the prompt the reader wants can be anywhere in such a list. Alternatives, smallest first: accept it. Or match the query as a case-insensitive literal, or its words as literals, in `matchPrompts`: one function and its tests, and a change of the plan's wording. Or rank by score, which gives up the chronological order. Next action: the maintainer decides, best after trying it on real sessions in [Task 18](#task-18-verify-the-keyboard-reader). Verified by cases of `TestOutlineFiltersFullPrompts` for the chosen rule.
- [ ] **From Task 16, 2027-01-01. The rename and project editor reads the clipboard and shows format characters.** Owner: the maintainer. Inherited, found by both security reviews of Task 16. The editor is a `textinput` whose ctrl+v still runs an external clipboard program (`newModel` in `app.go`), which the find, picker and outline queries disable (`newQueryInput`). It also shows an archived title or project label as it is stored: the widget drops control characters, so no escape sequence reaches the terminal, and keeps directional and other format characters, which `terminal.EscapeField` would escape. Codex rates both P2, and they are what keeps its security review at REQUEST_CHANGES. Not changed: disabling ctrl+v takes away a paste that works today, where the terminal's own paste remains, and the value being edited is the reader's to see and correct. Alternatives: do nothing. Or disable the widget's paste in the one constructor, and name the format characters in the value beside the editor. Next action: decide with the security review of the complete feature (24.5). Verified by a ctrl+v that returns no command and by a title with a directional override in `escape_test.go`.
- [x] **From Task 13, 2026-12-25. Table cells show their Markdown source.** Resolved on 2027-01-02: the maintainer chose to render the inline markup of cells, in every table. Implemented in [Task 17](#task-17-ship-markdown-by-default), verified by `TestTableCellsShowTheirMarkup`. The record follows. Owner: the maintainer. The reader draws every table from the escaped source of its cells (`tableRows`), so `**bold**` keeps its marks, a code span its backticks and a link its brackets, at every width. In a terminal with colors the renderer at the base showed `Regression tests`, `124 passed` and `docs https://example.com/d` for such cells in a table the width held, and wrapped or cut the cells of one it did not hold. Observed, counts only, in 2,101 tables of the maintainer's archives: a code span in a cell of 1,563, strong emphasis in 770, an inline link in 186, and 367 no wider than 99 cells as source. A reference link in a cell shows neither its destination nor its definition: hypothetical, none was found. The [design](design.md#markdown-and-wide-content) lists emphasis and inline code among what is rendered and asks for escaped source only where a table overflows. The Claude behavior review of Task 13 asks for a ruling before Task 17 and Codex holds the reference link at P2. Raised with the maintainer on 2026-12-24 and not answered. Alternatives, smallest first: accept it, since `m` shows the same source and nothing is lost. Render the inline markup of a cell from the parsed nodes in the reader's styles, measure the columns on the rendered text and keep gaps and `safeRows`: every table then reads as the mock-up, also one that pans. Or give a table that fits back to the renderer, which the first candidate did with about 150 lines of fit computation and which leaves two looks for one kind of block. Next action: the maintainer decides, before [Task 17](#task-17-ship-markdown-by-default). Verified by cases of `TestTablesKeepEveryCell` for marks, code spans and both kinds of link, at 40 and 120 columns.
- [ ] **From Task 17, 2027-01-02. Some prose costs the renderer far more than its size.** Owner: the maintainer, who chose on 2027-01-02 to record it and decide here. Inherited from the tagged build, run by every release since Task 17. Measured through `renderMarkdownBody` and `planMarkdown`: one word without a blank of 16 KiB took 1.1 s and of 32 KiB 4.5 s, 64 references to one destination of 4 KiB 3.7 s and 512 to one of 32 KiB more than 100 s, a flat list of 32,768 items 2.2 s and of 65,536 9.6 s, and a table of 128 × 128 cells that each hold an escaped pipe in code 0.36 s, growing with the square of its cells, so about 6 s at the cell limit. It runs in the worker: the reader stays usable on the plain draft and can quit, a core stays busy, and other Markdown layouts wait for the renderer's lock, since a call cannot be interrupted. Hypothetical: in 63,677 local prose messages the longest word outside a fence has 5,137 characters, about 80 ms, and one message has a reference definition. Raised by Codex (quality and security) and Claude (quality and security) in the reviews of Task 17, up to P1. Alternatives: accept it. Or estimate the work before rendering (the squares of word lengths with references expanded, list items, escaped pipes) and show a message above about one second as its escaped source, next to `tableCells`. Next action: decide with the security review of the complete feature (24.5). Verified by one input of each kind above the bound that reaches neither parser nor renderer.
- [x] **From Task 13, 2026-12-25. A sparse table costs the parser rows × columns.** Resolved on 2027-01-02: the maintainer chose a limit of 65,536 cells for one message. Implemented in [Task 17](#task-17-ship-markdown-by-default), verified by `TestSparseTablesAreNotParsed` and `TestTableCellsCoversEveryTable`. The record follows. Owner: the maintainer. goldmark gives every row of a table a cell for each column its delimiter row declares. A table of 1,024 declared columns and 1,024 one-cell rows is 4.1 KB of source and took 160 MiB and 143 ms to parse. 16 KB would take about 2.5 GB. The layout worker parses every message that can hold a table when a session opens in the tagged build, and a vault can be merged from another machine. Inherited: the renderer at the base parsed the same and took five times the memory at the size both were measured at. Task 13 removed its own share, a second set of cells in `tableRows`. Hypothetical: the largest of 2,101 observed tables has 378 cells. Found by the Codex security review of Task 13, first as P1. A budget is a new limit on input, so it was not added. Alternatives: do nothing. Or estimate declared columns × following lines from the source before parsing and show a message above a budget, 65,536 cells for example, as its escaped source: a real table above the budget would then show as wrapped source. Next action: the maintainer decides, before [Task 17](#task-17-ship-markdown-by-default) makes every release parse. Verified by a sparse table above the budget that reaches neither parser nor renderer, and one below it that is drawn. Indexed as `kk:review-findings:vault-tui-reading-experience:goldmark-sparse-table-amplification`.
- [x] **From Task 8, 2026-12-23. Rows of a closed group stay painted during a committed search.** Resolved by Task 11 on 2026-12-24: the rows are painted without the closed group's members on the key (`concealed`), as for `s`, `t`, `d` and `p`. `TestViewerFindConcealsHiddenRows` holds the worker and reads the frame in between. The record follows. Owner: the maintainer. Closing a group in the plain find view prepares the rows again in the worker, and the old rows stay on screen until it delivers: 5.5–5.8 ms at the median and 7.6 ms at most on the 10,000-line workload. Copy, enter and toggles are refused on them. The Codex security review of Task 8 holds this at P2 against the [design](design.md#layout-and-rendering), which removes hidden content immediately, and would accept a deferral only on the maintainer's word. The same has held for `t` and `s` since Task 7, where it was recorded for Task 11, whose [plan](implementation.md#11-reflow-without-blocking-navigation) removes newly hidden rows on the key. Observed in source and in `TestViewerFindGroupToggle`, which holds the worker. Smallest alternatives: leave it with Task 11 as recorded there, or blank the plain rows of a closed group on the key in a change of its own before Task 11. Next action: the maintainer decides. Verified by a held-worker test that inspects the frame between the key and the result.
- [ ] **From Task 19, 2027-01-02. Two inherited defects of the global results.** Owner: unassigned. The highlighted result differs from the others by style alone, so without colors nothing says which one enter opens (observed in `TestWheelStopsAtTheMetadataEditor`, and raised by the Codex behavior review at P3). And the screen paints at least four rows, so in a window of three rows, or four with a status, the query scrolls off the top (Codex quality review, P2). Neither was made worse by Task 19. Smallest alternatives: accept them, or paint `> ` before the highlighted result as the picker and the outline do, and drop the blank row and the help first as `outlineRows` does. Next action: decide during final verification. Verified by an unstyled frame that names the highlight and by a window of three rows that holds the query and the result.

## Dependency Graph

Tasks 1, 3 and 4 have no prerequisites. Each arrow lists the direct inputs to one task. The mouse stage starts after the keyboard checks.

```text
              1 -> 2  Scroll and restore prepared rows
           2, 3 -> 5  Hide system text and reveal local hits
              5 -> 6  Open hidden global results
           4, 6 -> 7  Read without commands
              7 -> 8  Expand a group
           4, 5 -> 9  Filter edits independently
              5 -> 10  Style and filter progress and times
              5 -> 11  Reflow without blocking navigation
          7, 11 -> 12  Reuse layouts when switching modes
             12 -> 13  Pan intact code and tables
         10, 12 -> 14  Style the conversation
              9 -> 15  Jump by turn and edit
             15 -> 16  Browse prompts and help
  8, 13, 14, 16 -> 17  Ship Markdown by default
             17 -> 18  Verify the keyboard reader
             18 -> 19  Route wheel events
             19 -> 20  Activate mouse targets
             20 -> 21  Copy displayed selections
             21 -> 22  Extend a drag beyond the viewport
             22 -> 23  Verify terminal delivery and document controls
           1–23 -> 24  Final verification
```
