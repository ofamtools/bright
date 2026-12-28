package thoughts

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// Badge is a pure association count badge for task rows and modals.
type Badge struct {
	Text string
	Col  vt.Color
	Bold bool
}

// LineKind classifies one inline row rendered beneath an expanded task (z n).
type LineKind uint8

const (
	KindNote LineKind = iota
	KindNoteOverflow
	KindComment
	KindCommentUnread
	KindThought
	KindSummary
)

// Line is a single pre-formatted inline expansion line beneath a task row.
type Line struct {
	Text  string
	Kind  LineKind
	First bool
}

const (
	maxInlineComments = 4
	maxInlineThoughts = 3
)

// HasNotes reports whether t has non-empty inline notes text.
func HasNotes(t domain.Record) bool {
	return strings.TrimSpace(t.StringProp("notes")) != ""
}

// HasLinkedThoughts reports whether a task has linked note or context records.
func HasLinkedThoughts(taskID string, g [4][]domain.Record, s page.Snapshot) bool {
	return len(collectThoughts(taskID, g, s)) > 0
}

// HasAny reports whether a task has notes, comments, thoughts, or any associated records.
func HasAny(t domain.Record, g [4][]domain.Record, s page.Snapshot) bool {
	if HasNotes(t) {
		return true
	}
	for i := range g {
		if len(g[i]) > 0 {
			return true
		}
	}
	return HasLinkedThoughts(t.ID, g, s)
}

// AssocCount returns the total number of associated records across lanes/runs, panes,
// artifacts, and turns for a task.
func AssocCount(g [4][]domain.Record) int {
	return len(g[0]) + len(g[1]) + len(g[2]) + len(g[3])
}

// Build constructs the inline expansion lines for a task:
//  1. task.notes wrapped with exact "more note lines" overflow preservation,
//  2. direct and threaded comments (unread highlighted first),
//  3. linked note/context records,
//  4. a scannable one-line associated-items awareness strip.
func Build(t domain.Record, g [4][]domain.Record, s page.Snapshot, w, maxNoteLines int, wrap func(string, int) []string) []Line {
	var out []Line

	// 1. Task notes property first (preserves exact "more note lines" overflow text).
	if raw := strings.TrimSpace(t.StringProp("notes")); raw != "" {
		if maxNoteLines <= 0 {
			maxNoteLines = 6
		}
		wrapped := wrap(raw, max(8, w-4))
		if len(wrapped) <= maxNoteLines {
			for i, ln := range wrapped {
				out = append(out, Line{Text: ln, Kind: KindNote, First: i == 0})
			}
		} else if maxNoteLines == 1 {
			out = append(out, Line{Text: wrapped[0], Kind: KindNoteOverflow, First: true})
		} else {
			shown := maxNoteLines - 1
			extra := len(wrapped) - shown
			for i := 0; i < shown; i++ {
				out = append(out, Line{Text: wrapped[i], Kind: KindNote, First: i == 0})
			}
			out = append(out, Line{Text: fmt.Sprintf("… (+%d more note lines)", extra), Kind: KindNoteOverflow})
		}
	}

	// 2. Direct & threaded comments from g[2].
	comments := collectComments(g)
	if len(comments) > 0 {
		limit := min(len(comments), maxInlineComments)
		for i := 0; i < limit; i++ {
			c := comments[i]
			kind := KindComment
			if c.BoolProp("unread") {
				kind = KindCommentUnread
			}
			out = append(out, Line{Text: formatCommentSnippet(c), Kind: kind, First: true})
		}
		if rem := len(comments) - limit; rem > 0 {
			out = append(out, Line{Text: fmt.Sprintf("… (+%d more %s)", rem, plural(rem, "comment", "comments")), Kind: KindNoteOverflow})
		}
	}

	// 3. Linked note & context records.
	linked := collectThoughts(t.ID, g, s)
	if len(linked) > 0 {
		limit := min(len(linked), maxInlineThoughts)
		for i := 0; i < limit; i++ {
			out = append(out, Line{Text: formatThoughtSnippet(linked[i]), Kind: KindThought, First: true})
		}
		if rem := len(linked) - limit; rem > 0 {
			out = append(out, Line{Text: fmt.Sprintf("… (+%d more %s)", rem, plural(rem, "thought", "thoughts")), Kind: KindNoteOverflow})
		}
	}

	// 4. Scannable one-line associated-items awareness strip.
	if strip := formatAssocStrip(g, linked); strip != "" {
		out = append(out, Line{Text: strip, Kind: KindSummary, First: true})
	}

	return out
}

