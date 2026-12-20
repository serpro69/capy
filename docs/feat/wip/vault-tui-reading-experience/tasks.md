# Vault TUI reading experience tasks

> Design: [design.md](design.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)
>
> Implementation: [implementation.md](implementation.md)
>
> Status: pending
>
> Created: 2026-12-20
>
> Not Doing: persistent preferences, archive or index changes, CLI export or MCP format changes, exact agent UI replication, external rendering or network services

Paths without a repository prefix are under `internal/vault/tui/`. Each task includes the tests for its behavior. Extend `reader_bench_test.go` as each timed interaction lands. Capture the baseline described in [Performance and evidence](implementation.md#performance-and-evidence) before changing the measured path, or measure the recorded base revision separately. Parallel markers identify safe file separation even when other tasks are independent in principle.

## Task 1. Paint visible rows

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Paint visible rows](implementation.md#1-paint-visible-rows)

- [ ] 1.1 Drive normal marker focus through `viewer.go` and `render.go` using the prepared row slice. Paint only the visible window, with a separate focus overlay.
- [ ] 1.2 Update scrolling, page and bottom clamping, percent and return paths in `viewer_targets.go` and `viewer_find.go` to read the active layout bounds.
- [ ] 1.3 Start `reader_bench_test.go` with the deterministic companion fixture and focus and scroll measurements. Verify unchanged scrolling and same-width returns, last-page focus and absence of full-content installation during marker movement.

## Task 2. Ship Markdown by default

- **Status:** pending
- **Depends on:** Task 1
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Ship Markdown by default](implementation.md#2-ship-markdown-by-default)

- [ ] 2.1 Convert `render_default.go` and `render_glamour.go` to the regular FTS5 build. Keep runtime plain fallback and both sets of renderer tests. Update `Makefile`, `go.mod` commentary and the CI linkage guard.
- [ ] 2.2 Verify the table, Mermaid source and heading from issue #175 plus a list in a normal release. Check fallback, role exclusions and terminal escaping.

## Task 3. Switch rendering modes

- **Status:** pending
- **Depends on:** Task 2
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Switch rendering modes](implementation.md#3-switch-rendering-modes)

- [ ] 3.1 Add the shared `m` preference through `app.go` and `viewer.go`. Keep immutable message layouts at the current width and mode, with a compact style and clear prompts in `styles.go`.
- [ ] 3.2 Verify `m` on nested targets and after raw return, cache reuse and invalidation, monochrome cues and original clipboard text.

## Task 4. Pan wide content

- **Status:** pending
- **Depends on:** Task 3
- **Size:** M
- **Can run in parallel with:** Task 8
- **Docs:** [Pan wide content](implementation.md#4-pan-wide-content)

- [ ] 4.1 Retain overflow ranges in `render.go` and `render_glamour.go` before clipping. Protect final table cells and long code lines.
- [ ] 4.2 Bind `h`, `l` and `0` in `viewer.go` to the active region. Clip by grapheme cells and show an overflow cue.
- [ ] 4.3 Verify end-of-line sentinels, Unicode, narrow widths, unchanged surrounding prose and independent raw view offsets.

## Task 5. Display progress and recorded times

- **Status:** pending
- **Depends on:** Task 3
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Display progress and recorded times](implementation.md#5-display-progress-and-recorded-times)

- [ ] 5.1 Carry optional Codex commentary through `internal/vault/codex_types.go`, `internal/vault/codex_decoder.go` and `internal/vault/transcript_model.go`. Forward it with the existing recorded time in `internal/vault/transcript.go`.
- [ ] 5.2 Dim commentary and support `T` using the shared preferences. Omit unknown times and preserve ordinary prose for absent or unknown phases.
- [ ] 5.3 Test Claude snapshots, queued prompts, Codex phase variants, mixed messages and unchanged scanner/export goldens.

## Task 6. Keep assistant prose and calls distinct

- **Status:** pending
- **Depends on:** Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Keep assistant prose and calls distinct](implementation.md#6-keep-assistant-prose-and-calls-distinct)

- [ ] 6.1 Extend `internal/vault/transcript_inputs.go` and `internal/vault/transcript.go` with ordered part spans and linked detail identities. Preserve canonical search fields and existing child mappings.
- [ ] 6.2 Use source ownership in `viewer.go` and `app.go` for whole-message `c`. Copy decoded prose without injected call summaries.
- [ ] 6.3 Verify text → call → text, literal arrows, launches, duplicate call IDs, large inputs, detail copy and stable local-find offsets.

## Task 7. Hide system text and reveal search hits

- **Status:** pending
- **Depends on:** Task 6
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Hide system text and reveal search hits](implementation.md#7-hide-system-text-and-reveal-search-hits)

- [ ] 7.1 Add the `s` preference and an ordered visibility projection in `viewer.go` and `visibility.go`. Keep the full canonical scope and restore the nearest visible anchor.
- [ ] 7.2 Bind plain search rows in `find_render.go` and `viewer_find.go` to canonical owners. Keep one transient reveal, preserve expansions and reject stale results.
- [ ] 7.3 Test hidden system hits, exact and fuzzy selection, cancel, clear, detail back, empty views, resize and raw return.

## Task 8. Open hidden global results

- **Status:** pending
- **Depends on:** Task 7
- **Size:** M
- **Can run in parallel with:** Task 4
- **Docs:** [Open hidden global results](implementation.md#8-open-hidden-global-results)

- [ ] 8.1 Use explicit search provenance in `app.go` and canonical group resolution in `viewer_targets.go`. Reveal available source context even for line zero.
- [ ] 8.2 Verify same-line anchors, a first-line result, sidecar and child return, omitted records and a normal opening with no reveal.

## Task 9. Filter progress and edits independently

- **Status:** pending
- **Depends on:** Task 8
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Filter progress and edits independently](implementation.md#9-filter-progress-and-edits-independently)

- [ ] 9.1 Classify all recorded Codex edit outcomes and Claude reconstructed diffs in `internal/vault/transcript_changes.go` and `internal/vault/transcript.go`. Separate ordinary patch output.
- [ ] 9.2 Route `p` and `d` through the shared projection. Keep mixed calls, subagents and opened details accessible.
- [ ] 9.3 Verify filtering, search and detailed diagnostics for missing hunks, incomplete, failed, declined, unconfirmed and completed edits.

## Task 10. Read without commands

- **Status:** pending
- **Depends on:** Task 4, Task 9
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Read without commands](implementation.md#10-read-without-commands)

- [ ] 10.1 Add hidden and full tool views to `visibility.go` and `viewer.go`. Keep existing collapse rules and prevent placeholder, result or header leakage.
- [ ] 10.2 Render complete prose in `render.go` when tools are hidden. Retain source order on interruption. Resolve matches to hidden parts of mixed messages.
- [ ] 10.3 Test both platforms with split fences and references, tool-only sessions, multiple elements on one line and visibility changes during navigation. Retain existing full-mode assertions.

## Task 11. Expand a group

- **Status:** pending
- **Depends on:** Task 10
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Expand a group](implementation.md#11-expand-a-group)

- [ ] 11.1 Form consecutive tool runs in `visibility.go` before filtering. Count calls once and label result-only groups accurately.
- [ ] 11.2 Add grouped mode to `t` and an expandable, single-row header in `render.go` and `viewer.go`. Preserve individual detail markers and explicit expansion independently of reveals.
- [ ] 11.3 Test hidden → grouped → full cycling, two groups, unknown tools, hidden boundaries and search through a collapsed group.

## Task 12. Jump by turn and edit

- **Status:** pending
- **Depends on:** Task 11
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Jump by turn and edit](implementation.md#12-jump-by-turn-and-edit)

- [ ] 12.1 Index canonical prompt and edit targets in `navigation.go`. Wire `{}` and `()` in `viewer.go`, preserving visible-marker keys and temporarily revealing a hidden edit.
- [ ] 12.2 Show current turn and scroll progress in the header. Keep separate reading and navigation targets when the viewport is clamped.
- [ ] 12.3 Test duplicate and queued prompts, preamble, no targets, last-page wrapping and return from a child.

## Task 13. Browse prompts and help

- **Status:** pending
- **Depends on:** Task 12
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Browse prompts and help](implementation.md#13-browse-prompts-and-help)

- [ ] 13.1 Implement `outline.go` using `find_fuzzy.go` and the picker window conventions. Match full prompts, keep chronological turn numbers, and handle accept or cancel.
- [ ] 13.2 Route input through `app.go`, including `o` and `?`. Add scrollable contextual help and a compact footer in `viewer.go`.
- [ ] 13.3 Test truncated and duplicate prompts, overlay resize, narrow and monochrome terminals, action keys during input and cancelling above an active find.

## Task 14. Route wheel events

- **Status:** pending
- **Depends on:** Task 13
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Route wheel events](implementation.md#14-route-wheel-events)

- [ ] 14.1 Wire `--no-mouse` through `cmd/capy/vault.go`, `runVaultTUI` and `app.go` options. Enable cell-motion reporting by default.
- [ ] 14.2 Route wheel events to the active pane through existing scroll paths. Keep global results and the outline cursor inside their visible windows.
- [ ] 14.3 Verify list, search, show and raw behavior with capture enabled and disabled, including editor and modal isolation.

## Task 15. Activate mouse targets

- **Status:** pending
- **Depends on:** Task 14
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Activate mouse targets](implementation.md#15-activate-mouse-targets)

- [ ] 15.1 In `app.go` and `viewer.go`, translate visible coordinates into marker and outline identities. Reuse keyboard actions only on stationary release over the original target.
- [ ] 15.2 Test scrolled and unfocused targets, blocked clicks behind overlays, stale release after resize and a drag beginning on a marker.

## Task 16. Copy displayed selections

- **Status:** pending
- **Depends on:** Task 15
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Copy displayed selections](implementation.md#16-copy-displayed-selections)

- [ ] 16.1 Add absolute grapheme-aware selection in `selection.go`. Paint only the visible intersection in normal and find views. Exclude layout decorations and honor horizontal offsets.
- [ ] 16.2 Route a completed drag and `c` through `app.go` and `actions.go`. Send one OSC-52 request, report writer errors and retain the highlight through status updates.
- [ ] 16.3 Check exact displayed bytes, reverse and multiline drags, Unicode, escaped controls, no hidden text, cancellation, repeat copy and original Markdown without a selection.

## Task 17. Extend a drag beyond the viewport

- **Status:** pending
- **Depends on:** Task 16
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Extend a drag beyond the viewport](implementation.md#17-extend-a-drag-beyond-the-viewport)

- [ ] 17.1 Add edge scrolling in `selection.go` and `app.go` with drag and layout identities. Stop on release, cancellation, re-entry or bounds.
- [ ] 17.2 Verify multiple pages in both directions, retained highlight during scroll, one copy on release and inert stale ticks after resize or a target switch.

## Task 18. Release verification

- **Status:** pending
- **Depends on:** Task 17
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Release verification](implementation.md#18-release-verification)

- [ ] 18.1 Run `$kk:test` with the [measurement protocol](implementation.md#performance-and-evidence), synthetic keys, focused FTS5 and race suites, repository build, vet, tests and quality checks. Record commands, all results and evidence limits.
- [ ] 18.2 Exercise Linux and macOS release behavior, narrow widths, mouse opt-out, terminal selection, clipboard limitations and both archived platforms. Investigate latency breaches, unsafe output, retained frames or shared decoder changes before accepting.
- [ ] 18.3 Run `$kk:document` for `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and `AGENTS.md`. Explain defaults, copy and disclosure risks, fallbacks and controls.
- [ ] 18.4 Run `$kk:review-code Go` and `$kk:review-spec` against all three documents. Resolve material findings and record remaining issues durably with their next action.
- [ ] 18.5 After verification and review, move the completed feature to `docs/feat/done/` and repair references. Keep pending work open if evidence is missing.

## Dependency Graph

```text
1 -> 2 -> 3 -> 4 --------------------+
          |                          |
          +-> 5 -> 6 -> 7 -> 8 -> 9 -+
                                     |
                                     v
                                    10 -> 11 -> 12 -> 13
                                                       |
                                                       v
                              18 <- 17 <- 16 <- 15 <- 14
```
