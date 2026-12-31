package domain

import (
	"maps"
	"slices"
	"strings"
	"unicode"
)

const maxPageSlugLen = 64

// PageSlug derives a deterministic, URL-safe slug from a custom page title,
// returning "" when the title contains no letters or digits.
func PageSlug(title string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > maxPageSlugLen {
		slug = strings.TrimRight(slug[:maxPageSlugLen], "-")
	}
	return slug
}

// PreserveMarkdownCheckboxes preserves owner-ticked Markdown task list items
// (`- [x]`, `* [x]`, `+ [x]`, `1. [x]`) outside fenced code blocks when an
// incoming update writes an unchecked `[ ]` line with the same normalized label.
func PreserveMarkdownCheckboxes(existingBody, incomingBody string) string {
	if strings.TrimSpace(existingBody) == "" || strings.TrimSpace(incomingBody) == "" {
		return incomingBody
	}
	checked := map[string]bool{}
	walkMarkdownLines(existingBody, func(line, _ string, fenced bool) {
		if fenced {
			return
		}
		if _, isChecked, label, ok := parseMarkdownCheckboxLine(line); ok && isChecked {
			if norm := normalizeCheckboxLabel(label); norm != "" {
				checked[norm] = true
			}
		}
	})
	if len(checked) == 0 {
		return incomingBody
	}
	var out strings.Builder
	out.Grow(len(incomingBody))
	walkMarkdownLines(incomingBody, func(line, eol string, fenced bool) {
		if !fenced {
			if boxIdx, isChecked, label, ok := parseMarkdownCheckboxLine(line); ok && !isChecked {
				if checked[normalizeCheckboxLabel(label)] {
					line = line[:boxIdx+1] + "x" + line[boxIdx+2:]
				}
			}
		}
		out.WriteString(line)
		out.WriteString(eol)
	})
	return out.String()
}

func parseMarkdownCheckboxLine(line string) (boxIdx int, checked bool, label string, ok bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return 0, false, "", false
	}
	if line[i] == '-' || line[i] == '*' || line[i] == '+' {
		i++
	} else {
		start := i
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i == start || i >= len(line) || (line[i] != '.' && line[i] != ')') {
			return 0, false, "", false
		}
		i++
	}
	wsStart := i
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i == wsStart || i+3 > len(line) || line[i] != '[' || line[i+2] != ']' {
		return 0, false, "", false
	}
	switch line[i+1] {
	case 'x', 'X':
		checked = true
	case ' ':
		checked = false
	default:
		return 0, false, "", false
	}
	if after := i + 3; after >= len(line) || (line[after] != ' ' && line[after] != '\t') {
		return 0, false, "", false
	} else if lbl := strings.TrimSpace(line[after:]); lbl != "" {
		return i, checked, lbl, true
	}
	return 0, false, "", false
}

func normalizeCheckboxLabel(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// PreserveBlockCheckboxes preserves owner-ticked `"done": true` items inside
// declarative `blocks` JSON (`{"type":"checklist","items":[...]}`) across page updates.
func PreserveBlockCheckboxes(existingBlocks, incomingBlocks any) any {
	if existingBlocks == nil || incomingBlocks == nil {
		return incomingBlocks
	}
	checked := map[string]bool{}
	collectCheckedBlockLabels(existingBlocks, checked)
	if len(checked) == 0 {
		return incomingBlocks
	}
	return applyCheckedBlockLabels(incomingBlocks, checked)
}

var nestedBlockKeys = []string{"blocks", "children", "tabs", "sections", "columns"}

func collectCheckedBlockLabels(node any, checked map[string]bool) {
	switch v := node.(type) {
	case []any:
		for _, el := range v {
			collectCheckedBlockLabels(el, checked)
		}
	case []map[string]any:
		for _, el := range v {
			collectCheckedBlockLabels(el, checked)
		}
	case map[string]any:
		if strings.EqualFold(FormatValue(v["type"]), "checklist") {
			for _, item := range blockSlice(v["items"]) {
				if isBlockItemDone(item["done"]) {
					if norm := normalizeCheckboxLabel(blockItemLabel(item)); norm != "" {
						checked[norm] = true
					}
				}
			}
		}
		for _, k := range nestedBlockKeys {
			if child := v[k]; child != nil {
				collectCheckedBlockLabels(child, checked)
			}
		}
	}
}

func applyCheckedBlockLabels(node any, checked map[string]bool) any {
	switch v := node.(type) {
	case []any:
		out := make([]any, len(v))
		for i, el := range v {
			out[i] = applyCheckedBlockLabels(el, checked)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(v))
		for i, el := range v {
			if m, ok := applyCheckedBlockLabels(el, checked).(map[string]any); ok {
				out[i] = m
			} else {
				out[i] = el
			}
		}
		return out
	case map[string]any:
		cp := maps.Clone(v)
		if strings.EqualFold(FormatValue(cp["type"]), "checklist") && cp["items"] != nil {
			cp["items"] = applyCheckedChecklistItems(cp["items"], checked)
		}
		for _, k := range nestedBlockKeys {
			if child := cp[k]; child != nil {
				cp[k] = applyCheckedBlockLabels(child, checked)
			}
		}
		return cp
	default:
		return node
	}
}

func applyCheckedChecklistItems(raw any, checked map[string]bool) any {
	preserveItem := func(m map[string]any) map[string]any {
		if isBlockItemDone(m["done"]) || !checked[normalizeCheckboxLabel(blockItemLabel(m))] {
			return m
		}
		cp := maps.Clone(m)
		cp["done"] = true
		return cp
	}
	switch items := raw.(type) {
	case []any:
		out := slices.Clone(items)
		for i, el := range out {
			if m, ok := el.(map[string]any); ok {
				out[i] = preserveItem(m)
			}
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(items))
		for i, m := range items {
			out[i] = preserveItem(m)
		}
		return out
	default:
		return raw
	}
}

func blockSlice(raw any) []map[string]any {
	switch s := raw.(type) {
	case []map[string]any:
		return s
	case []any:
		out := make([]map[string]any, 0, len(s))
		for _, el := range s {
			if m, ok := el.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func blockItemLabel(item map[string]any) string {
	for _, k := range []string{"label", "title", "text"} {
		if s := strings.TrimSpace(FormatValue(item[k])); s != "" {
			return s
		}
	}
	return ""
}

func isBlockItemDone(val any) bool {
	switch v := val.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "on", "yes", "1", "done":
			return true
		}
	}
	return false
}
