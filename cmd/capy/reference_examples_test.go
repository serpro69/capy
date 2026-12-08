package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// numbatManual is the sample manual behind the terminal examples in
// docs/reference/tools.md: seven sections, two of them titled "Retries".
// The changed version adds an eighth, which gives the source a new ID.
func numbatManual(changed bool) string {
	sections := [][2]string{
		{"# Numbat client manual", "This manual describes the numbat client: how it connects, retries and reports errors."},
		{"## Connecting", "Create one client per process. The client keeps a pool of four connections and opens them lazily."},
		{"## Retries", "A failed call is retried three times with exponential backoff starting at 200 ms. Only idempotent calls are retried."},
		{"## Timeouts", "Each attempt has a five second timeout. The total deadline covers all attempts and defaults to thirty seconds."},
		{"## Errors", "Errors carry a stable code. Codes below 100 are transport failures; the rest are returned by the service."},
		{"## Retries", "Retries of streaming calls resume from the last acknowledged offset instead of restarting the stream."},
		{"## Shutdown", "Close drains in-flight calls for up to ten seconds, then closes the pool."},
	}
	if changed {
		sections = append(sections, [2]string{"## Changelog", "Version 2 adds streaming retries."})
	}
	parts := make([]string, len(sections))
	for i, section := range sections {
		parts[i] = section[0] + "\n\n" + section[1] + "\n"
	}
	return strings.Join(parts, "\n")
}

// referenceTextBlocks returns the contents of every ```text block in
// docs/reference/tools.md, in document order.
func referenceTextBlocks(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "tools.md"))
	require.NoError(t, err)
	var blocks []string
	rest := string(doc)
	for {
		_, after, found := strings.Cut(rest, "```text\n")
		if !found {
			return blocks
		}
		block, tail, closed := strings.Cut(after, "\n```")
		require.True(t, closed, "unterminated text block in tools.md")
		blocks = append(blocks, block)
		rest = tail
	}
}

// referenceExample is one "$ capy …" command shown in the reference and the
// output printed below it.
type referenceExample struct {
	args   []string
	output string
}

// referenceExamples reads the commands of every text block that starts with a
// "$ capy " line. A block can hold several commands. A prompt line anywhere
// else in the document, where this parser would not see it, fails the test.
func referenceExamples(t *testing.T) []referenceExample {
	t.Helper()
	const prompt = "$ capy "
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "tools.md"))
	require.NoError(t, err)
	prompts := 0
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), prompt) {
			prompts++
		}
	}
	var examples []referenceExample
	for _, block := range referenceTextBlocks(t) {
		if !strings.HasPrefix(block, prompt) {
			continue
		}
		for _, line := range strings.Split(block, "\n") {
			if rest, ok := strings.CutPrefix(line, prompt); ok {
				examples = append(examples, referenceExample{args: strings.Fields(rest)})
				continue
			}
			last := &examples[len(examples)-1]
			last.output += line + "\n"
		}
	}
	for i := range examples {
		examples[i].output = strings.TrimRight(examples[i].output, "\n")
	}
	require.Len(t, examples, prompts, "every \"$ capy\" line in tools.md is in a text block that starts with one")
	return examples
}

// TestReferenceBrowseExamples replays the terminal examples of
// docs/reference/tools.md with the built binary. It runs every "$ capy …"
// command shown there, in document order, in one project, and compares what
// the command prints with the text below it. The manual changes before it is
// indexed a second time, which is what makes source 1 unavailable in the last
// example.
func TestReferenceBrowseExamples(t *testing.T) {
	bin := buildStdioCapy(t)
	const key = "synthetic-reference-examples-project-passphrase-1"
	project := stdioProject(t)
	// The environment selects the project, so printed commands carry no path.
	command := stdioCommand{
		executable: bin,
		dir:        t.TempDir(),
		env:        append(stdioEnv(t, key), "CLAUDE_PROJECT_DIR="+project),
		secrets:    []string{key},
	}
	run := func(args ...string) (string, int) {
		t.Helper()
		command.args = args
		stdout, stderr, code := runKnowledgeCLI(t, command)
		return strings.TrimRight(stdout+stderr, "\n"), code
	}
	manual := filepath.Join(project, "numbat-manual.md")
	require.NoError(t, os.WriteFile(manual, []byte(numbatManual(false)), 0o600))

	examples := referenceExamples(t)
	var commands []string
	for _, example := range examples {
		commands = append(commands, strings.Join(example.args, " "))
	}
	// A new "$ capy" example belongs here once this test can reproduce it.
	require.Equal(t, []string{
		"index numbat-manual.md --source numbat-manual",
		"search exponential backoff",
		"search --sections-of 1",
		"search --sections-of 1 --after-section p.3",
		"search --sections-of 1 --after-section p.7",
		"index numbat-manual.md --source numbat-manual",
		"search --sections-of 1",
	}, commands, "the commands shown in docs/reference/tools.md")

	indexed := 0
	for i, example := range examples {
		if example.args[0] == "index" {
			if indexed++; indexed == 2 {
				require.NoError(t, os.WriteFile(manual, []byte(numbatManual(true)), 0o600))
			}
		}
		got, code := run(example.args...)
		wantCode := 0
		if strings.HasPrefix(example.output, "Error: ") {
			wantCode = 1
		}
		assert.Equal(t, example.output, got, "example %d: capy %s", i+1, commands[i])
		assert.Equal(t, wantCode, code, "example %d: capy %s", i+1, commands[i])
	}
}
