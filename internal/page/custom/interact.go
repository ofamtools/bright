package custom

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

// blockStep is one step on the way to a block: the list that it is in and its place there.
type blockStep struct {
	field string // "" for the blocks of the page, "blocks" of a section or tab, or "tabs"
	index int
}

// check is one checkbox of a page: an item of a checklist, or a line "- [ ] " of a text. at
// names its place, and set ticks it in the blocks or lines that it was read from.
type check struct {
	at, label string
	done      bool
	set       func(done bool)
}

// checksOf lists the checkboxes of a page. It reads a copy, so the record stays as it is.
func checksOf(rec domain.Record) []check {
	all, _ := checksIn(rec)
	return all
}

// checksIn also answers how to get the properties to write, once some are set.
func checksIn(rec domain.Record) (all []check, props func() map[string]any) {
	if !hasBlocks(rec) {
		body := rec.StringProp("body")
		all = markdownChecks("", body, func(text string) { body = text })
		return all, func() map[string]any { return map[string]any{"body": body} }
	}
	root, _ := cloneValue(blocksOf(rec.Props["blocks"])).([]any)
	return blockChecks(root, nil), func() map[string]any { return map[string]any{"blocks": root} }
}

func blockChecks(blocks []any, path []blockStep) []check {
	var all []check
	for i, raw := range blocks {
		blk, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		at := stepTo(path, i)
		// nested makes a list that is written as text a real one, so that a tick in it is kept.
		nested := func(m map[string]any, field string) []any {
			in := blocksOf(m[field])
			if in != nil {
				m[field] = in
			}
			return in
		}
		switch typeOf(blk) {
		case "checklist":
			for n, rawItem := range nested(blk, "items") {
				item, ok := rawItem.(map[string]any)
				if !ok {
					continue
				}
				all = append(all, check{at: checkAt(at, n), label: itemLabel(item), done: domain.Truthy(item["done"]), set: func(done bool) { item["done"] = done }})
			}
		case "text", "markdown":
			text := domain.FormatValue(blk["text"])
			all = append(all, markdownChecks(pathKey(at), text, func(text string) { blk["text"] = text })...)
		case "section":
			all = append(all, blockChecks(nested(blk, "blocks"), at)...)
		case "tabs":
			for n, rawTab := range nested(blk, "tabs") {
				if tab, ok := rawTab.(map[string]any); ok {
					all = append(all, blockChecks(nested(tab, "blocks"), append(at[:len(at):len(at)], blockStep{"tabs", n}))...)
				}
			}
		}
	}
	return all
}

// markdownChecks lists the checkboxes of a text. write gets the whole text with one changed.
func markdownChecks(at, text string, write func(string)) []check {
	var all []check
	lines := strings.Split(text, "\n")
	inCode := false
	for i, raw := range lines {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
		}
		label, done, ok := boxOf(trim)
		if inCode || !ok {
			continue
		}
		box := strings.Index(raw, "- [") + len("- [")
		all = append(all, check{at: fmt.Sprintf("%s#%d", at, i), label: label, done: done, set: func(done bool) {
			mark := " "
			if done {
				mark = "x"
			}
			lines[i] = raw[:box] + mark + raw[box+1:]
			write(strings.Join(lines, "\n"))
		}})
	}
	return all
}

// boxOf reads a line such as "- [x] Label".
func boxOf(trim string) (label string, done, ok bool) {
	if label, ok = strings.CutPrefix(trim, "- [ ] "); ok {
		return label, false, true
	}
	if label, ok = strings.CutPrefix(strings.Replace(trim, "- [X] ", "- [x] ", 1), "- [x] "); ok {
		return label, true, true
	}
	return "", false, false
}

func ticked(all []check) (done, total int) {
	for _, c := range all {
		if c.done {
			done++
		}
	}
	return done, len(all)
}

