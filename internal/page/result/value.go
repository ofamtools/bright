package result

import (
	"bytes"
	"encoding/json"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// value is any data as JSON has it, with the fields of an object in their own order.
type value struct {
	fields []field
	items  []value
	list   bool
	object bool
	plain  any // a text, number, yes or no, or nothing
	raw    json.RawMessage
}

// field is one named value of an object.
type field struct {
	name string
	val  value
}

func valueOf(data any) value {
	raw, err := json.Marshal(data)
	if err != nil {
		return value{plain: domain.FormatValue(data)}
	}
	return parse(raw)
}

func parse(raw json.RawMessage) value {
	v := value{raw: raw}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return v
	}
	switch tok {
	case json.Delim('['):
		v.list = true
		for dec.More() {
			var item json.RawMessage
			if dec.Decode(&item) != nil {
				break
			}
			v.items = append(v.items, parse(item))
		}
	case json.Delim('{'):
		v.object = true
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				break
			}
			var item json.RawMessage
			if dec.Decode(&item) != nil {
				break
			}
			v.fields = append(v.fields, field{name.(string), parse(item)})
		}
	default:
		v.plain = tok
	}
	return v
}

func (v value) isPlain() bool    { return !v.list && !v.object }
func (v value) isObject() bool   { return v.object }
func (v value) all() []field     { return v.fields }
func (v value) entries() []value { return v.items }

func (v value) get(name string) value {
	for _, f := range v.fields {
		if f.name == name {
			return f.val
		}
	}
	return value{}
}

// text is a plain value as people read it. A list of plain values is joined.
func (v value) text() string {
	if v.list {
		var out []string
		for _, item := range v.items {
			if text := item.text(); text != "" {
				out = append(out, text)
			}
		}
		return strings.Join(out, ", ")
	}
	if v.object {
		return ""
	}
	switch p := v.plain.(type) {
	case nil:
		return ""
	case bool:
		if p {
			return "yes"
		}
		return "no"
	case json.Number:
		return p.String()
	}
	return domain.FormatValue(v.plain)
}

// record is the value as a record: an object with a noun, an id and properties.
func (v value) record() (domain.Record, bool) {
	if !v.object || !v.get("props").object {
		return domain.Record{}, false
	}
	var rec domain.Record
	if json.Unmarshal(v.raw, &rec) != nil || rec.Kind == "" || rec.ID == "" {
		return domain.Record{}, false
	}
	return rec, true
}

// ref is the value as the name of a record.
func (v value) ref() domain.Ref {
	return domain.Ref{Kind: v.get("kind").text(), ID: v.get("id").text()}
}

// objects reports whether this is a list with at least one object in it.
func (v value) objects() bool {
	for _, item := range v.items {
		if item.object {
			return true
		}
	}
	return false
}

const inlineMax = 60 // a longer text gets lines of its own

// markdown writes the value for reading: a label and its value per line, and a heading for
// each part.
func (v value) markdown() string {
	var b strings.Builder
	v.write(&b, 2)
	return strings.TrimSpace(b.String())
}

func (v value) write(b *strings.Builder, level int) {
	switch {
	case v.list:
		for _, item := range v.items {
			if rec, ok := item.record(); ok {
				b.WriteString("- " + rec.Title() + " `" + rec.Ref().String() + "`\n")
			} else if item.object {
				item.write(b, level)
				b.WriteString("\n")
			} else {
				b.WriteString("- " + item.text() + "\n")
			}
		}
	case v.object:
		var parts []field
		for _, f := range v.fields {
			text := f.val.text()
			switch {
			case f.val.object || f.val.objects() || strings.Contains(text, "\n"):
				parts = append(parts, f)
			case text == "" && f.val.list:
				b.WriteString("**" + domain.HumanName(f.name) + ":** none\n")
			case text != "":
				b.WriteString("**" + domain.HumanName(f.name) + ":** " + text + "\n")
			}
		}
		for _, f := range parts {
			b.WriteString("\n" + strings.Repeat("#", min(level, 4)) + " " + domain.HumanName(f.name) + "\n")
			if rec, ok := f.val.record(); ok {
				b.WriteString(rec.Title() + " `" + rec.Ref().String() + "`\n")
			} else if f.val.isPlain() {
				b.WriteString("```\n" + strings.TrimRight(f.val.text(), "\n") + "\n```\n")
			} else {
				f.val.write(b, level+1)
			}
		}
	default:
		b.WriteString(v.text() + "\n")
	}
}

func plainValue(text string) value { return value{plain: text} }
