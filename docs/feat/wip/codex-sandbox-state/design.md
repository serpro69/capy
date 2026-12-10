# Codex sandbox state for captured execution

**Status:** not started. Deferred from the v0.20.0 security audit (finding S9, 2026-12-10), where the user chose to correct the documentation first and build this separately.

## Problem

Codex starts local stdio MCP servers outside its agent sandbox. In `openai/codex` (`codex-rs/rmcp-client/src/stdio_server_launcher.rs`), `LocalStdioServerLauncher` spawns the configured command directly, and the executor launcher passes `sandbox: None`. Programs run through `capy_execute`, `capy_execute_file` and `capy_batch_execute` are therefore not confined by `sandbox_mode = "read-only"` or `"workspace-write"`. The Codex routine gate (`internal/hook/routine.go`) denies recognized native builds and tests, which Codex would run inside its sandbox, and points the agent to `capy_execute`, which runs outside it.

Today the only Codex-side guard is per-call approval. capy's execute tools are annotated destructive and open-world (`internal/server/tools.go`), which makes Codex require approval unless the operator sets `approve` for the server or tool. Under `approval_policy = "never"` the calls are denied, so routine commands cannot run at all while the gate is on.

## What Codex offers

From `codex-rs/codex-mcp/README.md` (Sandbox request metadata) and `codex-rs/core/src/mcp_tool_call.rs`:

- A server that advertises the experimental `codex/sandbox-state` capability (deprecated alias `codex/sandbox-state-meta`) receives `_meta["codex/sandbox-state"]` on each tool call: an opaque policy to pass to `codex sandbox --sandbox-state-json <state> -- <command>`.
- `_meta["codex/sandbox-launcher"].codexExecutable` names a verified Codex CLI on the server's host. It is only sent to local stdio servers. Without it the server must not search `PATH` or fall back to unsandboxed execution; it must fail closed or require an explicit operator opt-out.
- The state describes the issuing call. A long-lived subprocess or cached result must keep both state and launcher and reject reuse under changed authority. Tool arguments from the model are not authority.
- Codex 0.174.0 (checked locally) has `codex sandbox --sandbox-state-json`.

## Constraints to resolve in design

- **Only the user program can be wrapped.** The capy supervisor writes the encrypted run store under `<owner>/.capy/runs/`, takes permanent locks and records cleanup evidence; a read-only sandbox would forbid that. The wrapper therefore belongs around the executed child, inside the supervisor, with the supervisor's process-group ownership (Linux descendant retirement, Darwin observation) still holding for the sandboxed child.
- **Cleanup evidence.** Run schema 10 binds `executor.CleanupEvidence`. Whether `codex sandbox` adds a process layer that changes what the supervisor can observe or retire must be checked on both platforms before a scope can be claimed.
- **Owner binding.** Yielded runs outlive the call; their sandbox state must be the state of the call that admitted them.
- **CLI path.** `capy execute` has no `_meta`. Decide whether the routine gate may still recommend it when the calling session is sandboxed.
- **Fail-closed policy.** When the state is present but the launcher is absent or fails its probe, refuse execution with a diagnostic, unless an operator opt-out is configured.
- **Gate interaction.** Once execution honours the state, the README and routing statements added for S9 must be revised.

## Not decided

Whether to advertise the capability by default or behind configuration, and how `capy_doctor` reports it.
