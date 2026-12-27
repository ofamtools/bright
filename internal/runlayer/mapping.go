package runlayer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// FieldMap says how the answer of a tool is read. Each source is a path such as channel.name or
// messages.0.text; a|b takes the first one that is there.
type FieldMap struct {
	Items string            `json:"items"` // the list; empty: the first list in the answer
	ID    string            `json:"id"`
	Props map[string]string `json:"props"` // property of the record: source
}

// Item is one thing of a service: its ID there, and properties for a record.
type Item struct {
	ID    string
	Props map[string]any
}

// Read takes the things out of an answer.
func (m FieldMap) Read(a Answer) []Item {
	items := a.Items
	if m.Items != "" {
		v, _ := pick(a.Raw, m.Items)
		if items = objects(v); items == nil {
			if one, ok := v.(map[string]any); ok {
				items = []map[string]any{one}
			}
		}
	}
	out := make([]Item, 0, len(items))
	for _, item := range items {
		it := Item{ID: pickText(item, m.ID), Props: map[string]any{}}
		if it.ID == "" {
			it.ID = Digest(item)
		}
		for name, source := range m.Props {
			if v, ok := pick(item, source); ok {
				it.Props[name] = v
			}
		}
		out = append(out, it)
	}
	return out
}

// Digest is a short name for a value: the same value has the same one.
func Digest(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func pick(item map[string]any, source string) (any, bool) {
	for path := range strings.SplitSeq(source, "|") {
		if v := at(item, strings.TrimSpace(path)); v != nil && v != "" {
			return v, true
		}
	}
	return nil, false
}

func pickText(item map[string]any, source string) string {
	v, _ := pick(item, source)
	return scalarText(v)
}

func at(v any, path string) any {
	if path == "" {
		return nil
	}
	for step := range strings.SplitSeq(path, ".") {
		switch in := v.(type) {
		case map[string]any:
			v = in[step]
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(in) {
				return nil
			}
			v = in[i]
		default:
			return nil
		}
	}
	return v
}

// scalarText is a text, number or yes/no as text, and nothing for a list or an object.
func scalarText(v any) string {
	switch v := v.(type) {
	case nil, map[string]any, []any:
		return ""
	case string:
		return v
	}
	return fmt.Sprint(v)
}

// Text is a value as text; empty for a list or an object.
func Text(v any) string { return scalarText(v) }

// Time reads RFC 3339, or seconds or milliseconds since 1970 as Slack gives them.
func Time(v any) (time.Time, bool) {
	text := scalarText(v)
	if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return t.UTC(), true
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	if n >= 1e12 {
		n /= 1000
	}
	return time.UnixMilli(int64(n * 1000)).UTC(), true
}

// Fill puts values into arguments: {{name}} alone becomes the value itself, inside a longer text it
// becomes text. An argument whose only value is missing is left out.
func Fill(args map[string]any, value func(name string) any) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		if filled := fill(v, value); filled != nil {
			out[k] = filled
		}
	}
	return out
}

func fill(v any, value func(string) any) any {
	switch v := v.(type) {
	case map[string]any:
		return Fill(v, value)
	case []any:
		out := make([]any, 0, len(v))
		for _, one := range v {
			if filled := fill(one, value); filled != nil {
				out = append(out, filled)
			}
		}
		return out
	case string:
		if name, ok := strings.CutPrefix(v, "{{"); ok {
			if name, ok = strings.CutSuffix(name, "}}"); ok && !strings.Contains(name, "{{") {
				if got := value(strings.TrimSpace(name)); got != "" {
					return got
				}
				return nil
			}
		}
		return fillText(v, value)
	}
	return v
}

func fillText(text string, value func(string) any) string {
	var b strings.Builder
	for {
		before, rest, ok := strings.Cut(text, "{{")
		name, after, closed := strings.Cut(rest, "}}")
		if !ok || !closed {
			return b.String() + text
		}
		b.WriteString(before)
		switch got := value(strings.TrimSpace(name)).(type) {
		case []string:
			b.WriteString(strings.Join(got, ", "))
		default:
			b.WriteString(scalarText(got))
		}
		text = after
	}
}

// Channels reads a list of channel names, separated by commas or lines. * stands for all.
func Channels(text string) []string {
	var out []string
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if name = channelName(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func channelName(name string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "#"))
}

// Watched is true for a channel in the list, or for each one when the list has *.
func Watched(channels []string, name string) bool {
	return slices.Contains(channels, "*") || slices.Contains(channels, channelName(name))
}

// writingWords are verbs in the names of tools that change something out there.
var writingWords = []string{"add", "archive", "assign", "create", "delete", "edit", "invite", "join", "leave", "post", "react", "remove", "reply", "schedule", "send", "set", "update", "upload", "write"}

// PickReader chooses the tool to read with, among those that a search found: one of server that does
// not write by its name. It gives "" when none is sure.
func PickReader(found []Found, server string) string {
	server = strings.ToLower(strings.TrimSpace(server))
	for _, f := range found {
		words := wordsIn(f.Name)
		if slices.ContainsFunc(words, func(w string) bool { return slices.Contains(writingWords, w) }) {
			continue
		}
		if server == "" || strings.EqualFold(f.Server, server) || slices.Contains(words, server) {
			return f.Name
		}
	}
	return ""
}

// wordsIn are the words of a name such as slack_send_message or slackSendMessage.
func wordsIn(name string) []string {
	var b strings.Builder
	small := false
	for _, r := range name {
		if small && unicode.IsUpper(r) {
			b.WriteByte(' ')
		}
		small = unicode.IsLower(r)
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.FieldsFunc(b.String(), func(r rune) bool { return !unicode.IsLetter(r) })
}
