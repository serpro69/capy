# Review resolution for issue 175

[Design](design.md) · [Implementation plan](implementation.md) · [Updated tasks](tasks.md)

Two reviews raised 19 findings against the documents at `c8442d0` (“Design vault tui reading experience”). Two pairs overlap, leaving 17 decisions. R1 uses the first review's numbers. R2 numbers each priority in the supplied order. Task numbers below refer to the revised plan. Evidence came from the code at `8a0c910`, the pinned modules and synthetic Linux probes. A design resolution specifies work for implementation. The production fixes for terminal output and clipboard delivery landed in `5600310` (“Guard vault clipboard writes and Markdown terminal output”). The remaining reader features are planned. The [readiness check](#implementation-readiness) records follow-up corrections.

## Findings and decisions

| Review | Corroboration and disposition | Change |
| --- | --- | --- |
| R1.1 P1 | Confirmed. `app.go` binds stderr separately from stdout. The pre-fix `c` test wrote 48 reversible bytes into a regular file. Drag release is a future path. | Check the actual clipboard destination, skip with status if unavailable and signal write failures. Task 21 shares this check for both gestures. |
| R1.2 and R2 P1.1 | Confirmed. Pinned [entity decoding](https://github.com/charmbracelet/glamour/blob/v0.9.1/ansi/elements.go#L169-L182) runs after input escaping. The probe observed both styling and a clipboard instruction from numeric references in prose. | Fixed the tagged path. Keep input escaping, reject control-producing references before styling and validate complete output before use. Task 17 retains this guard. An SGR-only output check alone would trust encoded styling from the transcript. |
| R1.3 P1 | Confirmed by counterexample. Two overflowing blocks on one short page cannot exchange first-visible position. | Task 13 pans all visible regions with independent bounds and tests the clamped final page. |
| R1.4 P2 | Confirmed. [Document wrapping](https://github.com/charmbracelet/glamour/blob/v0.9.1/ansi/blockelement.go#L31-L44) split one spaced code line into three at width 40. Unbroken tokens can behave differently. | Task 13 protects code rows before wrapping. |
| R1.5 and R2 P2.2 | Confirmed. `codex_decoder.go` can populate `Entry.Diff` after a unique successful patch without an event. `codex_consumers_test.go` asserts the marker. | Tasks 4, 9 and 15 classify by evidence on both platforms and cover default visibility, toggles and jumps. |
| R1.6 P2 | Confirmed. `TestCodexFileChangeLegacy_AnchorsAndWarnings` retains both calls in one entry across an intervening event. A grouping pass alone cannot recover that boundary. | Tasks 3 and 8 retain physical call positions for the viewer and test both visible and hidden edits without changing scanner or export attachment. |
| R1.7 P2 | Confirmed. [Repeated concatenation](https://github.com/charmbracelet/glamour/blob/v0.9.1/ansi/elements.go#L278-L301) and the single-fence probe below show a material cost. | Added a reproducible benchmark. Task 13 specifies bounded highlighting and literal rows beyond the limits. |
| R2 P1.2 | Confirmed on Linux. Fresh processes initialize Chroma even for version output. Direct hook results below corroborate the cost. | The maintainer accepted the measured overhead for normal releases. Tasks 17–18 check installed paths before release. |
| R2 P1.3 | Confirmed mechanism and latency risk. Normal load and resize render synchronously in `viewer.go`. `runFindRequest` shows an existing worker path. Exact reported timings and memory ratios vary by content and style. | Tasks 11–12 provide a readable first frame, cancellable reflow, live-anchor restoration and removal of generated padding. |
| R2 P1.4 | Confirmed. [Forced table width](https://github.com/charmbracelet/glamour/blob/v0.9.1/ansi/table.go#L36-L60) clipped “Column one” to “Colum” at width 40. | Task 13 measures cells before formatting. Aligned literal rows avoid relying on a fenced wrapper that could itself reflow. |
| R2 P2.1 | Valid trade-off. Program-wide mouse reporting changes terminal selection outside the reader. Shift+drag and wheel translation depend on the terminal. | Retain the agreed default with opt-out, document the loss and ship capture only as a complete independent increment in Tasks 19–23. |
| R2 P2.3 | Confirmed. Hiding tools needs call identity, edit classification and recoverable hidden hits. Panning and timestamps are independent. | Task 7 ships a key hint. Task 17 changes release linkage after mixed messages, layout and filters work. |
| R2 P2.4 | Confirmed omission. `ToolCall.Name` is available before flattening. Shell text is insufficient for reliable intent classification. | Task 8 uses the [closed mapping](design.md#visibility-and-grouping), a residual category and explicit count rules. |
| R2 P2.5 | Valid scope concern. The original 3.1 bundled cache ownership and visual design. File estimates remain judgments until implementation. | Split focus from restoration, local from global reveal, physical provenance from hiding, scheduling from caching and styling, and verification from mouse delivery. Tasks 1–24 have individual checks. |
| R2 P3.1 | Confirmed. The single newline in `assistantBodyAndDetails` became a soft break in the probe. | Task 3 separates prose paragraphs for rendering and copying while preserving continuous constructs and existing search offsets. |
| R2 P3.2 | Confirmed omission. `styles.go` already follows ANSI theme colors. | Task 14 specifies terminal-adaptive syntax colors and light, dark and colorless checks. |
| R2 P3.3 | Valid sequencing risk. `findReferenceMessages` constructs parsed messages. That cannot exercise future wire decoding. | Freeze synthetic raw JSONL in Task 1 and keep the existing search workload intact. |

## Process and layout measurements

Linux amd64, Intel i7-11800H. Same checkout and CGO, FTS5 versus FTS5 plus Glamour. These local observations inform sizing and the startup trade-off. The proposed style and macOS launchers remain unmeasured.

| Fresh process | Plain mean ms by round | Glamour mean ms by round |
| --- | --- | --- |
| `--version`, 50 invocations per round | 2.751, 2.670, 2.675 | 12.354, 12.122, 11.993 |
| Claude direct PreToolUse, 30 per round | 2.898, 2.926, 2.883 | 13.273, 12.513, 12.883 |
| Codex direct PreToolUse, 30 per round | 2.834, 2.885, 2.942 | 12.504, 12.323, 13.301 |
| Claude generated PreToolUse, 30 per round | 4.732, 5.671, 5.711 | 16.950, 17.208, 17.571 |
| Codex generated PreToolUse, 30 per round | 6.004, 6.029, 5.800 | 17.296, 18.531, 16.735 |

Three paired rounds with plain first. Unstripped binaries measured 28,415,312 and 38,288,392 bytes. Initialization tracing attributed 3.6 ms to lexers and 4.3 ms to styles on the traced rich launch. The direct hook probes piped a synthetic Read event into `hook pretooluse` in a temporary project and measured process exit. The generated-command comparison used an isolated temporary project, a synthetic Bash event for `pwd` and the commands installed by `capy setup --project`. Both builds used the same owner. After warmup all invocations exited successfully with identical empty responses. The full suite was running concurrently. Mean increases through the wrappers were 11.9 ms for Claude and 11.6 ms for Codex. This measures the configured commands, not client trust or activation. Repeat the [release protocol](implementation.md#performance-and-evidence) before rollout.

These measurements used `BenchmarkReaderMarkdownLayout` in `internal/vault/tui/reader_markdown_bench_test.go` with `GOMAXPROCS=2`, one iteration per case and the existing automatic style. The probe exercises ordinary assistant rendering. Each width is a separate layout. It excludes storage, terminal paint and input scheduling.

| Workload | 99 columns | 79 columns | Row bytes / source byte at 99 |
| --- | ---: | ---: | ---: |
| Lists | 148.9 ms | 134.4 ms | 2.44 |
| Tables | 116.4 ms | 104.1 ms | 16.89 |
| Many short fences | 20.8 ms | 18.7 ms | 5.12 |
| One 10,000-line fence | 605.3 ms | 628.4 ms | 2.26 |

The large fence allocated 4.39 GB cumulatively at each width. This is allocation traffic, not peak memory. A preliminary probe observed 610 and 642 ms. The table ratios demonstrate the need to measure retained layouts independently. The review's exact dark-style numbers are not transferable to every fixture. No performance target for the proposed viewer has been certified.

## Verification of the two live fixes

Both new regressions failed before the changes. The default and tagged TUI suites, focused tagged race tests, tagged TUI vet and repository `make vet` passed afterward. With stdout on a pseudo-terminal, the redirected-file test passed and the stderr log stayed empty. The Markdown cases cover both user and assistant rows. The tests check emitted bytes and write errors. They cannot prove clipboard acceptance by a desktop application.

The first full run exceeded the capture deadline. In the longer run, `make test` reached Go's ten-minute CLI package timeout during `TestVaultDeletionSurvivesStartupSweep`. That test, the CLI TUI cases and all later CLI tests passed in separate runs. Isolating HOME also hid the Rust toolchain. All affected executor and server tests passed with the compiler path restored. These focused results do not establish a passing single full run.

**Independent repository issue at the reviewed baseline.** `TestMergedArtifactsAreIdempotent` still fails on `.claude/settings.local.json` and `.codex/config.toml`. The focused platform run reproduced both failures. The files and `internal/platform` are unchanged from `8a0c910` and the platform test dependency list excludes the viewer. Leave those installation settings untouched in this feature. A separate setup change should reconcile the drift guard's Claude settings target with the committed hook location and preserve the Codex argument formatting on an unchanged merge. Recheck both generator and committed artifacts together.

## Implementation readiness

A follow-up pass checked the four documents against the current reader, tests and build workflows. Start with the [baseline and focus work](implementation.md#1-paint-marker-focus-on-visible-rows). The [dependency graph](tasks.md#dependency-graph) now schedules checks requiring several filters only after those filters exist.

- **Identity and state.** Use explicit display ranges for physical ordering. Preserve canonical search order. Recheck suspended frames against current preferences even at unchanged widths. Verify that the first plain frame already respects visibility.
- **Measurement.** The historical benchmark measured independent widths. A separate same-viewer resize exercises reflow. Retain a pre-switch plain binary so the release comparison still measures the startup difference after the compatibility build becomes an alias.
- **Clipboard.** A delayed write failure could replace the status of a newer copy request. The regression test reproduced it. Sent requests are now numbered and only the latest one reports a failure. That failure still appears after other keys or after leaving the viewer. Both TUI suites, the focused tagged race checks and tagged TUI vet passed after this correction.

The block-aware rendering path, target-machine performance and real terminal gestures still need implementation evidence. Tasks 13, 17–18 and 21–24 specify the checks and fallbacks. None requires a decision before starting Task 1.
