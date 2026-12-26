package custom

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/queues"
	"bright/internal/render"
	"bright/internal/vt"
)

// line is one laid-out row of a page.
type line struct {
	text  string
	fg    vt.Color
	bg    vt.Color
	attrs vt.Attr
	rule  bool
}

func pageLines(rec domain.Record, width int, pal render.Palette, s page.Snapshot) []line {
	w := max(16, width)
	kind := strings.ToLower(strings.TrimSpace(rec.StringProp("pageKind")))
	if kind == "blocks" || (kind == "" && rec.Props["blocks"] != nil) {
		if lines := blockLines(rec.Props["blocks"], w, pal, s); len(lines) > 0 {
			return lines
		}
	}
	body := rec.StringProp("body")
	if strings.TrimSpace(body) == "" {
		if summary := strings.TrimSpace(rec.StringProp("summary")); summary != "" {
			body = summary
		} else {
			return []line{{text: "(empty page — press e to edit or update via `bright page update`)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic}}
		}
	}
	return markdownLines(body, w, pal)
}

func markdownLines(md string, width int, pal render.Palette) []line {
	rawLines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var out []line
	inCode := false
	for _, raw := range rawLines {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			if inCode {
				lang := strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				lbl := "── code ──"
				if lang != "" {
					lbl = "── " + lang + " ──"
				}
				out = append(out, line{text: lbl, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			} else {
				out = append(out, line{text: "", fg: pal.Muted, bg: pal.Bg})
			}
			continue
		}
		if inCode {
			for _, wl := range render.Wrap("  "+raw, width) {
				out = append(out, line{text: wl, fg: pal.Emerald, bg: pal.Surface})
			}
			continue
		}
		switch {
		case trim == "":
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
		case trim == "---" || trim == "***" || trim == "___":
			out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
		case strings.HasPrefix(trim, "### "):
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "### "), width) {
				out = append(out, line{text: wl, fg: pal.Cyan, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "## "):
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "## "), width) {
				out = append(out, line{text: wl, fg: pal.Accent, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "# "):
			for _, wl := range render.Wrap(strings.TrimPrefix(trim, "# "), width) {
				out = append(out, line{text: wl, fg: pal.Amber, bg: pal.Bg, attrs: vt.AttrBold})
			}
		case strings.HasPrefix(trim, "> "):
			for _, wl := range render.Wrap("│ "+strings.TrimPrefix(trim, "> "), width) {
				out = append(out, line{text: wl, fg: pal.Amber, bg: pal.Surface})
			}
		case strings.HasPrefix(trim, "- [x] ") || strings.HasPrefix(trim, "- [X] "):
			for _, wl := range render.Wrap("  ✓ "+trim[6:], width) {
				out = append(out, line{text: wl, fg: pal.Emerald, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "- [ ] "):
			for _, wl := range render.Wrap("  ○ "+trim[6:], width) {
				out = append(out, line{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* "):
			for _, wl := range render.Wrap("  • "+trim[2:], width) {
				out = append(out, line{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		case strings.HasPrefix(trim, "|") && strings.HasSuffix(trim, "|"):
			fg := pal.TextDim
			var attrs vt.Attr
			if strings.Contains(trim, "---") {
				fg = pal.Border
			}
			out = append(out, line{text: render.Truncate(trim, width), fg: fg, bg: pal.Surface, attrs: attrs})
		default:
			for _, wl := range render.Wrap(raw, width) {
				out = append(out, line{text: wl, fg: pal.Text, bg: pal.Bg})
			}
		}
	}
	return out
}

// blockLines lays out a JSON blocks page. A records block lists the latest records of a noun.
func blockLines(raw any, width int, pal render.Palette, s page.Snapshot) []line {
	blocks := decodeBlocks(raw)
	if len(blocks) == 0 {
		return nil
	}
	var out []line
	for _, blk := range blocks {
		typ := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["type"])))
		switch typ {
		case "heading":
			txt := domain.FormatValue(blk["text"])
			lvl := 2
			if f, ok := blk["level"].(float64); ok && f > 0 {
				lvl = int(f)
			}
			fg := pal.Accent
			if lvl == 1 {
				fg = pal.Amber
			} else if lvl >= 3 {
				fg = pal.Cyan
			}
			if len(out) > 0 && out[len(out)-1].text != "" {
				out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})
			}
			for _, wl := range render.Wrap(txt, width) {
				out = append(out, line{text: wl, fg: fg, bg: pal.Bg, attrs: vt.AttrBold})
			}

		case "text", "markdown":
			out = append(out, markdownLines(domain.FormatValue(blk["text"]), width, pal)...)

		case "callout":
			tone := strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["tone"])))
			fg := pal.Cyan
			switch tone {
			case "success", "ok", "emerald":
				fg = pal.Emerald
			case "warn", "warning", "amber":
				fg = pal.Amber
			case "danger", "error", "rose":
				fg = pal.Rose
			}
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: "▌ " + title, fg: fg, bg: pal.Surface, attrs: vt.AttrBold})
			}
			for _, wl := range render.Wrap("▌ "+domain.FormatValue(blk["text"]), width) {
				out = append(out, line{text: wl, fg: pal.Text, bg: pal.Surface})
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "kv":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for _, it := range decodeBlocks(blk["items"]) {
				k := domain.FormatValue(it["key"])
				v := domain.FormatValue(it["value"])
				fg := pal.Text
				if tone := strings.TrimSpace(domain.FormatValue(it["tone"])); tone != "" {
					fg = pal.SemanticColor(tone)
				}
				row := fmt.Sprintf("  %-18s %s", render.Truncate(k, 18), v)
				for _, wl := range render.Wrap(row, width) {
					out = append(out, line{text: wl, fg: fg, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "checklist":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			for _, it := range decodeBlocks(blk["items"]) {
				done := domain.Truthy(it["done"])
				lbl := cmp.Or(domain.FormatValue(it["label"]), domain.FormatValue(it["text"]))
				glyph := "○ "
				fg := pal.Text
				if done {
					glyph = "✓ "
					fg = pal.Emerald
				}
				for _, wl := range render.Wrap("  "+glyph+lbl, width) {
					out = append(out, line{text: wl, fg: fg, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "table":
			if title := strings.TrimSpace(domain.FormatValue(blk["title"])); title != "" {
				out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			}
			cols := domain.Strings(blk["columns"])
			var rows [][]string
			if rawRows, ok := blk["rows"].([]any); ok {
				for _, rr := range rawRows {
					rows = append(rows, domain.Strings(rr))
				}
			}
			colCount := len(cols)
			for _, rr := range rows {
				if len(rr) > colCount {
					colCount = len(rr)
				}
			}
			if colCount > 0 {
				colW := max(8, (width-2)/colCount)
				fmtRow := func(cells []string) string {
					var b strings.Builder
					b.WriteString(" ")
					for i := 0; i < colCount; i++ {
						cell := ""
						if i < len(cells) {
							cell = cells[i]
						}
						cell = render.Truncate(cell, max(4, colW-2))
						fmt.Fprintf(&b, "%-*s", colW, cell)
					}
					return strings.TrimRight(b.String(), " ")
				}
				if len(cols) > 0 {
					out = append(out, line{text: fmtRow(cols), fg: pal.Amber, bg: pal.Surface, attrs: vt.AttrBold})
					out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
				}
				for _, rr := range rows {
					out = append(out, line{text: fmtRow(rr), fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "code":
			title := strings.TrimSpace(domain.FormatValue(blk["title"]))
			lang := strings.TrimSpace(domain.FormatValue(blk["lang"]))
			hdr := "── code ──"
			if title != "" {
				hdr = "── " + title + " ──"
			} else if lang != "" {
				hdr = "── " + lang + " ──"
			}
			out = append(out, line{text: hdr, fg: pal.Cyan, bg: pal.Surface, attrs: vt.AttrBold})
			code := strings.ReplaceAll(domain.FormatValue(blk["code"]), "\r\n", "\n")
			for _, cl := range strings.Split(code, "\n") {
				for _, wl := range render.Wrap("  "+cl, width) {
					out = append(out, line{text: wl, fg: pal.Emerald, bg: pal.Surface})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "records":
			rKind := strings.TrimSpace(domain.FormatValue(blk["kind"]))
			limit := 15
			if f, ok := blk["limit"].(float64); ok && f > 0 {
				limit = int(f)
			}
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), "Live "+rKind+" records")
			out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			if rKind != "" {
				if recs := s.Latest(rKind, limit); len(recs) > 0 {
					for _, r := range recs {
						st := cmp.Or(r.StringProp("status"), r.StringProp("runStatus"), r.Kind)
						row := fmt.Sprintf("  %-12s %s", render.Truncate(st, 12), r.Title())
						out = append(out, line{text: render.Truncate(row, width), fg: pal.SemanticColor(st), bg: pal.Bg})
					}
				} else {
					out = append(out, line{text: "  (no matching records)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "run":
			rec, ok := blockRun(blk, s)
			title := cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), rec.Title(), "Run")
			out = append(out, line{text: title, fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			if !ok {
				out = append(out, line{text: "  (it has not run yet)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
			} else {
				for _, step := range queues.StepTexts(rec, s, width) {
					out = append(out, line{text: step, fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "pipeline":
			id := domain.FormatValue(blk["id"])
			pipe, ok := s.Record(domain.Ref{Kind: "pipeline", ID: id})
			out = append(out, line{text: cmp.Or(strings.TrimSpace(domain.FormatValue(blk["title"])), pipe.Title(), id), fg: pal.Blue, bg: pal.Bg, attrs: vt.AttrBold})
			if !ok {
				out = append(out, line{text: "  (there is no such pipeline)", fg: pal.Muted, bg: pal.Bg, attrs: vt.AttrItalic})
			} else {
				for _, text := range queues.StartTexts(pipe, s) {
					out = append(out, line{text: "  " + text, fg: pal.Text, bg: pal.Bg})
				}
			}
			out = append(out, line{text: "", fg: pal.Text, bg: pal.Bg})

		case "divider":
			out = append(out, line{rule: true, fg: pal.Border, bg: pal.Bg})
		}
	}
	return out
}

// blockRun is the run with that id, or the last one of a pipeline.
func blockRun(blk map[string]any, s page.Snapshot) (domain.Record, bool) {
	if id := domain.FormatValue(blk["id"]); id != "" {
		return s.Record(domain.Ref{Kind: "run", ID: id})
	}
	var last domain.Record
	for rec := range s.Records("run") {
		if rec.StringProp("pipelineId") == domain.FormatValue(blk["pipelineId"]) && (last.ID == "" || rec.CreatedAt.After(last.CreatedAt)) {
			last = rec
		}
	}
	return last, last.ID != ""
}

func decodeBlocks(raw any) []map[string]any {
	if raw == nil {
		return nil
	}
	if s, ok := raw.(string); ok {
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err == nil {
			raw = parsed
		}
	}
	list, ok := raw.([]any)
	if !ok {
		if mlist, ok2 := raw.([]map[string]any); ok2 {
			return mlist
		}
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