// tick turns a checkbox over from what the owner saw. The page is read again when it is saved,
// so what others changed stays; the box is found by its place, or by its label when it moved.
func tick(rec domain.Record, a action) page.Change {
	said := "Ticked · "
	if a.done {
		said = "Not done · "
	}
	return page.Change{Ref: rec.Ref(), Said: said + a.label + " · u undoes it", Make: func(now domain.Record) (map[string]any, error) {
		all, props := checksIn(now)
		var same []check
		for _, c := range all {
			if c.label != a.label {
				continue
			}
			if c.at == a.id {
				same = []check{c}
				break
			}
			same = append(same, c)
		}
		if len(same) != 1 {
			return nil, errors.New("the page changed just now, and it is not clear any more which line that is")
		}
		same[0].set(!a.done)
		return props(), nil
	}}
}

// tickTask marks a task done, or not done. Its subtasks stay as they are: the page does not
// show them.
func tickTask(ref domain.Ref, s page.Snapshot) []page.Effect {
	if rec, ok := s.Record(ref); ok && rec.StringProp("status") == "done" {
		return []page.Effect{page.Run{Action: "record.set", Args: map[string]any{"kind": ref.Kind, "id": ref.ID, "key": "status", "value": "todo"}}}
	}
	return []page.Effect{page.Run{Action: "task.complete", Args: map[string]any{"id": ref.ID, "cascadeSubtasks": false}}}
}

var webAddress = regexp.MustCompile("https?://[^\\s<>()\\[\\]\"'`|]+")

// linkIn is the first web address in a text, if there is one.
func linkIn(text string) action {
	if url := strings.TrimRight(webAddress.FindString(text), ".,;:!?*_"); url != "" {
		return action{kind: actLink, label: url}
	}
	return action{}
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneValue(val)
		}
		return out
	}
	return v
}

// blocksOf is a list of blocks, items or tabs, also when it is written as JSON text.
func blocksOf(raw any) []any {
	if text, ok := raw.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(text), &parsed) == nil {
			raw = parsed
		}
	}
	switch x := raw.(type) {
	case []any:
		return x
	case []map[string]any:
		out := make([]any, len(x))
		for i, m := range x {
			out[i] = m
		}
		return out
	}
	return nil
}

func decodeBlocks(raw any) []map[string]any {
	var out []map[string]any
	for _, it := range blocksOf(raw) {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// hasBlocks reports whether the page shows its blocks. A page of blocks without any shows its body.
func hasBlocks(rec domain.Record) bool {
	kind := strings.ToLower(strings.TrimSpace(rec.StringProp("pageKind")))
	return (kind == "blocks" || kind == "") && len(decodeBlocks(rec.Props["blocks"])) > 0
}

func typeOf(blk map[string]any) string {
	return strings.ToLower(strings.TrimSpace(domain.FormatValue(blk["type"])))
}

func itemLabel(item map[string]any) string {
	return cmp.Or(domain.FormatValue(item["label"]), domain.FormatValue(item["text"]))
}

func stepTo(path []blockStep, i int) []blockStep {
	field := ""
	if len(path) > 0 {
		field = "blocks"
	}
	return append(path[:len(path):len(path)], blockStep{field, i})
}

func pathKey(path []blockStep) string {
	var b strings.Builder
	for _, st := range path {
		fmt.Fprintf(&b, "/%s%d", st.field, st.index)
	}
	return b.String()
}

func checkAt(path []blockStep, item int) string { return fmt.Sprintf("%s#%d", pathKey(path), item) }

// queryRecords are the last changed records of a noun. where keeps those with the given values,
// and "!done" means any value but that one.
func queryRecords(s page.Snapshot, kind string, limit int, where map[string]any) []domain.Record {
	if kind == "" {
		return nil
	}
	fetch := limit
	if len(where) > 0 {
		fetch = max(limit, 200)
	}
	var out []domain.Record
	for _, rec := range s.Latest(kind, fetch) {
		if matches(rec, where) && len(out) < limit {
			out = append(out, rec)
		}
	}
	return out
}

func matches(rec domain.Record, where map[string]any) bool {
	for key, raw := range where {
		want, not := strings.CutPrefix(strings.TrimSpace(domain.FormatValue(raw)), "!")
		got := rec.StringProp(key)
		switch key {
		case "id":
			got = rec.ID
		case "kind":
			got = rec.Kind
		}
		if strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(want)) == not {
			return false
		}
	}
	return true
}
