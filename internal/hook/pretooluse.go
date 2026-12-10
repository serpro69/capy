package hook

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/serpro69/capy/internal/adapter"
	"github.com/serpro69/capy/internal/security"
)

func handlePreToolUse(input []byte, a adapter.HookAdapter, policies []security.SecurityPolicy, projectDir string) ([]byte, error) {
	event, err := a.ParsePreToolUse(input)
	if err != nil {
		if a.Platform() == adapter.Codex {
			return a.FormatBlock("capy: invalid Codex PreToolUse payload; expected valid hook JSON")
		}
		return nil, nil // pass through on parse error — don't block the tool
	}
	ctx := hookContext{projectDir: projectDir, workingDir: projectDir}
	if cwd := validatedPayloadCwd(event); cwd != "" {
		ctx.workingDir = cwd
		ctx.hasPayloadCwd = true
	}
	return routePreToolUse(event, a, policies, ctx)
}

func routePreToolUse(event *adapter.PreToolUseEvent, a adapter.HookAdapter, policies []security.SecurityPolicy, ctx hookContext) ([]byte, error) {
	toolName := event.ToolName
	toolInput := event.ToolInput
	sessionID := event.SessionID

	if a.Platform() == adapter.Codex {
		if strings.TrimSpace(toolName) == "" || toolInput == nil {
			return a.FormatBlock("capy: invalid Codex PreToolUse payload; tool_name and object tool_input are required")
		}
		if toolName == "Bash" {
			command, ok := toolInput["command"].(string)
			if !ok || strings.TrimSpace(command) == "" {
				return a.FormatBlock("capy: invalid Codex Bash input; command must be a nonempty string")
			}
		} else if !isCapyTool(toolName) {
			// Codex passes canonical Bash/MCP names. Do not apply Claude's
			// Read/WebFetch guidance or Agent/Task rewriting to other tools.
			return nil, nil
		}
	}

	canonical := canonicalToolName(toolName)

	// ─── Capy MCP tools: security checks only ───
	if isCapyTool(toolName) {
		return routeCapyTool(toolName, toolInput, policies, ctx, a)
	}

	// ─── Bash: security check + routing ───
	if canonical == "Bash" {
		return routeBash(event, a, policies, ctx)
	}

	// ─── WebFetch: git platform deny, otherwise comprehension guidance (ADR-037) ───
	if canonical == "WebFetch" {
		rawURL, _ := toolInput["url"].(string)
		if event.AgentID != "" {
			// TODO: ADR-037 keeps one-use child redirects while main-agent WebFetch is
			// allowed; decide whether children should match before changing this branch.
			parsedURL, err := url.Parse(rawURL)
			eligible := err == nil && parsedURL.Hostname() != "" &&
				(parsedURL.Scheme == "https" || parsedURL.Scheme == "http") && gitPlatformBlockMessage(rawURL) == ""
			if eligible {
				if tool := consumeChildObservation(event, ctx, true); tool != "" {
					return a.FormatBlock("capy: Use " + tool + " for this web extraction. If that call fails or the tool is unavailable, retry the native tool.")
				}
			}
			return a.FormatAllow(childToolGuidance)
		}
		if msg := webFetchBlockMessage(rawURL); msg != "" {
			return a.FormatBlock(msg)
		}
		return guidanceOnce("webfetch", WEBFETCH_GUIDANCE, a, ctx.projectDir, sessionID)
	}

	// ─── Read: guidance once ───
	if canonical == "Read" {
		return guidanceOnce("read", READ_GUIDANCE, a, ctx.projectDir, sessionID)
	}

	// ─── Grep: guidance once ───
	if canonical == "Grep" {
		return guidanceOnce("grep", GREP_GUIDANCE, a, ctx.projectDir, sessionID)
	}

	// ─── Agent/Task: inject routing block into subagent prompt ───
	if canonical == "Agent" || canonical == "Task" {
		return routeAgent(toolInput, a)
	}

	// Unknown tool — pass through
	return nil, nil
}

// routeBash handles Bash tool routing: security check, curl/wget, HTTP, build tools, guidance.
func routeBash(event *adapter.PreToolUseEvent, a adapter.HookAdapter, policies []security.SecurityPolicy, ctx hookContext) ([]byte, error) {
	command, _ := event.ToolInput["command"].(string)
	// Codex inspects captured CLI programs before any routing branch. Claude
	// retains its existing ask/security behavior and guidance-only routine scope.
	if a.Platform() == adapter.Codex {
		return routeCodexBash(command, event, policies, ctx, a)
	}
	if result, err := checkCommandSecurity(command, policies, a); result != nil || err != nil {
		return result, err
	}
	return routeBashOutput(command, event, a, ctx)
}

