package renderer

import (
	"bytes"
	"fmt"
	"html"
	"strings"

	"bright/internal/tui/value"
)

// ExportFormat is what Export writes.
type ExportFormat uint8

const (
	Plain ExportFormat = iota
	ANSI
	HTML
)

// Export writes a tree with all its layers as text, for tests, for the clipboard and for the web.
func (r *cells) Export(tree LayoutTree, theme value.Theme, format ExportFormat) ([]byte, error) {
	if format > HTML {
		return nil, fmt.Errorf("there is no export format %d", format)
	}
	page := tree.Viewport()
	grid := r.Paint(tree, page, theme, "")
	for layer := 1; layer < tree.Layers(); layer++ {
		at, top := r.PaintLayer(tree, layer, theme, "")
		for y := range top.H {
			for x := range top.W {
				grid.Cells[(at.Y-page.Y+y)*grid.W+at.X-page.X+x] = top.At(x, y)
			}
		}
	}
	var out bytes.Buffer
	if format == HTML {
		out.WriteString("<pre>")
	}
	for y := range grid.H {
		writeLine(&out, grid.Cells[y*grid.W:(y+1)*grid.W], format)
		out.WriteByte('\n')
	}
	if format == HTML {
		out.WriteString("</pre>\n")
	}
	return out.Bytes(), nil
}

func writeLine(out *bytes.Buffer, line []value.Cell, format ExportFormat) {
	for from := 0; from < len(line); {
		look, to := line[from], from
		var text strings.Builder
		for ; to < len(line) && line[to].Fg == look.Fg && line[to].Bg == look.Bg && line[to].Attrs == look.Attrs; to++ {
			if line[to].Rune != 0 {
				text.WriteRune(line[to].Rune)
			}
		}
		switch format {
		case Plain:
			out.WriteString(text.String())
		case ANSI:
			fmt.Fprintf(out, "\x1b[0%s%s%sm%s\x1b[0m", ansiAttrs(look.Attrs), ansiColor(38, look.Fg), ansiColor(48, look.Bg), text.String())
		case HTML:
			fmt.Fprintf(out, "<span style=%q>%s</span>", css(look), html.EscapeString(text.String()))
		}
		from = to
	}
}

func ansiAttrs(attrs uint16) string {
	out := ""
	for i, code := range []string{";1", ";2", ";3", ";4", ";7", ";9"} {
		if attrs&(1<<i) != 0 {
			out += code
		}
	}
	return out
}

func ansiColor(what int, c value.Color) string {
	switch text := value.FormatColor(c); {
	case text == "":
		return ""
	case text[0] == '@':
		return fmt.Sprintf(";%d;5;%s", what, text[1:])
	}
	return fmt.Sprintf(";%d;2;%d;%d;%d", what, c>>16&255, c>>8&255, c&255)
}

func css(c value.Cell) string {
	out := ""
	for _, side := range []struct {
		name  string
		color value.Color
	}{{"color", c.Fg}, {"background", c.Bg}} {
		if text := value.FormatColor(side.color); strings.HasPrefix(text, "#") {
			out += side.name + ":" + text + ";"
		}
	}
	for _, a := range []struct {
		bit  uint16
		rule string
	}{{value.Bold, "font-weight:bold;"}, {value.Dim, "opacity:.6;"}, {value.Italic, "font-style:italic;"}, {value.Underline, "text-decoration:underline;"}, {value.Strike, "text-decoration:line-through;"}} {
		if c.Attrs&a.bit != 0 {
			out += a.rule
		}
	}
	return out
}
