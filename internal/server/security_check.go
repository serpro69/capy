package server

import (
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/security"
)

// checkDenyPolicy checks a shell command against deny policies.
// Returns an error result if denied or scanning fails, nil if allowed.
func (s *Server) checkDenyPolicy(command string) *mcp.CallToolResult {
	if s.bashPolicyErr != nil {
		return errorResult(fmt.Sprintf("Command blocked: Bash permission rules could not be loaded: %v", s.bashPolicyErr))
	}
	decision, err := security.EvaluateProgram(command, "shell", s.security, true)
	if err != nil {
		return errorResult(fmt.Sprintf("Command blocked: %v", err))
	}
	if decision.Decision == "deny" {
		return errorResult(fmt.Sprintf(
			"Command blocked by security policy: matches deny pattern %s",
			decision.MatchedPattern,
		))
	}
	return nil
}

// checkNonShellDenyPolicy extracts shell commands from non-shell code and
// checks each against deny policies. Scanner failures block execution.
func (s *Server) checkNonShellDenyPolicy(code, language string) *mcp.CallToolResult {
	if s.bashPolicyErr != nil {
		return errorResult(fmt.Sprintf("Command blocked: Bash permission rules could not be loaded: %v", s.bashPolicyErr))
	}
	decision, err := security.EvaluateProgram(code, language, s.security, true)
	if err != nil {
		return errorResult(fmt.Sprintf("Embedded shell command blocked: %v", err))
	}
	if decision.Decision == "deny" {
		return errorResult(fmt.Sprintf(
			"Command blocked by security policy: embedded shell command matches deny pattern %s",
			decision.MatchedPattern,
		))
	}
	return nil
}

// checkFilePathDenyPolicy checks a file path against Read deny patterns
// cached at server construction.
func (s *Server) checkFilePathDenyPolicy(filePath string) *mcp.CallToolResult {
	if err := s.checkReadPath(filePath); err != nil {
		return errorResult(fmt.Sprintf("File access blocked by security policy: %v", err))
	}
	return nil
}

func (s *Server) checkReadPath(filePath string) error {
	if s.readPolicyErr != nil {
		return s.readPolicyErr
	}
	return s.readPolicy.Check(filePath)
}

// resolveExecuteFilePath enforces the captured policy and project containment in
// one admission pass. Other file consumers retain their deny-only contract.
func (s *Server) resolveExecuteFilePath(filePath string) (string, error) {
	if s.readPolicyErr != nil {
		return "", s.readPolicyErr
	}
	return s.readPolicy.ResolveExecuteFile(filePath)
}