func routeBashOutput(command string, event *adapter.PreToolUseEvent, a adapter.HookAdapter, ctx hookContext) ([]byte, error) {
	// curl/wget detection (strip quoted content to avoid false positives)
	// Return routing guidance as a denial reason, without approving a replacement
	// command. FormatModify is reserved for actual Agent/Task input edits.
	// Smart check: allow curl/wget that writes to a file silently (#166).
	stripped := stripQuotedContent(command)
	if isCurlOrWget(stripped) {
		segments := splitChainedCommands(stripped)
		allSafe := true
		for _, seg := range segments {
			if isCurlOrWget(seg) && !isCurlWgetSafe(seg) {
				allSafe = false
				break
			}
		}
		if !allSafe {
			if event.AgentID != "" {
				if tool := consumeChildObservation(event, ctx, false); tool != "" {
					return a.FormatBlock("capy: Use " + tool + "(language, code) for this HTTP call. If that call fails or the tool is unavailable, retry the native tool.")
				}
				return a.FormatAllow(childToolGuidance)
			}
			if a.Platform() == adapter.Codex {
				return routeCodexMainHTTP(event, a, ctx)
			}
			return a.FormatBlock("capy: curl/wget blocked (stdout flood risk). " +
				"Use capy_fetch_and_index(url, source) to fetch URLs, or capy_execute(language, code) to run HTTP calls in a captured subprocess. " +
				"Silent file downloads with -o/--output (curl) or -O/--output-document (wget) are allowed.")
		}
		// All curl/wget segments write to file silently — allow through
	}

	// Inline HTTP detection (strip only heredocs — code in -e/-c flags should be visible)
	noHeredoc := stripHeredocs(command)
	if hasInlineHTTP(noHeredoc) {
		if event.AgentID != "" {
			if tool := consumeChildObservation(event, ctx, false); tool != "" {
				return a.FormatBlock("capy: Use " + tool + "(language, code) for this HTTP call. If that call fails or the tool is unavailable, retry the native tool.")
			}
			return a.FormatAllow(childToolGuidance)
		}
		if a.Platform() == adapter.Codex {
			return routeCodexMainHTTP(event, a, ctx)
		}
		return a.FormatBlock("capy: Inline HTTP blocked. " +
			"Use capy_execute(language, code) to run HTTP calls in a captured subprocess, or capy_fetch_and_index(url, source) for web pages. " +
			"Do NOT retry with Bash.")
	}

	// Allow, but inject routing nudge (once per session)
	return guidanceOnce("bash", BASH_GUIDANCE, a, ctx.projectDir, event.SessionID)
}

// Only reached for root Codex HTTP candidates after security and safe-download
// checks. An observation must be durably consumed before publishing a redirect.
func routeCodexMainHTTP(event *adapter.PreToolUseEvent, a adapter.HookAdapter, ctx hookContext) ([]byte, error) {
	if event.SessionIDStable && event.SessionID != "" {
		tool, err := newCodexMainObservationStore(ctx.projectDir).consume(event.SessionID, "", false)
		if err != nil {
			slog.Warn("could not consume Codex main tool observation")
		} else if tool != "" {
			return a.FormatBlock("capy: Use " + tool + "(language, code) for this HTTP call. If that call fails or the tool is unavailable, retry the native tool.")
		}
	}
	return a.FormatAllow(codexMainToolGuidance)
}

func consumeChildObservation(event *adapter.PreToolUseEvent, ctx hookContext, allowFetch bool) string {
	// D5: this is one-use evidence, not authoritative discovery of a child tool
	// pool. A child's first native call has no evidence and remains advisory.
	if !event.SessionIDStable || event.SessionID == "" || event.AgentID == "" {
		return ""
	}
	tool, err := newObservationStore(ctx.projectDir).consume(event.SessionID, event.AgentID, allowFetch)
	if err != nil {
		slog.Warn("could not consume child tool observation", "error", err)
		return ""
	}
	return tool
}

// routeAgent injects the routing block into Agent/Task subagent prompts.
func routeAgent(toolInput map[string]any, a adapter.HookAdapter) ([]byte, error) {
	// Find the prompt field
	promptFields := []string{"prompt", "request", "objective", "question", "query", "task"}
	fieldName := "prompt"
	for _, f := range promptFields {
		if _, ok := toolInput[f]; ok {
			fieldName = f
			break
		}
	}

	prompt, _ := toolInput[fieldName].(string)

	// Build updated input
	updated := make(map[string]any, len(toolInput))
	maps.Copy(updated, toolInput)
	updated[fieldName] = prompt + childRoutingBlock(a.Platform())

	// Upgrade Bash subagent to general-purpose
	if subType, _ := toolInput["subagent_type"].(string); subType == "Bash" {
		updated["subagent_type"] = "general-purpose"
	}

	return a.FormatModify(updated)
}

// policyCheckedTool reports whether Bash permission rules govern toolName: Bash
// itself and the capy tools that execute programs.
func policyCheckedTool(toolName string) bool {
	if isCapyTool(toolName) {
		return strings.HasSuffix(toolName, "execute") || strings.HasSuffix(toolName, "execute_file")
	}
	return canonicalToolName(toolName) == "Bash"
}

