package security

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCapturedProgramRetainsOuterPolicy(t *testing.T) {
	policies := []SecurityPolicy{{
		Deny: []string{"Bash(blocked:*)"}, Ask: []string{"Bash(confirm:*)"}, SourcePath: "/outer/settings.json",
	}}
	for _, tc := range []struct {
		name, language, code, decision string
	}{
		{"shell", "shell", `capy --project-dir /other execute --code 'blocked arg'`, "deny"},
		{"nested", "shell", `capy execute --code "capy execute --code 'blocked arg'"`, "deny"},
		{"embedded", "python", `subprocess.run(["capy","execute","--code","blocked arg"])`, "deny"},
		{"ask", "shell", `capy execute --code 'confirm arg'`, "ask"},
		{"quoted data", "shell", `printf '%s' "capy execute --code 'blocked arg'"`, "ask"},
		{"argv data", "python", `subprocess.run(["printf","%s","blocked arg"])`, "ask"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := EvaluateProgram(tc.code, tc.language, policies, false)
			require.NoError(t, err)
			require.Equal(t, tc.decision, decision.Decision)
			if tc.name == "ask" || tc.decision == "deny" {
				require.Equal(t, "/outer/settings.json", decision.SourcePath)
			} else {
				require.Empty(t, decision.MatchedPattern)
			}
			denyOnly, err := EvaluateProgram(tc.code, tc.language, policies, true)
			require.NoError(t, err)
			if tc.decision == "deny" {
				require.Equal(t, "deny", denyOnly.Decision)
			} else {
				require.Equal(t, "allow", denyOnly.Decision)
			}
		})
	}
	_, err := EvaluateProgram(`capy execute --code-file program.sh`, "shell", policies, true)
	require.ErrorContains(t, err, "standalone invocation")
}

// Rules name a program. Shell grammar or another command in front of it, or
// another spelling of its name, must not hide a deny or ask.
func TestProgramPolicyBehindGrammarAndPrefixCommands(t *testing.T) {
	policies := []SecurityPolicy{{Deny: []string{"Bash(blocked:*)"}, Ask: []string{"Bash(confirm:*)"}}}
	evaluate := func(t *testing.T, code string) (string, string) {
		decision, err := EvaluateProgram(code, "shell", policies, false)
		require.NoError(t, err)
		denyOnly, err := EvaluateProgram(code, "shell", policies, true)
		require.NoError(t, err)
		require.Equal(t, decision.Decision == "deny", denyOnly.Decision == "deny")
		return decision.Decision, decision.MatchedPattern
	}
	for _, code := range []string{
		// Reserved words, groups and function bodies.
		"if blocked arg; then :; fi",
		"if true; then blocked arg; fi",
		"if false; then :; elif blocked arg; then :; fi",
		"if false; then :; else blocked arg; fi",
		"while blocked arg; do :; done",
		"until blocked arg; do :; done",
		"for f in a; do blocked arg; done",
		"select f in a; do blocked arg; done",
		"{ blocked arg; }",
		"! blocked arg",
		"f() { blocked arg; }; f",
		"function f { blocked arg; }; f",
		"if true; then { ! blocked arg; }; fi",
		// Case clauses, including inside a substitution's own parentheses.
		"case x in x) blocked arg;; esac",
		"case x in a|x) blocked arg;; esac",
		"case x in (x) blocked arg;; esac",
		"case x in\n  a) : ;;\n  b|c)\n    blocked arg\n    ;;\nesac",
		"case x in a) case y in b) blocked arg;; esac;; esac",
		"echo $(case x in x) blocked arg;; esac)",
		"(case x in x) : ;; esac; blocked arg)",
		// Commands that run their operands.
		"time blocked arg",
		"time -p blocked arg",
		"exec blocked arg",
		"exec -a name blocked arg",
		"nohup blocked arg",
		"setsid blocked arg",
		"timeout 5 blocked arg",
		"timeout -k 1 -s KILL 5 blocked arg",
		"timeout --signal=KILL 5 blocked arg",
		"nice -n 5 blocked arg",
		"stdbuf -oL blocked arg",
		"sudo blocked arg",
		"sudo -u root blocked arg",
		"sudo -Eu root blocked arg",
		"sudo -uroot -- blocked arg",
		"sudo --user root VAR=1 blocked arg",
		"doas blocked arg",
		"busybox blocked arg",
		"echo arg | xargs blocked",
		"xargs -0 -n 1 blocked arg",
		"xargs -I{} blocked {}",
		"sudo nohup nice timeout 5 env A=1 command blocked arg",
		"eval blocked arg",
		"eval 'echo ok; blocked arg'",
		"find . -name x -exec blocked {} +",
		`find . -execdir true \; -o -ok blocked {} \;`,
		`find . -exec sh -c 'blocked "$1"' sh {} \;`,
		// Other spellings of the executable, with literal and dynamic arguments.
		"/usr/bin/blocked arg",
		"./blocked arg",
		`'/usr/bin/blocked' arg`,
		`/usr/bin/blocked "$dir"`,
		`"blocked" "$dir"`,
		`\blocked "$dir"`,
		`"sudo" blocked arg`,
	} {
		t.Run(code, func(t *testing.T) {
			decision, pattern := evaluate(t, code)
			require.Equal(t, "deny", decision)
			require.Equal(t, "Bash(blocked:*)", pattern)
			decision, pattern = evaluate(t, strings.ReplaceAll(code, "blocked", "confirm"))
			require.Equal(t, "ask", decision)
			require.Equal(t, "Bash(confirm:*)", pattern)
		})
	}
	// Arguments and data stay unmatched: only a command position is a candidate.
	for _, code := range []string{
		"echo blocked arg",
		"git blocked arg",
		"sudo git blocked arg",
		"timeout 5 git blocked arg",
		"sudo -u blocked ls",
		"timeout blocked",
		"find . -print0 | xargs -0 grep -l blocked",
		"find . -name blocked -print",
		"for blocked in a; do echo ok; done",
		"case blocked in x) echo ok;; esac",
		"echo 'then blocked arg'",
		`echo "if true; then blocked arg; fi"`,
		"'then' blocked arg",
		`\{ blocked arg`,
		"exec 3>&1",
		`eval "$blocked"`,
	} {
		t.Run(code, func(t *testing.T) {
			decision, pattern := evaluate(t, code)
			require.Equal(t, "ask", decision)
			require.Empty(t, pattern)
		})
	}
}

