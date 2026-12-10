package sanitize

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Replacement placeholders.
const (
	RedactedSecret  = "[REDACTED_SECRET]"
	RedactedPrivate = "[REDACTED]"
)

// privateTagRe matches <private>...</private> blocks (case-insensitive, dotall).
var privateTagRe = regexp.MustCompile(`(?is)<private>.*?</private>`)

// secretPatterns lists compiled regexes for known secret formats.
// Order matters: more specific patterns (e.g. Anthropic keys) must precede
// generic ones (e.g. generic prefixed tokens) to avoid partial matches.
var secretPatterns = []*regexp.Regexp{
	// Anthropic keys: sk-ant-...
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`),
	// GitHub fine-grained PATs: github_pat_...
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{22,}`),
	// GitHub PATs: ghp_...
	regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`),
	// Slack tokens: xoxb-... (real tokens are 50+ chars; floor at 10 to avoid false positives)
	regexp.MustCompile(`xoxb-[A-Za-z0-9-]{10,}`),
	// AWS access keys: AKIA...
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	// Google API keys: AIza...
	regexp.MustCompile(`AIza[A-Za-z0-9_-]{35}`),
	// npm tokens: npm_...
	regexp.MustCompile(`npm_[A-Za-z0-9]{36}`),
	// GitLab tokens: glpat-...
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	// DigitalOcean tokens: dop_v1_...
	regexp.MustCompile(`dop_v1_[A-Za-z0-9]{64}`),
	// JWTs: three base64url segments
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	// Generic prefixed tokens: sk-, pk-, rk-, ak-
	regexp.MustCompile(`(?:sk|pk|rk|ak)-[A-Za-z0-9]{20,}`),
	// capy's own passphrase variables, as assignments and JSON/YAML members.
	// A passphrase has no fixed alphabet or length: take a quoted value whole,
	// and an unquoted one up to the next space.
	regexp.MustCompile(`CAPY_(?:DB|VAULT|VAULT_MERGE)_KEY\w*["']?\s*[=:]\s*(?:"[^"\n]*"|'[^'\n]*'|\S+)`),
	// NOTE: This pattern consumes the key name and operator (e.g. "api_key=" becomes
	// "[REDACTED_SECRET]"). Acceptable for FTS5 content; revisit with capture groups
	// if structured-format preservation becomes necessary.
	// Generic key=value secrets (case-insensitive key names)
	regexp.MustCompile(`(?i)(?:api[_-]?key|secret|token|password|credential|auth[_-]?(?:token|key|secret|credential))\s*[=:]\s*["']?[A-Za-z0-9_\-/.+]{20,}["']?`),
}

// StripPrivate replaces <private>...</private> blocks in content with the
// private placeholder, leaving secret patterns alone.
func StripPrivate(content string) string {
	if !strings.Contains(strings.ToLower(content), "<private>") {
		return content
	}
	return privateTagRe.ReplaceAllString(content, RedactedPrivate)
}

// StripSecrets replaces detected secret patterns and private tags in content
// with redaction placeholders. Returns the sanitized string.
func StripSecrets(content string) string {
	// Fast path: empty content.
	if content == "" {
		return content
	}

	// Strip private tags first.
	content = StripPrivate(content)

	// NOTE: Each pattern runs a separate scan over the content. For the expected
	// content sizes (command output, docs) this is fine. If profiling shows this
	// as a hot path on large documents, consider combining into a single OR'd regex.
	for _, pat := range secretPatterns {
		content = pat.ReplaceAllString(content, RedactedSecret)
	}

	return content
}

// redactedTailRe matches a secret placeholder directly followed by token
// characters: the rest of a secret whose head was redacted while its tail sat
// in a separate piece of text. Periods count only when a token character
// follows them, so a sentence ending after a placeholder keeps its full stop.
var redactedTailRe = regexp.MustCompile(regexp.QuoteMeta(RedactedSecret) + `(?:[A-Za-z0-9_\-/+]|\.+[A-Za-z0-9_\-/+])+`)

// rangePatterns are the patterns SecretRanges reports.
var rangePatterns = append(slices.Clone(secretPatterns), redactedTailRe)

// SecretRanges returns the sorted, merged byte ranges [start, end) of content
// that any secret pattern matches, for a caller that detects secrets in one
// representation and redacts the corresponding bytes of another. A secret
// placeholder joined to the token characters that follow it is reported as
// one range. Private tags are not reported.
func SecretRanges(content string) [][2]int {
	var ranges [][2]int
	for _, pat := range rangePatterns {
		for _, m := range pat.FindAllStringIndex(content, -1) {
			ranges = append(ranges, [2]int{m[0], m[1]})
		}
	}
	if len(ranges) == 0 {
		return nil
	}
	slices.SortFunc(ranges, func(a, b [2]int) int { return cmp.Compare(a[0], b[0]) })
	merged := ranges[:1]
	for _, r := range ranges[1:] {
		if last := &merged[len(merged)-1]; r[0] <= last[1] {
			last[1] = max(last[1], r[1])
			continue
		}
		merged = append(merged, r)
	}
	return merged
}
