// Package inherit computes and renders non-intrusive field inheritance suggestions
// on the generic Show page from linked neighbors (for example inheriting projectId
// or taskId from a related task or lane).
package inherit

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// SettingShowRelInherit enables 1-click/1-key inheritance suggestion chips on Show.
const SettingShowRelInherit = "ui.show_rel_inherit"

// Suggestion describes one non-intrusive field inheritance proposal derived from a neighbor.
type Suggestion struct {
	field, value, label     string
	sourceRef               domain.Ref
	sourceKind, sourceTitle string
}

func (s Suggestion) Field() string         { return s.field }
func (s Suggestion) Value() string         { return s.value }
func (s Suggestion) Label() string         { return s.label }
func (s Suggestion) SourceRef() domain.Ref { return s.sourceRef }
func (s Suggestion) SourceKind() string    { return s.sourceKind }
func (s Suggestion) SourceTitle() string   { return s.sourceTitle }

func (s Suggestion) complete() bool { return s.field != "" && s.value != "" }
func (s Suggestion) key() string    { return s.field + "=" + s.value }

// labelled falls back to the value when the suggestion has no label.
func (s Suggestion) labelled() Suggestion {
	s.label = cmp.Or(s.label, s.value)
	return s
}

// PatchEffect returns the page.Patch + status message that applies s to root.
func (s Suggestion) PatchEffect(root domain.Ref) []page.Effect {
	return []page.Effect{
		page.Patch{Ref: root, Props: map[string]any{s.field: s.value}, Status: true},
		page.Status{Text: "Inherited " + s.field + " = " + cmp.Or(s.label, s.value) + " from " + cmp.Or(s.sourceTitle, s.sourceKind)},
	}
}

// Bar holds cached inheritance suggestions and keyboard focus for one Show page.
type Bar struct {
	items   []Suggestion
	focused bool
	index   int
	enabled bool
}

func (b *Bar) Reset()              { b.focused, b.index = false, 0 }
func (b *Bar) Leave()              { b.focused = false }
func (b *Bar) Active() bool        { return b.focused && b.Has() }
func (b *Bar) Has() bool           { return b.enabled && len(b.items) > 0 }
func (b *Bar) Items() []Suggestion { return slices.Clone(b.items) }
func (b *Bar) Height() int {
	if b.Has() {
		return 2
	}
	return 0
}

func (b *Bar) Enter() bool {
	if !b.Has() {
		return false
	}
	b.focused = true
	b.index = max(0, min(b.index, len(b.items)-1))
	return true
}

func (b *Bar) Step(delta int) bool {
	if !b.Active() || len(b.items) == 0 {
		return false
	}
	n := len(b.items)
	b.index = ((b.index+delta)%n + n) % n
	return true
}

func (b *Bar) ApplyFocused(root domain.Ref) []page.Effect {
	if !b.Active() {
		return nil
	}
	return b.Apply(b.index, root)
}

func (b *Bar) Apply(i int, root domain.Ref) []page.Effect {
	if i < 0 || i >= len(b.items) {
		return nil
	}
	return b.items[i].PatchEffect(root)
}

// Refresh recomputes inheritance suggestions from g (called on refresh, never in Draw).
func (b *Bar) Refresh(g page.Graph, sc domain.NounSchema, labelOf func(domain.Ref) string, enabled bool) {
	b.enabled = enabled
	if !enabled {
		b.items, b.focused, b.index = nil, false, 0
		return
	}
	b.items = Compute(g, sc, labelOf)
	if len(b.items) == 0 {
		b.focused, b.index = false, 0
	} else {
		b.index = max(0, min(b.index, len(b.items)-1))
	}
}

// ApplyFacts exposes inheritance bar state in page.Facts.
func (b *Bar) ApplyFacts(f *page.Facts, root domain.Record) bool {
	if b.Has() {
		f.Extra["hasInherit"] = "true"
		f.Extra["inheritCount"] = strconv.Itoa(len(b.items))
	}
	if !b.Active() {
		return false
	}
	f.Extra["inInheritBar"], f.Extra["hubFocus"] = "true", "true"
	f.SetAcross(b.index)
	f.Focused, f.HasFocused = root, true
	delete(f.Extra, "property")
	return true
}