// TestProgramPolicyInPartlyDynamicShellSource pins S10: one expansion in a
// sh -c script or in eval's arguments used to make the whole source skipped,
// so bash -c "blocked $dir" passed a Bash(blocked:*) deny.
func TestProgramPolicyInPartlyDynamicShellSource(t *testing.T) {
	policies := []SecurityPolicy{{Deny: []string{"Bash(blocked:*)"}, Ask: []string{"Bash(confirm:*)"}}}
	evaluate := func(t *testing.T, code string) (string, string) {
		decision, err := EvaluateProgram(code, "shell", policies, false)
		require.NoError(t, err)
		denyOnly, err := EvaluateProgram(code, "shell", policies, true)
		require.NoError(t, err)
		require.Equal(t, decision.Decision == "deny", denyOnly.Decision == "deny")
		return decision.Decision, decision.MatchedPattern
	}
	for _, code := range []string{
		`bash -c "blocked arg $x"`,
		`bash -c "blocked ${dir:-/tmp}"`,
		`bash -c "blocked $(pwd)/x"`,
		"bash -c \"blocked `pwd`/x\"",
		`bash -c "blocked $'\x41'"`,
		`sh -c "cd $d && blocked arg"`,
		`bash -c 'blocked '"$dir"`,
		`bash -lc "blocked $x"`,
		`bash -o pipefail -c "blocked $x"`,
		`env A=1 bash -c "blocked $x"`,
		`sudo sh -c "blocked $x"`,
		`timeout 5 bash -c "blocked $x"`,
		`bash -c "if true; then blocked $x; fi"`,
		`bash -c "echo $x; blocked arg"`,
		`find . -exec sh -c "blocked $x" sh {} \;`,
		`eval "blocked $x"`,
		`eval blocked "$x"`,
		`eval "$prefix; blocked arg"`,
		`bash -c "bash -c \"blocked \$y\""`,
	} {
		t.Run(code, func(t *testing.T) {
			decision, pattern := evaluate(t, code)
			require.Equal(t, "deny", decision)
			require.Equal(t, "Bash(blocked:*)", pattern)
			decision, pattern = evaluate(t, strings.ReplaceAll(code, "blocked", "confirm"))
			require.Equal(t, "ask", decision)
			require.Equal(t, "Bash(confirm:*)", pattern)
		})
	}
	// A wholly dynamic script has no command to match, and words that are data
	// in the nested source stay data.
	for _, code := range []string{
		`bash -c "$script"`,
		`bash -c "$blocked"`,
		`bash -c "echo blocked $x"`,
		`bash -c "echo $blocked arg"`,
		`bash -c 'echo ok' "blocked $x"`,
		`eval "$blocked" arg`,
	} {
		t.Run(code, func(t *testing.T) {
			decision, pattern := evaluate(t, code)
			require.Equal(t, "ask", decision)
			require.Empty(t, pattern)
		})
	}
}
