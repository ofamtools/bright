package form

import (
	"strings"

	"bright/internal/domain"
)

// Unsaved is the text of the form that is in no record yet: the field that is being written, and
// in a form for a new record all fields. It is empty when nothing would be lost.
func (p *Page) Unsaved() string {
	at := clamp(p.fieldIdx, len(p.fields))
	var lines []string
	typed := false
	for i, f := range p.fields {
		text := ""
		if p.draft && !f.IsAddRow {
			text = domain.FormatValue(f.Value)
		}
		if i == at && p.editingText {
			if now := p.editBuf.String(); p.draft || now != domain.FormatValue(f.Value) {
				text = now
			}
		}
		if text = strings.TrimSpace(text); text != "" {
			typed = typed || f.Type == domain.PropString || f.Type == domain.PropText || i == at && p.editingText
			lines = append(lines, f.Label+": "+text)
		}
	}
	if !typed {
		return ""
	}
	return strings.Join(lines, "\n")
}

// Unsaved is the prompt when it was changed here, or "".
func (p *Launch) Unsaved() string {
	if text := p.promptBuf.String(); text != p.givenPrompt {
		return text
	}
	return ""
}
