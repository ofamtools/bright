package reply

import (
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

type KeptDraft struct {
	Thread domain.Ref `json:"thread"`
	Text   string     `json:"text"`
}

// Kept is the drafts of all threads, and the box that is open now.
type Kept struct {
	Drafts []KeptDraft `json:"drafts,omitempty"`
	Open   bool        `json:"open,omitempty"`
	Thread domain.Ref  `json:"thread"`
	Host   domain.Ref  `json:"host"`
	Place  string      `json:"place,omitempty"`
	Caret  int         `json:"caret,omitempty"`
}

func (b *Box) Keep() Kept {
	b.keep()
	k := Kept{Open: b.editing, Thread: b.target.Thread, Host: b.target.Host, Place: b.target.Place, Caret: b.text.Cursor()}
	for thread, text := range b.drafts {
		k.Drafts = append(k.Drafts, KeptDraft{thread, text})
	}
	return k
}

// Return takes the drafts back, and opens the box again where it was.
func (b *Box) Return(to Kept, now time.Time) {
	for _, d := range to.Drafts {
		if strings.TrimSpace(d.Text) != "" {
			b.drafts[d.Thread] = d.Text
		}
	}
	if to.Open {
		b.Open(Target{Thread: to.Thread, Host: to.Host, Place: to.Place}, now, false)
		b.text.SetCursor(to.Caret)
	}
}
