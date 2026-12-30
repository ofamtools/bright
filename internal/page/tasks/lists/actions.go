package lists

import (
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
)

// RenderLine describes one visual row inside the Lists sidebar rail.
type RenderLine struct {
	Divider bool
	Ground  string
	Fill    string
	Words   []declarative.Word
	ZoneID  string
	Index   int
}

// BuildRenderLines builds the visible sidebar rows (including any pinned/custom divider)
// formatted to fit innerW cells.
func BuildRenderLines(entries []Entry, selectedID string, focused bool, innerW, availRows int, toneFn func(string) string) []RenderLine {
	if len(entries) == 0 || innerW <= 0 || availRows <= 0 {
		return nil
	}
	selIdx := IndexOf(entries, selectedID)
	splitIdx := PinnedSplitIndex(entries)
	first, count := Window(len(entries), selIdx, availRows, splitIdx)
	out := make([]RenderLine, 0, count+1)
	for i := first; i < first+count && len(out) < availRows; i++ {
		if i == splitIdx && i > first {
			out = append(out, RenderLine{Divider: true})
			if len(out) >= availRows {
				break
			}
		}
		e := entries[i]
		selected := i == selIdx
		tone := toneFn(e.Color)
		barText, barTone, ground, rowFill := " ", "muted", "", ""
		titleTone, titleBold := "text", false
		if selected && focused {
			barText, barTone, ground = "▌", "focus", "focusBg"
			titleTone, titleBold = "focus", true
		} else if selected {
			barText, barTone, rowFill = "│", tone, "surfaceHi"
			titleBold = true
		}
		cnt := CountBadge(e)
		cntW := runewidth.StringWidth(cnt)
		iconW := runewidth.StringWidth(e.Icon)
		titleMax := max(1, innerW-1-iconW-1-cntW-2)
		title := runewidth.Truncate(e.Title, titleMax, "…")
		gap := max(1, innerW-1-iconW-1-runewidth.StringWidth(title)-cntW-1)
		out = append(out, RenderLine{
			Ground: ground,
			Fill:   rowFill,
			ZoneID: e.ID,
			Index:  i,
			Words: []declarative.Word{
				{Text: barText, Tone: barTone, Bold: selected},
				{Text: e.Icon + " ", Tone: tone},
				{Text: title, Tone: titleTone, Bold: titleBold},
				{Text: strings.Repeat(" ", gap), Tone: "muted"},
				{Text: cnt + " ", Tone: "muted"},
			},
		})
	}
	return out
}

// RecordCommand handles pure record-mutation commands for the Lists sidebar.
func RecordCommand(name, arg string, cl domain.Record, hasCL bool) ([]page.Effect, bool) {
	switch name {
	case "list_new":
		return []page.Effect{page.Prompt{
			Title: "New List",
			Body:  "Create a new list in Tasks",
			Hint:  "List name (e.g. Shopping, Release Prep)",
			Arg:   "list_create",
		}}, true
	case "list_create":
		title := strings.TrimSpace(arg)
		if title == "" {
			title = "Untitled list"
		}
		return []page.Effect{page.Create{
			Kind:  "checklist",
			Props: map[string]any{"title": title, "states": []string{"open", "done"}},
		}}, true
	case "list_rename_prompt":
		if !hasCL {
			return nil, true
		}
		return []page.Effect{page.Prompt{
			Title:   "Rename List",
			Initial: TitleOf(cl),
			Hint:    "New list name",
			Arg:     "list_rename",
		}}, true
	case "list_rename":
		title := strings.TrimSpace(arg)
		if !hasCL || title == "" {
			return nil, true
		}
		return []page.Effect{
			page.Patch{Ref: cl.Ref(), Props: map[string]any{"title": title}},
			page.Status{Text: "Renamed list to " + title},
		}, true
	case "list_toggle_pin":
		if !hasCL {
			return nil, true
		}
		next := !cl.BoolProp("pinned")
		msg := "Unpinned " + TitleOf(cl)
		if next {
			msg = "Pinned " + TitleOf(cl)
		}
		return []page.Effect{
			page.Patch{Ref: cl.Ref(), Props: map[string]any{"pinned": next}},
			page.Status{Text: msg},
		}, true
	case "list_states_prompt":
		if !hasCL {
			return nil, true
		}
		return []page.Effect{page.Prompt{
			Title:   "List States",
			Body:    "Ordered state names separated by commas",
			Initial: FormatStatesCSV(cl),
			Hint:    "open, doing, done",
			Arg:     "list_states",
		}}, true
	case "list_states":
		if !hasCL {
			return nil, true
		}
		parsed := domain.ParseListStates(arg)
		return []page.Effect{
			page.Patch{Ref: cl.Ref(), Props: map[string]any{"states": parsed}},
			page.Status{Text: "Updated states for " + TitleOf(cl)},
		}, true
	case "list_edit":
		if !hasCL {
			return nil, true
		}
		return []page.Effect{page.Form{Record: cl}}, true
	}
	return nil, false
}
