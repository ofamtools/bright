package release

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// words are what a release says of itself. Mabuchii writes them more than once: from the tag, and later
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

// wrote are the properties for a release on which Mabuchii wrote these words.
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
			brings = append(brings, one.Line())
		}
	}
	return words{entry.Version, buildinfo.PlainText(entry.Summary), strings.Join(lines, "\n"), strings.Join(brings, "\n")}
}

// refOf is the record of a thing, for those that are records. Actions and built-in pages are none.
func refOf(t domain.ReleaseThing) (domain.Ref, bool) {
	kind := map[string]string{"setting": "setting", "key": "binding", "noun": "noun"}[t.Sort]
	return domain.Ref{Kind: kind, ID: t.ID}, kind != "" && t.What != "gone"
}

func broughtBy(diff domain.Release) []domain.ReleaseThing {
	var out []domain.ReleaseThing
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
			out = append(out, domain.ReleaseThing{
				What: what, Sort: sort, Title: cmp.Or(item.Now.Title, item.Now.Action, item.Now.ID), ID: item.Now.ID, Before: before, After: after,
			})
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
