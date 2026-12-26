package pull

import (
	"encoding/json"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

type kept struct {
	Ref     domain.Ref `json:"ref"`
	Seen    time.Time  `json:"seen"`
	At      int        `json:"at,omitempty"`
	Top     int        `json:"top,omitempty"`
	Whole   int        `json:"whole"`
	Commit  string     `json:"commit,omitempty"`
	File    string     `json:"file,omitempty"`
	Back    int        `json:"back"`
	OnlyNew bool       `json:"onlyNew,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	if p.ref.IsZero() {
		return nil
	}
	k := kept{Ref: p.ref, Seen: p.seen, At: p.at, Top: p.top, Whole: p.whole, Commit: p.want, File: p.file, Back: p.back, OnlyNew: p.onlyNew}
	if p.held != nil {
		k.At, k.Top = p.held.At, p.held.Top
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	k := kept{Whole: -1, Back: -1}
	if !page.ReadKept(raw, &k) || k.Ref.IsZero() {
		return
	}
	*p = Page{ref: k.Ref, seen: k.Seen, whole: k.Whole, want: k.Commit, file: k.File, back: k.Back, onlyNew: k.OnlyNew, width: p.width, height: p.height}
	p.held = &k
	if rec, ok := p.record(s); ok {
		p.one.of(rec.StringProp("url"))
	}
}

// goBack puts the cursor where it was before an update, once everything above it is read.
func (p *Page) goBack(s page.Snapshot) {
	if p.held == nil || !p.one.In().Known || p.want != "" && p.commit.Key() != p.one.Key()+"#"+p.want {
		return
	}
	p.at, p.top = max(0, min(p.held.At, len(picks(p.rows(s)))-1)), max(0, p.held.Top)
	p.held = nil
}
