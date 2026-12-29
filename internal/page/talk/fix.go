package talk

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// The commands that a page sends on to Fix, as names of page.Command.
const (
	FixWhich = "fixWhich" // which of its topics is wrong
	FixTo    = "fixTo"    // what it is about instead

	fixAdd  = "+add"
	fixNone = "-none"
)

// Fix changes what an exchange is about, one question at a time.
type Fix struct{ turnID, topicID string }

// Start asks what an exchange is about instead. When it has several topics and none of them
// is the chosen one, it first asks which one is wrong.
func (f *Fix) Start(ex Exchange, t Topics, chosen string) []page.Effect {
	*f = Fix{turnID: ex.Turn().ID}
	links := t.Of(ex.Turn().ID)
	for _, link := range links {
		if link.TopicID == chosen || len(links) == 1 {
			f.topicID = link.TopicID
			return f.ask(t)
		}
	}
	if len(links) == 0 {
		return f.ask(t)
	}
	pick := page.Pick{Title: "Which topic is wrong here?", Hint: "enter goes on", Arg: FixWhich}
	for _, link := range links {
		words := "the whole exchange"
		for _, part := range link.Parts {
			if part.In == "prompt" {
				words = part.Words
				if part.Last != "" {
					words += " … " + part.Last
				}
				break
			}
		}
		pick.Choices = append(pick.Choices, page.Choice{ID: link.TopicID, Label: t.Title(link.TopicID), Detail: words, Color: t.colorName(link.TopicID)})
	}
	pick.Choices = append(pick.Choices, page.Choice{ID: fixAdd, Label: "None is wrong, one is missing", Detail: "Add another topic to this exchange"})
	return []page.Effect{pick}
}

// Replaces reports whether a topic goes away, so that the exchange may leave a list of only
// that topic.
func (f *Fix) Replaces() bool { return f.topicID != "" }

func (f *Fix) ask(t Topics) []page.Effect {
	title := "What is this exchange about?"
	if f.topicID != "" {
		title = "Not about " + t.Title(f.topicID) + ", but about:"
	}
	pick := page.Pick{Title: title, Hint: "type to find one", Arg: FixTo, Create: "topic"}
	if f.topicID != "" {
		pick.Choices = append(pick.Choices, page.Choice{ID: fixNone, Label: "No topic", Detail: "Take " + t.Title(f.topicID) + " off this exchange"})
	}
	for _, rec := range t.All() {
		if rec.ID != f.topicID {
			pick.Choices = append(pick.Choices, page.Choice{ID: rec.ID, Label: rec.Title(), Detail: rec.StringProp("description"), Badge: t.Title(t.Parent(rec.ID)), Color: rec.StringProp("color")})
		}
	}
	return []page.Effect{pick}
}

// Do goes on with an answer. It is false for a command that is not from a Fix.
func (f *Fix) Do(in page.Command, t Topics, s page.Snapshot) ([]page.Effect, bool) {
	switch {
	case in.Name == FixWhich:
		if f.topicID = in.Arg; in.Arg == fixAdd {
			f.topicID = ""
		}
		return f.ask(t), true
	case in.Name != FixTo || f.turnID == "":
		return nil, in.Name == FixTo
	case in.Arg == fixNone:
		return []page.Effect{page.Run{Action: "topic.unlink", Args: map[string]any{"turnId": f.turnID, "id": f.topicID}}}, true
	}
	title := t.Title(in.Arg)
	if rec, ok := s.Record(domain.Ref{Kind: "topic", ID: in.Arg}); ok {
		title = rec.Title() // it was made just now
	}
	if f.topicID == "" {
		return []page.Effect{page.Run{Action: "topic.link", Args: map[string]any{"turnId": f.turnID, "topic": title}}}, true
	}
	return []page.Effect{page.Run{Action: "topic.change", Args: map[string]any{"turnId": f.turnID, "id": f.topicID, "topic": title}}}, true
}
