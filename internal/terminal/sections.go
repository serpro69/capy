package terminal

import (
	"fmt"
	"strings"

	"github.com/serpro69/capy/internal/store"
)

// Gutter starts every line of multi-line stored text printed beside generated
// navigation, so a stored line cannot pose as a command or as another entry.
const Gutter = "  | "

// SectionPageText renders a page the store has finished reading: its source
// line, then each section's title, stored size and bounded preview. fromStart
// reports that the page was read from the first section, which selects the
// wording for an empty page. Every stored value is display text. The caller
// appends its own continuation, built only from validated arguments.
func SectionPageText(page *store.SectionPage, fromStart bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Source %d %s (%s): %d stored sections\n", page.SourceID,
		QuotedField(page.Label, store.SourceLabelDisplayBytes), sectionKindText(page.Kind), page.Total)
	for _, section := range page.Sections {
		fmt.Fprintf(&b, "\n- %s (%d bytes)\n", QuotedField(section.Title, store.SectionTitleDisplayBytes), len(section.Body))
		for _, line := range PreviewLines(section.Body, store.SectionPreviewBytes) {
			b.WriteString(Gutter)
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	switch {
	case len(page.Sections) > 0:
	case fromStart:
		b.WriteString("\nThis source has no sections.\n")
	default:
		b.WriteString("\nNo sections after this position.\n")
	}
	return b.String()
}

// sectionKindText names the stored kind. A session row here is a transcript
// kept in knowledge from before the vault owned sessions, not a vault session.
func sectionKindText(kind store.SourceKind) string {
	switch kind {
	case store.KindDurable, store.KindEphemeral:
		return string(kind)
	case store.KindSession:
		return "legacy session knowledge"
	}
	return "unknown kind"
}
