package platform_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serpro69/capy/internal/hook"
	"github.com/serpro69/capy/internal/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateRoutingInstructions(t *testing.T) {
	instructions := platform.GenerateRoutingInstructions()

	// Must contain the primary tools used in routing
	routingTools := []string{
		"capy_execute",
		"capy_execute_file",
		"capy_index",
		"capy_search",
		"capy_vault_search",
		"capy_vault_brief",
		"capy_fetch_and_index",
		"capy_batch_execute",
		"capy_stats",
		"capy_doctor",
	}
	for _, tool := range routingTools {
		assert.Contains(t, instructions, tool, "routing instructions should reference %s", tool)
	}

	// Must contain key sections
	assert.Contains(t, instructions, "Decision principle")
	assert.Contains(t, instructions, "When to use direct tools")
	assert.Contains(t, instructions, "When to use capy tools")
	assert.Contains(t, instructions, "HTTP routing and enforced policy")
	assert.Contains(t, instructions, "Source kinds")
	assert.Contains(t, instructions, "Subagent routing")
	assert.Contains(t, instructions, "Source labels")
	assert.Contains(t, instructions, "capy commands")

	// Must mention curl/wget blocking
	assert.Contains(t, instructions, "curl")
	assert.Contains(t, instructions, "wget")
	assert.Contains(t, instructions, "WebFetch")

	// Must reference sandbox execution
	assert.Contains(t, instructions, "sandbox")

	// Must distinguish web comprehension from web extraction (issue #47)
	assert.Contains(t, instructions, "authoritative web pages",
		"routing instructions should guide web comprehension to direct tools")
	assert.Contains(t, instructions, "gh issue view",
		"routing instructions should mention gh CLI as a runtime web tool")
	assert.Contains(t, instructions, "WebSearch",
		"routing instructions should mention WebSearch as a runtime web tool")
}

func TestRoutingBlockWebComprehension(t *testing.T) {
	block := hook.RoutingBlock()

	// Must distinguish web comprehension from extraction (issue #47)
	assert.Contains(t, block, "authoritative web pages",
		"routing block should mention authoritative web pages for comprehension")
	assert.Contains(t, block, "runtime web tools",
		"routing block should reference runtime web tools as alternative")

	// WebFetch redirect must split comprehension vs extraction paths (issue #49)
	assert.Contains(t, block, "git issues/PRs/MRs",
		"routing block should route git platform URLs to direct tools")
	assert.Contains(t, block, "gh issue view",
		"routing block should mention gh CLI as example")
}

func TestRoutingToolDiscoveryFallback(t *testing.T) {
	for _, text := range []string{platform.GenerateRoutingInstructions(), hook.RoutingBlock(), hook.CodexRoutingBlock()} {
		assert.Contains(t, text, "If the host offers deferred-tool discovery")
		assert.Contains(t, text, "capy schemas once")
		assert.Contains(t, text, "discovery is unavailable or the tools are absent")
		assert.Contains(t, text, "native tools")
		assert.Contains(t, text, "Do not loop on discovery")
		assert.Contains(t, text, "60 seconds")
		assert.Contains(t, text, "independently")
		assert.Contains(t, text, "native fallback")
	}
}

func TestRoutingPlatformCoverage(t *testing.T) {
	text := platform.GenerateRoutingInstructions()
	for _, want := range []string{"Codex hooks cover canonical Bash", "hosted web/search tools are not intercepted", "WebFetch — Claude Code", "In Claude Code, when spawning", "In Codex, SubagentStart", "Child launch arguments and agent types are preserved"} {
		assert.Contains(t, text, want)
	}
	for _, want := range []string{"Security denies and matched asks always apply before routing", "Claude main-agent Bash HTTP redirects remain enforced", "main-agent WebFetch is allowed except for git issue/PR/MR URLs", "Codex main sessions receive advisory", "permits one HTTP redirect within 60 seconds", "Main and child evidence are isolated", "Root SessionEnd independently clears"} {
		assert.Contains(t, text, want)
	}
	assert.Contains(t, hook.CodexRoutingBlock(), "Main and child HTTP redirects each require their own capy_execute success")
	assert.LessOrEqual(t, len(hook.CodexRoutingBlock()), 4096)
}

func TestCapyToolNamesComplete(t *testing.T) {
	expected := []string{
		"capy_execute",
		"capy_execute_file",
		"capy_index",
		"capy_search",
		"capy_vault_search",
		"capy_vault_brief",
		"capy_fetch_and_index",
		"capy_batch_execute",
		"capy_stats",
		"capy_doctor",
		"capy_cleanup",
		"capy_runs",
	}
	assert.Equal(t, expected, platform.CapyToolNames)
}

func TestPreToolUseMatcherPattern(t *testing.T) {
	// The matcher pattern should include all key tool names
	parts := strings.Split(platform.PreToolUseMatcherPattern, "|")
	assert.Contains(t, parts, "Bash")
	assert.Contains(t, parts, "WebFetch")
	assert.Contains(t, parts, "Read")
	assert.Contains(t, parts, "Grep")
	assert.Contains(t, parts, "Agent")
	assert.Contains(t, parts, "Task")

	// Should have a wildcard for capy MCP tools
	hasCapyWildcard := false
	for _, p := range parts {
		if strings.Contains(p, "capy") {
			hasCapyWildcard = true
			break
		}
	}
	assert.True(t, hasCapyWildcard, "matcher should include capy MCP tool wildcard")
}

// TestRoutingStatesCaptureIsOutsideCodexSandbox pins the S9 correction: Codex
// starts local stdio MCP servers outside its sandbox, so the instructions and
// README must not claim that Codex's sandbox still applies to captured programs.
func TestRoutingStatesCaptureIsOutsideCodexSandbox(t *testing.T) {
	routing := platform.GenerateRoutingInstructions()
	assert.Contains(t, routing, "outside Codex's sandbox: `sandbox_mode` does not confine them")
	assert.Contains(t, routing, "approval for each capy execute call")
	assert.NotContains(t, routing, "HTTP calls in sandbox")

	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	require.NoError(t, err)
	assert.Contains(t, string(readme), "Codex's sandbox does not cover capy execution")
	assert.NotContains(t, string(readme), "Codex's own sandbox and permission rules continue to apply independently")
}