// routeCapyTool runs security checks and routing guidance on capy MCP tools.
func routeCapyTool(toolName string, toolInput map[string]any, policies []security.SecurityPolicy, ctx hookContext, a adapter.HookAdapter) ([]byte, error) {
	if strings.HasSuffix(toolName, "execute_file") || strings.HasSuffix(toolName, "_index") {
		if filePath, _ := toolInput["path"].(string); filePath != "" {
			policy, err := security.LoadReadPolicy(security.FilePolicyContext{
				ProjectDir: ctx.projectDir,
				WorkingDir: ctx.workingDir,
			})
			if err == nil {
				for _, warning := range policy.Warnings() {
					slog.Warn(warning)
				}
				// Capy file parameters stay project-relative; only the rule's cwd
				// anchor follows the hook payload. Preserve symlink-before-.. input.
				if !filepath.IsAbs(filePath) {
					filePath = ctx.projectDir + string(filepath.Separator) + filePath
				}
				err = policy.Check(filePath)
			}
			if err != nil {
				return a.FormatBlock(fmt.Sprintf("Blocked by security policy: %v", err))
			}
		}
	}
	// Scanner limits apply even without configured policy patterns.
	switch {
	case strings.HasSuffix(toolName, "execute") && !strings.HasSuffix(toolName, "batch_execute"):
		lang, _ := toolInput["language"].(string)
		code, _ := toolInput["code"].(string)
		return checkCodeSecurity(code, lang, policies, a)

	case strings.HasSuffix(toolName, "execute_file"):
		lang, _ := toolInput["language"].(string)
		code, _ := toolInput["code"].(string)
		return checkCodeSecurity(code, lang, policies, a)

	case strings.HasSuffix(toolName, "batch_execute"):
		raw := toolInput["commands"]
		if encoded, ok := raw.(string); ok {
			if err := json.Unmarshal([]byte(encoded), &raw); err != nil {
				return a.FormatBlock("Command blocked: invalid batch commands JSON")
			}
		}
		entries, ok := raw.([]any)
		if !ok {
			return a.FormatBlock("Command blocked: expected batch commands array")
		}
		commands := make([]string, 0, len(entries))
		for _, entry := range entries {
			if m, ok := entry.(map[string]any); ok {
				entry = m["command"]
			}
			command, ok := entry.(string)
			if !ok {
				return a.FormatBlock("Command blocked: invalid command format (expected string)")
			}
			commands = append(commands, command)
		}
		return checkCommandsWithEvaluator(commands, policies, a, func(code string, policies []security.SecurityPolicy) (security.CommandDecision, error) {
			return security.EvaluateProgram(code, "shell", policies, false)
		})
	}

	// Git platform URL enforcement for fetch_and_index (fires every call)
	if strings.HasSuffix(toolName, "fetch_and_index") {
		url, _ := toolInput["url"].(string)
		if msg := gitPlatformBlockMessage(url); msg != "" {
			return a.FormatBlock(msg)
		}
		if guidance := gistGuidance(url); guidance != "" {
			return a.FormatAllow(guidance)
		}
	}

	return nil, nil // allow
}

// checkCommandSecurity evaluates a command against deny policies.
func checkCommandSecurity(command string, policies []security.SecurityPolicy, a adapter.HookAdapter) ([]byte, error) {
	return checkCommandsSecurity([]string{command}, policies, a)
}

func checkCommandsSecurity(commands []string, policies []security.SecurityPolicy, a adapter.HookAdapter) ([]byte, error) {
	return checkCommandsWithEvaluator(commands, policies, a, security.EvaluateCommand)
}

func checkCommandsWithEvaluator(commands []string, policies []security.SecurityPolicy, a adapter.HookAdapter, evaluate func(string, []security.SecurityPolicy) (security.CommandDecision, error)) ([]byte, error) {
	var ask security.CommandDecision
	for _, command := range commands {
		result, err := evaluate(command, policies)
		if err != nil {
			return a.FormatBlock(fmt.Sprintf("Command blocked: %v", err))
		}
		if result.Decision == "deny" {
			return formatPolicyDeny(result, a)
		}
		if ask.MatchedPattern == "" && result.Decision == "ask" && result.MatchedPattern != "" {
			ask = result
		}
	}
	// A matched ask must not hide a later deny or scanner failure in the request.
	if ask.MatchedPattern != "" {
		return a.FormatAsk(policyAskReason(ask))
	}
	return nil, nil
}

func checkCodeSecurity(code, language string, policies []security.SecurityPolicy, a adapter.HookAdapter) ([]byte, error) {
	return checkCommandsWithEvaluator([]string{code}, policies, a, func(code string, policies []security.SecurityPolicy) (security.CommandDecision, error) {
		return security.EvaluateProgram(code, language, policies, false)
	})
}

func policyAskReason(decision security.CommandDecision) string {
	return fmt.Sprintf("Matched approval pattern %q in %q", decision.MatchedPattern, decision.SourcePath)
}

func formatPolicyDeny(decision security.CommandDecision, a adapter.HookAdapter) ([]byte, error) {
	reason := fmt.Sprintf("Blocked by security policy: matches deny pattern %s", decision.MatchedPattern)
	if a.Platform() == adapter.Codex {
		reason += fmt.Sprintf(" in %q", decision.SourcePath)
	}
	return a.FormatBlock(reason)
}