// Draw paints the single-line inheritance chip strip inside area and returns rows used (0 or 2).
func (b *Bar) Draw(scr *render.Screen, area render.Rect, pal render.Palette, live bool) int {
	if !b.Has() || area.W < 16 || area.H <= 0 {
		return 0
	}
	x, y, right := area.X, area.Y, area.X+area.W
	bg := pal.Bg
	if b.Active() && live {
		bg = pal.FocusBg
		scr.FillRect(render.Rect{X: x, Y: y, W: area.W, H: 1}, ' ', pal.Text, bg, 0)
		if x > 0 {
			scr.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}
	cx := scr.DrawTruncated(x, y, right-x, "✦ Inherit ", pal.Amber, bg, vt.AttrBold)
	for i, sug := range b.items {
		if cx+6 >= right {
			break
		}
		lbl := fmt.Sprintf("+ %s: %s (%s)", sug.Field(), render.Truncate(sug.Label(), 18), render.Truncate(sug.SourceKind(), 10))
		fg, chipBG, bold := pal.Amber, pal.SurfaceHi, false
		if b.Active() && live && i == b.index {
			fg, chipBG, bold = pal.Bg, pal.Focus, true
		}
		cx = scr.DrawBadgeHitZone(cx, y, right, lbl, fg, chipBG, bold, "page", "inherit_chip", sug.key(), i) + 1
	}
	return min(area.H, 2)
}

// Compute derives up to 3 deduplicated inheritance suggestions for g.Root from neighbors.
func Compute(g page.Graph, sc domain.NounSchema, labelOf func(domain.Ref) string) []Suggestion {
	root := g.Root
	if root.Kind == "" || root.ID == "" {
		return nil
	}
	var out []Suggestion
	seen := map[string]bool{}
	add := func(c Suggestion) {
		if !c.complete() || len(out) >= 3 || seen[c.key()] {
			return
		}
		seen[c.key()] = true
		out = append(out, c.labelled())
	}
	resolve := func(kind, id string) string {
		if labelOf != nil {
			if lbl := strings.TrimSpace(labelOf(domain.Ref{Kind: kind, ID: id})); lbl != "" {
				return lbl
			}
		}
		return id
	}
	scan := func(field, targetKind string, list []page.Neighbor, rank func(string) int) {
		if root.Kind == targetKind || strings.TrimSpace(root.StringProp(field)) != "" || !acceptsProp(sc, root.Kind, field) {
			return
		}
		ordered := slices.Clone(list)
		slices.SortStableFunc(ordered, func(a, b page.Neighbor) int { return cmp.Compare(rank(a.Record.Kind), rank(b.Record.Kind)) })
		for _, n := range ordered {
			rec := n.Record
			if rec.Kind == targetKind && rec.ID != "" {
				add(Suggestion{field: field, value: rec.ID, label: cmp.Or(strings.TrimSpace(rec.Title()), rec.ID), sourceRef: rec.Ref(), sourceKind: rec.Kind, sourceTitle: cmp.Or(strings.TrimSpace(rec.Title()), rec.Kind)})
			} else if val := strings.TrimSpace(rec.StringProp(field)); val != "" {
				add(Suggestion{field: field, value: val, label: resolve(targetKind, val), sourceRef: rec.Ref(), sourceKind: rec.Kind, sourceTitle: cmp.Or(strings.TrimSpace(rec.Title()), rec.Kind)})
			}
		}
	}
	both := append(slices.Clone(g.Direct), g.Indirect...)
	scan("projectId", "project", both, projectSourceRank)
	scan("taskId", "task", g.Direct, taskSourceRank)
	return out
}

func acceptsProp(sc domain.NounSchema, kind, prop string) bool {
	if _, ok := sc.PropertySpec(prop); ok {
		return true
	}
	if len(sc.Properties) > 0 {
		return false
	}
	switch kind {
	case "lane", "pane", "turn", "document", "task", "pr", "link", "context", "code_file", "snippet", "decision", "question", "comment", "artifact", "dir", "file", "page", "run":
		return true
	}
	return false
}

func projectSourceRank(kind string) int {
	switch kind {
	case "project":
		return 0
	case "task":
		return 1
	case "lane":
		return 2
	case "dir":
		return 3
	case "pane":
		return 4
	default:
		return 5
	}
}

func taskSourceRank(kind string) int {
	switch kind {
	case "task":
		return 0
	case "lane":
		return 1
	case "pane":
		return 2
	case "turn":
		return 3
	default:
		return 4
	}
}
