package whatsnew

import (
	"cmp"
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type keptRelease struct {
	Version string    `json:"version"`
	Row     list.Kept `json:"row"`
}

type kept struct {
	Row       list.Kept    `json:"row"`
	Open      bool         `json:"open,omitempty"`
	OnlyToTry bool         `json:"onlyToTry,omitempty"`
	Scroll    int          `json:"scroll,omitempty"`
	Shown     domain.Ref   `json:"shown"`
	Release   *keptRelease `json:"release,omitempty"`
}

func recordID(rows []domain.Record) func(int) string {
	return func(i int) string { return rows[i].ID }
}

func releaseRowID(rows []releaseRow) func(int) string {
	return func(i int) string {
		r := rows[i]
		return r.section + " " + cmp.Or(r.item.Now.ID, r.rec.ID)
	}
}

func (v *releaseView) keep(s page.Snapshot) *keptRelease {
	if !v.shown() {
		return nil
	}
	rows := v.rows(s)
	return &keptRelease{v.version, v.cursor.Keep(len(rows), releaseRowID(rows))}
}

func (v *releaseView) resume(k *keptRelease, s page.Snapshot) {
	if k == nil || k.Version == "" {
		return
	}
	v.show(k.Version)
	rows := v.rows(s)
	if len(rows) == 0 {
		v.close()
		return
	}
	v.cursor.Return(k.Row, len(rows), releaseRowID(rows))
}

func (p *Page) Keep(s page.Snapshot) any {
	rows := p.entries(s)
	return kept{
		Row: p.cursor.Keep(len(rows), recordID(rows)), Open: p.open, OnlyToTry: p.onlyToTry,
		Scroll: p.scroll, Shown: p.shown, Release: p.release.keep(s),
	}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.onlyToTry, p.shown = k.OnlyToTry, k.Shown
	rows := p.entries(s)
	p.cursor.Return(k.Row, len(rows), recordID(rows))
	if k.Open && len(rows) > 0 && rows[p.cursor.At(len(rows))].ID == k.Row.ID {
		p.open, p.scroll = true, max(0, k.Scroll)
	}
	p.release.resume(k.Release, s)
}
