package release

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/buildinfo"
	"bright/internal/domain"
)

// words are what a release says of itself. Bright writes them more than once: from the tag, and later
// from the copy in the program. What the owner changed stays.
type words struct{ version, summary, news, brings string }

func wordsOf(rel domain.Record) words {
	return words{rel.StringProp("version"), rel.StringProp("summary"), rel.StringProp("news"), rel.StringProp("brings")}
}

func (w words) title() string {
	switch {
	case w.version == "":
		return "The next release"
	case w.summary == "":
		return w.version
	}
	return w.version + ": " + w.summary
}

func (w words) sum(title string) string { return idOf("copy", title, w.summary, w.news, w.brings) }

// wrote are the properties for a release on which Bright wrote these words.
func (w words) wrote() map[string]any {
	return map[string]any{"version": w.version, "title": w.title(), "summary": w.summary, "news": w.news, "brings": w.brings, "copySum": w.sum(w.title())}
}

// over are the properties that change when these words are written over what a release says now. An empty
// word changes nothing. On a release that somebody edited only what is missing is filled in.
func (w words) over(rel domain.Record) map[string]any {
	was := wordsOf(rel)
	untouched := rel.StringProp("copySum") == was.sum(rel.Title())
	pick := func(now, next string) string {
		if untouched {
			return cmp.Or(next, now)
		}
		return cmp.Or(now, next)
	}
	next := words{cmp.Or(w.version, was.version), pick(was.summary, w.summary), pick(was.news, w.news), pick(was.brings, w.brings)}
	props := next.wrote()
	if !untouched {
		delete(props, "copySum")
		if rel.Title() != was.title() { // a title of its own
			delete(props, "title")
		}
	}
	for name, value := range props {
		if rel.StringProp(name) == value {
			delete(props, name)
		}
	}
	return props
}

// aboutIn is the title in the message of a tag, which begins with the name of the tag.
func aboutIn(message, tag string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, tag), ":"))
}

// inProgram are the words that the program brings along about a version.
func inProgram(entry buildinfo.ChangelogEntry) words {
	var lines []string
	for _, c := range entry.Changes {
		lines = append(lines, "- "+buildinfo.PlainText(c))
	}
	var brings []string
	if diff, ok := buildinfo.Release(entry.Version); ok {
		for _, one := range broughtBy(diff) {
			brings = append(brings, one.line())
		}
	}
	return words{entry.Version, buildinfo.PlainText(entry.Summary), strings.Join(lines, "\n"), strings.Join(brings, "\n")}
}

// brought is one thing that a release brings, changes or takes away.
type brought struct{ what, sort, title, id, before, after string }

func (b brought) line() string {
	parts := []string{b.what + " " + b.sort, b.title, b.id}
	switch {
	case b.before != "" || b.what == "changed":
		parts = append(parts, cmp.Or(b.before, "nothing")+" → "+cmp.Or(b.after, "nothing"))
	case b.after != "":
		parts = append(parts, b.after)
	}
	return strings.Join(parts, " · ")
}

// readBrought reads a line that line wrote. Whether the thing exists here is another matter.
func readBrought(line string) (brought, bool) {
	f := strings.Split(line, " · ")
	if len(f) < 3 {
		return brought{}, false
	}
	what, sort, ok := strings.Cut(f[0], " ")
	return brought{what: what, sort: sort, title: f[1], id: f[2]}, ok
}

// ref is the record of the thing, for those that are records. Actions and built-in pages are none.
func (b brought) ref() (domain.Ref, bool) {
	kind := map[string]string{"setting": "setting", "key": "binding", "noun": "noun"}[b.sort]
	return domain.Ref{Kind: kind, ID: b.id}, kind != "" && b.what != "gone"
}

func broughtBy(diff domain.Release) []brought {
	var out []brought
	add := func(sort string, items []domain.ReleaseItem, value func(domain.Builtin) string) {
		for _, item := range items {
			what, before, after := "gone", "", ""
			switch {
			case item.Was != nil:
				what, before, after = "changed", value(*item.Was), value(item.Now)
				if before == after { // of a key that works in other places now
					before, after = cmp.Or(item.Was.When, "always"), cmp.Or(item.Now.When, "always")
				}
			case item.What == "new":
				what, after = "new", value(item.Now)
			}
			out = append(out, brought{what, sort, cmp.Or(item.Now.Title, item.Now.Action, item.Now.ID), item.Now.ID, before, after})
		}
	}
	none := func(domain.Builtin) string { return "" }
	add("setting", diff.Settings, func(s domain.Builtin) string { return plainValue(s.Value) })
	add("key", diff.Keys, func(k domain.Builtin) string {
		if k.Key == "" || k.Mode == "" {
			return k.Key
		}
		return fmt.Sprintf("%s (%s)", k.Key, k.Mode)
	})
	add("action", diff.Actions, none)
	add("page", diff.Pages, none)
	add("noun", diff.Nouns, none)
	return out
}

// plainValue is a value of a setting on one line.
func plainValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		return map[bool]string{true: "on", false: "off"}[t]
	case []any, []string:
		return strings.Join(domain.Strings(t), ", ")
	case map[string]any:
		return fmt.Sprintf("%d values", len(t))
	}
	return strings.Join(strings.Fields(domain.FormatValue(v)), " ")
}
