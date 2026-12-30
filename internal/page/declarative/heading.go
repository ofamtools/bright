package declarative

import (
	"strconv"

	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

const (
	// DefaultHeadingSpaceBefore is the universal blank-line margin above a heading component.
	DefaultHeadingSpaceBefore = 1
	// DefaultHeadingSpaceAfter is the universal blank-line margin below a heading component.
	DefaultHeadingSpaceAfter = 1
	// DefaultHeadingHeight is the default vertical height of a heading (before + line + after).
	DefaultHeadingHeight = DefaultHeadingSpaceBefore + 1 + DefaultHeadingSpaceAfter
)

// expandComponents rewrites Mabuchii's reusable declarative view components (such as
// "heading" / "header") into primitive o-tui ViewParts before compilation.
func expandComponents(p views.ViewPart) views.ViewPart {
	switch p.Use {
	case "heading", "header":
		return expandHeading(p)
	}
	if len(p.Children) == 0 {
		return p
	}
	out := p
	out.Children = make([]views.ViewPart, len(p.Children))
	for i, child := range p.Children {
		out.Children[i] = expandComponents(child)
	}
	return out
}

// expandHeading expands a universal "heading" / "header" view component.
//
// Universal spacing default: 1 blank line before and 1 blank line after (height 3).
// Callers should omit spacing props by default; when a layout explicitly needs to remove or
// adjust surrounding whitespace, pass one of:
//   - spaceBefore (int, default 1): blank rows above the heading (0 removes top space)
//   - spaceAfter  (int, default 1): blank rows below the heading (0 removes bottom space)
//   - space       (int): shorthand setting both spaceBefore and spaceAfter when not overridden
//
// Supported content/style args: text, prop, meta, metaProp, tone (default "cyan"),
// weight (default "bold"), cut (default true), padLeft (default 0), gap (default 3),
// hit, hitID, and optional children (replacing the generated heading line).
// See docs/spec-view-components.md for full agent documentation.
func expandHeading(p views.ViewPart) views.ViewPart {
	before, after := DefaultHeadingSpaceBefore, DefaultHeadingSpaceAfter
	if n, ok := fieldInt(p.Args, "space"); ok {
		before, after = max(0, n), max(0, n)
	}
	if n, ok := fieldInt(p.Args, "spaceBefore"); ok {
		before = max(0, n)
	}
	if n, ok := fieldInt(p.Args, "spaceAfter"); ok {
		after = max(0, n)
	}
	padLeft, _ := fieldInt(p.Args, "padLeft")
	gap := 3
	if n, ok := fieldInt(p.Args, "gap"); ok {
		gap = max(0, n)
	}

	var rowChildren []views.ViewPart
	if len(p.Children) > 0 {
		rowChildren = make([]views.ViewPart, len(p.Children))
		for i, c := range p.Children {
			rowChildren[i] = expandComponents(c)
		}
	} else {
		primary := headingPrimaryText(p.Args)
		if meta, hasMeta := headingMetaText(p.Args); hasMeta {
			rowChildren = []views.ViewPart{{
				Use:      "line",
				Args:     value.Fields{{Name: "gap", Value: value.IntOf(gap)}},
				Children: []views.ViewPart{primary, meta},
			}}
		} else {
			rowChildren = []views.ViewPart{primary}
		}
	}

	var boxArgs value.Fields
	if padLeft > 0 {
		boxArgs = append(boxArgs, value.Field{
			Name: "pad",
			Value: value.ListOf(
				value.IntOf(0), value.IntOf(0), value.IntOf(0), value.IntOf(padLeft),
			),
		})
	}
	for _, k := range []string{"hit", "hitID", "fill"} {
		if f, ok := findField(p.Args, k); ok {
			boxArgs = append(boxArgs, f)
		}
	}
	headBox := views.ViewPart{Use: "box", Args: boxArgs, Children: rowChildren}

	if before == 0 && after == 0 {
		headBox.ID, headBox.Each, headBox.When = p.ID, p.Each, p.When
		return headBox
	}

	var tracks []value.FieldValue
	var kids []views.ViewPart
	if before > 0 {
		tracks = append(tracks, value.IntOf(before))
		kids = append(kids, views.ViewPart{Use: "box"})
	}
	tracks = append(tracks, value.IntOf(1))
	kids = append(kids, headBox)
	if after > 0 {
		tracks = append(tracks, value.IntOf(after))
		kids = append(kids, views.ViewPart{Use: "box"})
	}
	return views.ViewPart{
		Use:      "rows",
		ID:       p.ID,
		Each:     p.Each,
		When:     p.When,
		Args:     value.Fields{{Name: "tracks", Value: value.ListOf(tracks...)}},
		Children: kids,
	}
}

func headingPrimaryText(args value.Fields) views.ViewPart {
	var textArgs value.Fields
	hasTone, hasWeight, hasCut := false, false, false
	for _, f := range args {
		switch f.Name {
		case "text", "prop":
			textArgs = append(textArgs, f)
		case "tone":
			hasTone = true
			textArgs = append(textArgs, f)
		case "weight":
			hasWeight = true
			textArgs = append(textArgs, f)
		case "cut":
			hasCut = true
			textArgs = append(textArgs, f)
		}
	}
	if !hasTone {
		textArgs = append(textArgs, value.Field{Name: "tone", Value: value.TextOf("cyan")})
	}
	if !hasWeight {
		textArgs = append(textArgs, value.Field{Name: "weight", Value: value.TextOf("bold")})
	}
	if !hasCut {
		textArgs = append(textArgs, value.Field{Name: "cut", Value: value.BoolOf(true)})
	}
	return views.ViewPart{Use: "text", Args: textArgs}
}

func headingMetaText(args value.Fields) (views.ViewPart, bool) {
	if f, ok := findField(args, "metaProp"); ok {
		return views.ViewPart{
			Use: "text",
			Args: value.Fields{
				{Name: "prop", Value: f.Value},
				{Name: "tone", Value: value.TextOf("muted")},
			},
		}, true
	}
	if f, ok := findField(args, "meta"); ok {
		return views.ViewPart{
			Use: "text",
			Args: value.Fields{
				{Name: "text", Value: f.Value},
				{Name: "tone", Value: value.TextOf("muted")},
			},
		}, true
	}
	return views.ViewPart{}, false
}

func findField(fields value.Fields, name string) (value.Field, bool) {
	for _, f := range fields {
		if f.Name == name {
			return f, true
		}
	}
	return value.Field{}, false
}

func fieldInt(fields value.Fields, name string) (int, bool) {
	f, ok := findField(fields, name)
	if !ok {
		return 0, false
	}
	if n, ok := f.Value.Int(); ok {
		return int(n), true
	}
	if s := f.Value.String(); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
	}
	return 0, false
}
