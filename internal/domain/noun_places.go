package domain

import (
	"slices"
	"strings"
)

// A noun says in ShowInDotBarProp whether its records are dots on the records they are linked
// to. It is about the compact strip only: the record page and dot.list have every link.
const (
	ShowInDotBarProp = "showInDotBar"

	DotBarAlways = "always" // also when the noun does not say
	DotBarLive   = "live"   // only while it runs, as a pane with a terminal
	DotBarNever  = "never"
)

// DotBar is what the noun says about dots, DotBarAlways when it does not say.
func (n NounSchema) DotBar() string {
	switch v := strings.ToLower(strings.TrimSpace(n.ShowInDotBar)); v {
	case DotBarLive, DotBarNever:
		return v
	case "false", "off", "no":
		return DotBarNever
	}
	return DotBarAlways
}

// InDotBar is true when a record of this noun is a dot. live says that it runs now.
func (n NounSchema) InDotBar(live bool) bool {
	mode := n.DotBar()
	return mode == DotBarAlways || mode == DotBarLive && live
}

// A noun says in ShowPageProp which page shows one of its records when a link to it is
// followed. The words are those of OpensOnProp, which is about enter on the record itself.
// ShowPagesProp overrides it for one page that the link is on, such as {"tasks": "show"}.
const (
	ShowPageProp  = "showPage"
	ShowPagesProp = "showPages"
)

// ShowPage is the page that shows a record of this noun, HomeShow when the noun does not
// say. from are the names of the place that the link is on, the most exact first.
func (r Record) ShowPage(from ...string) string {
	if over, ok := r.Props[ShowPagesProp].(map[string]any); ok {
		for _, name := range from {
			if v := strings.TrimSpace(FormatValue(over[name])); v != "" {
				return v
			}
		}
	}
	if v := strings.TrimSpace(r.StringProp(ShowPageProp)); v != "" {
		return v
	}
	return HomeShow
}

// TemplateProp is how a custom page or a view of shape show is laid out.
const (
	TemplateProp  = "template"
	TemplateStack = "stack" // one column, also when nothing is said
	TemplateNav   = "nav"   // the sections in a list on the left, the content beside it
)

// Templates are all of them, in the order that cycling goes through.
func Templates() []string { return []string{TemplateStack, TemplateNav} }

// Template is the template of a page or a view.
func (r Record) Template() string {
	if v := strings.ToLower(strings.TrimSpace(r.StringProp(TemplateProp))); slices.Contains(Templates(), v) {
		return v
	}
	return TemplateStack
}

// NextTemplate is the one after now, around the end.
func NextTemplate(now string) string {
	all := Templates()
	return all[(slices.Index(all, now)+1)%len(all)]
}
