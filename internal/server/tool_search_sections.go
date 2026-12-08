package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/terminal"
)

// sectionsRequest is a validated sections_of call.
type sectionsRequest struct {
	sourceID int64
	after    store.SectionPosition
	limit    int
	// explicitLimit is repeated on the continuation.
	explicitLimit bool
}

// parseSectionsRequest validates a whole sections_of call before admission and
// before any store is opened. Its errors name the field and never echo a
// value; an unsupported argument's name is shown as a bounded preview.
func parseSectionsRequest(args map[string]any) (sectionsRequest, error) {
	// Every other argument is rejected by presence, whatever its value: an
	// empty queries array or all_projects: false still asks for a keyword search.
	var unsupported []string
	for name := range args {
		switch name {
		case "sections_of", "after_section", "limit":
		default:
			unsupported = append(unsupported, name)
		}
	}
	if len(unsupported) > 0 {
		slices.Sort(unsupported)
		return sectionsRequest{}, fmt.Errorf("unsupported parameter %s with sections_of, which lists stored sections and accepts only after_section and limit", argPreview(unsupported[0]))
	}
	// A JSON number cannot carry every 64-bit ID exactly, so only the decimal
	// string is an ID.
	rawID, ok := args["sections_of"].(string)
	if !ok {
		return sectionsRequest{}, fmt.Errorf("invalid parameter %q: expected the source ID as a decimal string, for example \"42\"", "sections_of")
	}
	sourceID, err := store.ParseSourceID(rawID)
	if err != nil {
		return sectionsRequest{}, fmt.Errorf("invalid parameter %q: %w", "sections_of", err)
	}
	request := sectionsRequest{sourceID: sourceID}
	if raw, present := args["after_section"]; present {
		position, ok := raw.(string)
		if !ok {
			return sectionsRequest{}, fmt.Errorf("invalid parameter %q: expected a string", "after_section")
		}
		if request.after, err = store.ParseSectionPosition(position); err != nil {
			return sectionsRequest{}, fmt.Errorf("invalid parameter %q: %w", "after_section", err)
		}
	}
	if request.limit, request.explicitLimit, err = sectionsLimitArg(args); err != nil {
		return sectionsRequest{}, err
	}
	return request, nil
}

// sectionsCall renders the capy_search call that lists a source's sections,
// from the start or strictly after a position. It is built only from numbers
// and a typed position, never from stored or caller text. A limit of zero
// leaves the page size to the default.
func sectionsCall(sourceID int64, after store.SectionPosition, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `capy_search({"sections_of":"%d"`, sourceID)
	if !after.IsZero() {
		fmt.Fprintf(&b, `,"after_section":"%s"`, after)
	}
	if limit > 0 {
		fmt.Fprintf(&b, `,"limit":%d`, limit)
	}
	b.WriteString("})")
	return b.String()
}

// searchSections serves a capy_search call that carries sections_of: one page
// of a stored source's sections in insertion order.
//
// Every valid request is charged to the shared search budget once, including
// one that misses, fails or is blocked, and its reply ends with that admission
// snapshot. The page read uses stored content only. It runs no keyword
// preflight, opens no vault and refreshes no backing file.
func (s *Server) searchSections(ctx context.Context, args map[string]any) (*mcp.CallToolResult, error) {
	request, err := parseSectionsRequest(args)
	if err != nil {
		return errorResult(err.Error()), nil
	}

	budget := s.throttle.advance(request.limit)
	respond := func(body string, isError bool) (*mcp.CallToolResult, error) {
		result := textResult(body + noticeSeparator + budget.sectionsNotice())
		result.IsError = isError
		return s.trackToolResponse("capy_search", result), nil
	}
	if budget.limit == 0 {
		return respond("BLOCKED: shared search budget exhausted. Retry the same arguments after the reset time below; all callers of this MCP server share the window.", true)
	}

	// A request cancelled before the read must not open or initialize the store.
	err = ctx.Err()
	var page *store.SectionPage
	if err == nil {
		page, err = s.getStore().GetSectionPage(ctx, request.sourceID, request.after, budget.limit)
	}
	switch {
	case errors.Is(err, store.ErrSourceUnavailable):
		return respond(fmt.Sprintf("Error: source %d is not stored in this knowledge database; it may have been replaced or removed. Get the current ID from a new capy_index or capy_fetch_and_index receipt, or from a capy_search hit.", request.sourceID), true)
	case errors.Is(err, store.ErrPositionNotInSource):
		return respond(fmt.Sprintf("Error: position %s is not a section of source %d. Start again with %s.",
			request.after, request.sourceID, sectionsCall(request.sourceID, store.SectionPosition{}, 0)), true)
	case err != nil:
		return respond("Error: reading knowledge sections: "+displayField(err.Error(), searchCauseMaxBytes), true)
	}

	body := strings.TrimSuffix(terminal.SectionPageText(page, request.after.IsZero()), "\n")
	if !page.Continuation.IsZero() {
		limit := 0
		if request.explicitLimit {
			limit = request.limit
		}
		body += "\n\nNext page: " + sectionsCall(page.SourceID, page.Continuation, limit)
	}
	return respond(body, false)
}