func collectComments(g [4][]domain.Record) []domain.Record {
	var out []domain.Record
	for _, r := range g[2] {
		if r.Kind == "comment" {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.Record) int {
		au, bu := a.BoolProp("unread"), b.BoolProp("unread")
		if au != bu {
			if au {
				return -1
			}
			return 1
		}
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func collectThoughts(taskID string, g [4][]domain.Record, s page.Snapshot) []domain.Record {
	var out []domain.Record
	seen := map[domain.Ref]bool{}
	add := func(r domain.Record) {
		if r.Kind != "note" && r.Kind != "context" {
			return
		}
		if seen[r.Ref()] {
			return
		}
		seen[r.Ref()] = true
		out = append(out, r)
	}
	for _, r := range g[2] {
		add(r)
	}
	if s != nil && taskID != "" {
		for _, kind := range []string{"note", "context"} {
			for r := range s.Records(kind) {
				if strings.TrimSpace(r.StringProp("taskId")) == taskID || slices.Contains(s.LinkedTasks(r.Ref()), taskID) {
					add(r)
				}
			}
		}
	}
	return out
}

func formatCommentSnippet(c domain.Record) string {
	author := cmp.Or(strings.TrimSpace(c.StringProp("author")), strings.TrimSpace(c.StringProp("authorKind")))
	body := oneLine(cmp.Or(c.StringProp("body"), c.StringProp("text"), c.Title()))
	if body == "" {
		body = "(comment)"
	}
	if author != "" {
		return author + ": " + body
	}
	return body
}

func formatThoughtSnippet(r domain.Record) string {
	title := oneLine(r.Title())
	body := oneLine(cmp.Or(r.StringProp("body"), r.StringProp("summary"), r.StringProp("content"), r.StringProp("url")))
	switch {
	case title != "" && body != "" && body != title && !strings.HasPrefix(body, title):
		return title + " — " + body
	case title != "":
		return title
	case body != "":
		return body
	default:
		return r.Kind
	}
}

func formatAssocStrip(g [4][]domain.Record, extraThoughts []domain.Record) string {
	var parts []string
	if n := len(g[1]); n > 0 {
		parts = append(parts, fmt.Sprintf("▸%d %s", n, plural(n, "pane", "panes")))
	}
	if n := len(g[0]); n > 0 {
		lanes, runs := 0, 0
		for _, r := range g[0] {
			if r.Kind == "run" {
				runs++
			} else {
				lanes++
			}
		}
		if lanes > 0 {
			parts = append(parts, fmt.Sprintf("⟳%d %s", lanes, plural(lanes, "lane", "lanes")))
		}
		if runs > 0 {
			parts = append(parts, fmt.Sprintf("▶%d %s", runs, plural(runs, "run", "runs")))
		}
	}

	docs, asks, openAsks, prs, links, snippets, services, comments, notesCtx, other := 0, 0, 0, 0, 0, 0, 0, 0, 0, 0
	seenThought := map[domain.Ref]bool{}
	for _, r := range g[2] {
		switch r.Kind {
		case "document", "page", domain.CodeFileKind:
			docs++
		case "decision", "question":
			asks++
			if domain.NeedsAnswer(r) {
				openAsks++
			}
		case "pr":
			prs++
		case "link":
			links++
		case "snippet":
			snippets++
		case "service":
			services++
		case "comment":
			comments++
		case "note", "context":
			notesCtx++
			seenThought[r.Ref()] = true
		default:
			other++
		}
	}
	for _, r := range extraThoughts {
		if !seenThought[r.Ref()] {
			notesCtx++
		}
	}

	if docs > 0 {
		parts = append(parts, fmt.Sprintf("▤%d %s", docs, plural(docs, "doc", "docs")))
	}
	if asks > 0 {
		if openAsks > 0 {
			parts = append(parts, fmt.Sprintf("?%d %s (%d open)", asks, plural(asks, "decision", "decisions"), openAsks))
		} else {
			parts = append(parts, fmt.Sprintf("?%d %s", asks, plural(asks, "decision", "decisions")))
		}
	}
	if prs > 0 {
		parts = append(parts, fmt.Sprintf("⎇%d %s", prs, plural(prs, "PR", "PRs")))
	}
	if links > 0 {
		parts = append(parts, fmt.Sprintf("↗%d %s", links, plural(links, "link", "links")))
	}
	if snippets > 0 {
		parts = append(parts, fmt.Sprintf("⌘%d %s", snippets, plural(snippets, "snippet", "snippets")))
	}
	if services > 0 {
		parts = append(parts, fmt.Sprintf("⚙%d %s", services, plural(services, "service", "services")))
	}
	if notesCtx > 0 {
		parts = append(parts, fmt.Sprintf("◈%d %s", notesCtx, plural(notesCtx, "context", "contexts")))
	}
	if comments > 0 {
		parts = append(parts, fmt.Sprintf("❞%d %s", comments, plural(comments, "comment", "comments")))
	}
	if other > 0 {
		parts = append(parts, fmt.Sprintf("◆%d %s", other, plural(other, "item", "items")))
	}
	if n := len(g[3]); n > 0 {
		parts = append(parts, fmt.Sprintf("≡%d %s", n, plural(n, "turn", "turns")))
	}
	return strings.Join(parts, " · ")
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

func plural(n int, singular, pl string) string {
	if n == 1 {
		return singular
	}
	return pl
}

// AssocBadges returns the scannable associated-item badges for a task's linked records.
func AssocBadges(g [4][]domain.Record, pal render.Palette) []Badge {
	open := 0
	for _, rec := range g[2] {
		if domain.NeedsAnswer(rec) {
			open++
		}
	}
	candidates := []struct {
		n    int
		pref string
		col  vt.Color
		bold bool
	}{
		{len(g[1]), "▸", pal.Cyan, false},
		{len(g[0]), "⟳", pal.Blue, false},
		{len(g[2]), "▤", pal.Emerald, false},
		{len(g[3]), "≡", pal.TextDim, false},
		{open, "?", pal.Amber, true},
	}
	var out []Badge
	for _, c := range candidates {
		if c.n > 0 {
			out = append(out, Badge{Text: fmt.Sprintf("%s%d", c.pref, c.n), Col: c.col, Bold: c.bold})
		}
	}
	return out
}

// LineStyle resolves rail color, prefix glyph, text color, and attributes for an inline line
// while keeping pal.Focus and pal.FocusBg strictly exclusive to keyboard focus.
func LineStyle(il Line, pal render.Palette) (rail vt.Color, glyph string, textCol vt.Color, textAttr, glyphAttr vt.Attr) {
	switch il.Kind {
	case KindNoteOverflow:
		return safeColor(pal.Amber, pal), "", pal.Muted, vt.AttrItalic, 0
	case KindCommentUnread:
		c := safeColor(pal.Amber, pal)
		return c, "●", c, vt.AttrBold, vt.AttrBold
	case KindComment:
		return safeColor(pal.Cyan, pal), "❞", pal.TextDim, 0, 0
	case KindThought:
		return safeColor(pal.Emerald, pal), "◈", pal.TextDim, 0, vt.AttrBold
	case KindSummary:
		return safeColor(pal.Slate, pal), "↳", pal.Muted, 0, 0
	default:
		return safeColor(pal.Amber, pal), "✎", pal.TextDim, 0, vt.AttrBold
	}
}

func safeColor(c vt.Color, pal render.Palette) vt.Color {
	if c == vt.ColorDefault || (c != pal.Focus && c != pal.FocusBg) {
		return c
	}
	for _, fb := range []vt.Color{pal.Rose, pal.Amber, pal.Cyan, pal.Blue, pal.Slate, pal.Muted} {
		if fb != vt.ColorDefault && fb != pal.Focus && fb != pal.FocusBg {
			return fb
		}
	}
	return pal.TextDim
}
