package app

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// storedOf is the record as it is stored. A page that shows a conversation has a copy of a
// turn, whose texts are made for reading. What leaves a page, to the inspector, a form or
// an action, is the stored record again, so that a copy is never shown as the record's
// properties and never saved.
func (l *library) storedOf(rec domain.Record) domain.Record {
	if rec.Kind == "turn" {
		if stored, ok := l.storedRecord(rec.Ref()); ok {
			return stored
		}
	}
	return rec
}

// storedFacts are a page's facts with the stored record in focus.
func (l *library) storedFacts(f page.Facts) page.Facts {
	if f.HasFocused {
		f.Focused = l.storedOf(f.Focused)
	}
	return f
}

// showsProperties reports whether the page in front lists the properties of records: such a
// page gets turns as they are stored.
func (u *uiState) showsProperties() bool { return u.onPage(pageData) || u.onPage(pageShow) }

// shownRecord is a record for the pages. Forms and actions use storedRecord.
func (a *App) shownRecord(ref domain.Ref) (domain.Record, bool) {
	rec, ok := a.lib.storedRecord(ref)
	if !ok {
		if vrec, vok := a.virtualFSRecord(ref); vok {
			return vrec, true
		}
		return domain.Record{}, false
	}
	return a.shownCopy(rec), true
}

func (a *App) shownCopy(rec domain.Record) domain.Record {
	if rec.Kind == "turn" && !a.ui.showsProperties() {
		return a.turnTexts.Shown([]domain.Record{rec})[0]
	}
	return rec
}
