package runlayer

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	maxWraps   = 3 // the answer of a tool can stand inside the answer of the proxy
	maxDepth   = 4
	nameFields = "name|tool_name|tool|title"
)

// Answer is what a tool gave: its data, the list in it, and its text.
type Answer struct {
	Raw    map[string]any   `json:"data,omitempty"`
	Items  []map[string]any `json:"-"`
	Text   string           `json:"text,omitempty"`
	Failed bool             `json:"failed,omitempty"`
}

// Fault is what a tool that failed says.
func (a Answer) Fault(tool string) error { return fmt.Errorf("%s says: %s", tool, short(a.Text)) }

func readAnswer(result map[string]any) Answer {
	var out Answer
	data := result
	for i := 0; i < maxWraps && isWrapped(data); i++ {
		if failed, _ := data["isError"].(bool); failed {
			out.Failed = true
		}
		out.Text = textOf(data)
		if inner, ok := data["structuredContent"].(map[string]any); ok {
			data = inner
			continue
		}
		data = dataIn(out.Text)
	}
	out.Raw, out.Items = data, listIn(data, 0)
	return out
}

// isWrapped is true for the answer of an MCP tool: a list of parts that each have a type. An empty
// list alone can be data of a service, so then something else has to show that it is one.
func isWrapped(v map[string]any) bool {
	parts, ok := v["content"].([]any)
	if ok && len(parts) == 0 {
		_, failed := v["isError"].(bool)
		return failed || v["structuredContent"] != nil
	}
	return ok && !slices.ContainsFunc(parts, func(p any) bool {
		part, _ := p.(map[string]any)
		kind, _ := part["type"].(string)
		return kind == ""
	})
}

func textOf(wrapped map[string]any) string {
	parts, _ := wrapped["content"].([]any)
	var texts []string
	for _, p := range parts {
		part, _ := p.(map[string]any)
		if s, ok := part["text"].(string); ok {
			texts = append(texts, s)
		}
	}
	return strings.Join(texts, "\n")
}

// dataIn reads a text that is JSON. Any other text has no data.
func dataIn(text string) map[string]any {
	v, err := decode([]byte(text))
	if err != nil {
		return nil
	}
	switch v := v.(type) {
	case map[string]any:
		return v
	case []any:
		return map[string]any{"items": v}
	}
	return nil
}

// listIn is the first list of objects, the one nearest to the top.
func listIn(v map[string]any, depth int) []map[string]any {
	keys := slices.Sorted(maps.Keys(v))
	for _, k := range keys {
		if items := objects(v[k]); len(items) > 0 {
			return items
		}
	}
	if depth >= maxDepth {
		return nil
	}
	for _, k := range keys {
		if inner, ok := v[k].(map[string]any); ok {
			if items := listIn(inner, depth+1); len(items) > 0 {
				return items
			}
		}
	}
	return nil
}

func objects(v any) []map[string]any {
	list, _ := v.([]any)
	var out []map[string]any
	for _, one := range list {
		if m, ok := one.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// named opens groups: an entry without a name that has a list stands for what is in the list.
func named(items []map[string]any, depth int) []map[string]any {
	var out []map[string]any
	for _, item := range items {
		if pickText(item, nameFields) != "" || depth >= maxDepth {
			out = append(out, item)
			continue
		}
		out = append(out, named(listIn(item, 0), depth+1)...)
	}
	return out
}
