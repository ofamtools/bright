package helpers

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// about is the call or the kind that has the focus, for the Inspector.
func (p *Page) about(now time.Time) *page.About {
	r, ok := p.row()
	switch {
	case p.open > 0 && p.call.ID == p.open:
		return p.aboutCall(p.call, now)
	case p.open > 0 || !ok:
		return nil
	case r.hidden:
		return &page.About{Title: r.title, Line: "hidden", Color: "muted", Facts: [][2]string{{"Calls", r.note}}, Keys: [][2]string{{"space", "show them"}}}
	case r.kind != "":
		return aboutKind(p.view.Kind(r.kind), r.call, now)
	}
	return p.aboutCall(r.call, now)
}

func (p *Page) aboutCall(c domain.AICall, now time.Time) *page.About {
	a := &page.About{Title: c.Title(), Line: howItWent(c, now), Color: stateColor(c.State)}
	fact := func(name, text string) {
		if text != "" {
			a.Facts = append(a.Facts, [2]string{name, text})
		}
	}
	fact("For", c.About)
	fact("Started by", c.StartedBy)
	fact("Run", c.Run)
	fact("Model", modelOf(c))
	fact("Started", c.StartedAt.Local().Format("Jan 2 15:04:05"))
	if !c.EndedAt.IsZero() {
		fact("Ended", c.EndedAt.Local().Format("Jan 2 15:04:05"))
	}
	a.Facts = append(a.Facts, uses(c)...)
	fact("Result", c.Result)
	fact("Error", c.Error)
	texts := map[string]string{
		domain.AITextKept: "kept for " + strconv.Itoa(p.view.TextDays) + " days", domain.AITextRemoved: "removed", domain.AITextNever: "not kept",
	}
	fact("Texts", texts[c.TextState])

	if c.State == domain.AIRunning {
		a.Keys = append(a.Keys, [2]string{"x", "stop it"})
	}
	if p.open > 0 {
		a.Keys = append(a.Keys, [2]string{"o", "all of the texts"})
	} else {
		a.Keys = append(a.Keys, [2]string{"enter", "open it"})
	}
	if len(c.Refs) > 0 {
		a.Keys = append(a.Keys, [2]string{"a", "what it is about"})
	}
	if p.open > 0 {
		a.Keys = append(a.Keys, [2]string{"esc", "back"})
	}
	return a
}

func aboutKind(k domain.AIKindState, last domain.AICall, now time.Time) *page.About {
	a := &page.About{Title: domain.AIKindName(k.Kind), Line: "off", Color: "muted", Facts: [][2]string{{"Runs", k.Note}}}
	if k.On {
		a.Line, a.Color = "on", "emerald"
	}
	if k.Blocked != "" {
		a.Line, a.Color = "on, but off limits", "rose"
		a.Facts = append(a.Facts, [2]string{"Does nothing", k.Blocked})
	}
	if k.Asks != "" {
		a.Facts = append(a.Facts, [2]string{"Asks", k.Asks})
	}
	a.Facts = append(a.Facts, [2]string{"Changed by", settingsText(k.Settings)})
	today := plural(k.Today, "call")
	if k.Tokens > 0 {
		today += ", " + domain.TokenCount(k.Tokens) + " tokens"
	}
	a.Facts = append(a.Facts, [2]string{"Today", today})
	if last.ID == 0 {
		a.Facts = append(a.Facts, [2]string{"Last", "none yet"})
		return a
	}
	a.Facts = append(a.Facts, [2]string{"Last", fmt.Sprintf("%s, %s", last.StartedAt.Local().Format("Jan 2 15:04"), howItWent(last, now))})
	a.Keys = [][2]string{{"enter", "open the last one"}}
	if len(last.Refs) > 0 {
		a.Keys = append(a.Keys, [2]string{"a", "what the last one is about"})
	}
	return a
}

func settingsText(titles []string) string {
	word := "the setting "
	if len(titles) > 1 {
		word = "the settings "
	}
	return word + "“" + strings.Join(titles, "” and “") + "”"
}

func stateColor(state string) string {
	switch state {
	case domain.AIRunning:
		return "amber"
	case domain.AIDone:
		return "emerald"
	case domain.AIStopped:
		return "muted"
	}
	return "rose"
}
