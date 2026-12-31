// Package indicators is what the Rendered Indicators Help shows: each sign on the screen, how often it is
// there, what it means and whose it is. How it looks is in view.json.
package indicators

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// View is the view record of the help.
func View() []byte { return view }

// Shown is what there is to show. Lit is the key of the sign that is highlighted, and At the group with the
// cursor. LitHint and Footer name the keys, which belong to the shell.
type Shown struct {
	Groups          []render.IndicatorGroup
	Lit             string
	At, W, H        int
	LitHint, Footer string
}

// Lines has a line for each kind of sign.
func Lines(groups []render.IndicatorGroup, lit string) []declarative.Line {
	nameW := 20
	for _, g := range groups {
		nameW = min(23, max(nameW, render.StringWidth(name(g))+1))
	}
	out := make([]declarative.Line, len(groups))
	for i, g := range groups {
		out[i] = declarative.Line{Key: g.Spec.Key, Values: func() []value.Field {
			mark := ""
			if g.Spec.Key == lit {
				mark = "✦ LIT "
			}
			return []value.Field{
				declarative.Toned("name", render.Truncate(name(g), nameW-1), g.Spec.ColorToken),
				{Name: "nameW", Value: value.IntOf(nameW)},
				declarative.Text("count", fmt.Sprintf("×%d", g.Count)),
				declarative.Text("category", "["+g.Spec.Category+"]"),
				declarative.Toned("mark", mark, g.Spec.ColorToken),
				declarative.Text("meaning", g.Spec.Meaning),
			}
		}}
	}
	return out
}

func name(g render.IndicatorGroup) string { return g.Spec.Glyph + " " + g.Spec.Label }

// Values are those around the list: the counts, what is highlighted, and the group with the cursor in full.
func Values(s Shown) []value.Field {
	total := 0
	for _, g := range s.Groups {
		total += g.Count
	}
	out := []value.Field{
		declarative.Text("summary", fmt.Sprintf(" %d types · %d on screen ", len(s.Groups), total)),
		declarative.Text("litHint", s.LitHint), declarative.Text("footer", s.Footer),
	}
	if s.Lit != "" {
		label, tone, count := s.Lit, "cyan", 0
		if i := slices.IndexFunc(s.Groups, func(g render.IndicatorGroup) bool { return g.Spec.Key == s.Lit }); i >= 0 {
			label, tone, count = s.Groups[i].Spec.Label, s.Groups[i].Spec.ColorToken, s.Groups[i].Count
		}
		out = append(out, declarative.Toned("lit", fmt.Sprintf(" ✦ HIGHLIGHTING: %s ×%d ", label, count), tone))
	}
	if s.H < 14 || s.At < 0 || s.At >= len(s.Groups) {
		return out
	}
	g, w, high := s.Groups[s.At], max(1, s.W-4), min(7, max(4, s.H/3))
	lines := append(render.Wrap(g.Spec.Meaning, w), owners(g, w)...)
	if room := high - 1; len(lines) > room {
		more := fmt.Sprintf(" (+%d more lines)", len(lines)-room)
		lines = lines[:room]
		lines[room-1] = render.Truncate(lines[room-1], max(w-len(more), 4)) + more
	}
	return append(out, value.Field{Name: "previewH", Value: value.IntOf(high)},
		declarative.Text("heading", fmt.Sprintf(" %s · %s · ×%d rendered ", name(g), g.Spec.Key, g.Count)),
		declarative.Text("first", strings.Join(lines[:min(1, len(lines))], "")),
		declarative.Text("rest", strings.Join(lines[min(1, len(lines)):], "\n")))
}

// owners names each owner once, or says where it stands when it has no name.
func owners(g render.IndicatorGroup, w int) []string {
	var names []string
	for _, own := range g.Owners {
		entry := own.Label
		switch {
		case own.Ref.IsZero() && entry == "":
			entry = fmt.Sprintf("row %d col %d", own.OwnerRect.Y+1, own.OwnerRect.X+1)
		case entry == "":
			entry = own.Ref.String()
		case !own.Ref.IsZero():
			entry = fmt.Sprintf("%s (%s)", entry, own.Ref)
		}
		if !slices.Contains(names, entry) {
			names = append(names, entry)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return render.Wrap("Owners: "+strings.Join(names, " · "), w)
}
