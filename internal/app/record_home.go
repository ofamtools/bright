package app

import (
	"fmt"
	"iter"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/review"
)

// homesBefore is where enter went before a noun could say it: the way that the setting
// domain.EnterOpensHomeSetting restores when it is off.
var homesBefore = map[string]string{
	"page": domain.HomeSelf, "summary_report": domain.HomeSource,
	"pane": "feed", "turn": "feed", "question": "decisions my_questions", "decision": "decisions", "task": "tasks",
}

// homeOf is where enter takes a record of this noun.
func (l *library) homeOf(kind string) string {
	if !l.ui.settingBool(domain.EnterOpensHomeSetting, true) {
		if home, ok := homesBefore[kind]; ok {
			return home
		}
		return domain.HomeShow
	}
	noun, ok := l.storedRecord(domain.Ref{Kind: "noun", ID: kind})
	if !ok {
		return domain.HomeShow
	}
	return noun.OpensOn()
}

// openHomeRef opens the record of ref where it is worked on, or as itself when it is gone.
func (a *App) openHomeRef(ref domain.Ref) {
	a.ui.leaveAbout()
	rec, ok := a.lib.storedRecord(ref)
	if !ok {
		rec, ok = a.liveRecord(ref)
	}
	if ok {
		a.openHome(rec)
		return
	}
	a.openRecordShow(ref)
}

// openHome goes to the page that the noun of rec names and puts the focus on rec there. A
// noun may name several places, with spaces between: the first that lists the record takes
// it. The record page is the last resort: for a noun that names none, for a record that no
// place lists, and for a record that already has the focus on its own page.
func (a *App) openHome(rec domain.Record) {
	places := strings.Fields(a.lib.homeOf(rec.Kind))
	for _, place := range places {
		id := a.homeTab(place, rec)
		if place == domain.HomeSelf && rec.Kind == "page" {
			id = a.ui.pageFor(rec)
		}
		if a.ui.onPage(id) && !a.ui.hasOverlay() {
			if f, _ := a.factsOf(id); f.HasFocused && f.Focused.Ref() == rec.Ref() {
				a.openRecordShow(rec.Ref()) // it is already in focus at its home
				return
			}
		}
	}
	var tried []string
	for _, place := range places {
		name, ok := a.openAt(place, rec)
		if ok {
			return
		}
		if name != "" {
			tried = append(tried, name)
		}
	}
	a.openRecordShow(rec.Ref())
	if len(tried) > 0 {
		a.ui.setStatus(fmt.Sprintf("%s does not list this %s · opened it as itself", strings.Join(tried, " and "), a.nounName(rec.Kind)), false)
	}
}

// openShowPage follows a link to rec: it goes to the page that the noun of rec names in
// showPage, or in showPages for the page that the link is on. The record page is the default,
// and the last resort when no named place lists the record.
func (a *App) openShowPage(rec domain.Record) {
	noun, _ := a.lib.storedRecord(domain.Ref{Kind: "noun", ID: rec.Kind})
	origin, _ := a.activeShowOrigin(string(a.ui.currentPage()))
	from := []string{origin}
	if head, _, ok := strings.Cut(origin, ":"); ok {
		from = append(from, head)
	}
	for _, place := range strings.Fields(noun.ShowPage(from...)) {
		if _, ok := a.openAt(place, rec); ok {
			return
		}
	}
	a.openRecordShow(rec.Ref())
}

// openAt shows rec at one place: a page of Mabuchii, a custom page, what it is about, or
// itself. It answers the name of the place, and whether rec is in front there now.
func (a *App) openAt(place string, rec domain.Record) (string, bool) {
	custom, isCustom := strings.CutPrefix(place, domain.HomeCustomPrefix)
	switch {
	case place == domain.HomeSelf && rec.Kind == "page":
		a.openCustomPage(rec.ID)
		return place, true
	case place == domain.HomeShow || place == domain.HomeSelf:
		a.openRecordShow(rec.Ref())
		return place, true
	case place == domain.HomeSource:
		return "", a.openSourceOf(rec)
	case isCustom:
		return a.openOnCustomPage(custom, rec)
	case place == string(pageProject):
		if !a.ui.settingBool(review.SettingProjectReviewPage, true) {
			return "", false
		}
		a.openProjectReview(rec.ID)
		return pageName(pageProject), true
	}
	return a.openOnPage(a.homeTab(place, rec), rec)
}

// openSourceOf follows a record that is about another one, such as a summary of a pane.
func (a *App) openSourceOf(rec domain.Record) bool {
	src := domain.Ref{Kind: rec.StringProp("sourceKind"), ID: rec.StringProp("sourceId")}
	if pane := rec.StringProp("paneId"); pane != "" {
		src = domain.Ref{Kind: "pane", ID: pane}
	}
	if src.Kind == "" || src.ID == "" || src.Kind == rec.Kind {
		return false
	}
	a.openHomeRef(src)
	return true
}

// openOnPage shows rec on a page of Mabuchii, when that page gets the focus onto it.
func (a *App) openOnPage(id pageID, rec domain.Record) (string, bool) {
	if _, ok := a.hosted.page(id); !ok {
		return fmt.Sprintf("%q (no page)", id), false
	}
	a.refreshCacheIfNeeded()
	was := a.revealed
	a.revealed = a.revealed.with(rec, id)
	a.tell(id, page.Reveal{Record: rec})
	searched := ""
	if f, _ := a.factsOf(id); !focusIsOn(f, rec) && a.ui.pageSearch() != "" {
		// The typed search hides it on that page. A search is not a saved filter: drop it.
		searched = " · search cleared"
		a.activeSearchBuf().Clear()
		a.refreshCacheIfNeeded()
		a.tell(id, page.Reveal{Record: rec})
	}
	if f, _ := a.factsOf(id); !focusIsOn(f, rec) {
		a.revealed = was
		return pageName(id), false
	}
	a.switchPage(id)
	a.revealed.landed()
	a.ui.setStatus(page.JoinHints(
		fmt.Sprintf("%s on %s%s", truncateTitle(firstText(rec.Title(), a.nounName(rec.Kind)), 40), pageName(id), searched),
		page.Hint("back", a.actionKey("ui.nav.back", defaultNavBackKey)),
		page.Hint("opens it as itself", a.actionKey("record.show", "g o")),
	), false)
	return pageName(id), true
}

// openOnCustomPage shows rec on a custom page, at the first line that names it.
func (a *App) openOnCustomPage(id string, rec domain.Record) (string, bool) {
	pg, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: id})
	if !ok {
		return fmt.Sprintf("the custom page %q (gone)", id), false
	}
	name := firstText(pg.Title(), id)
	a.tell(pageCustom, page.Show{Record: pg})
	a.tell(pageCustom, page.Reveal{Record: rec})
	if f, _ := a.factsOf(pageCustom); !focusIsOn(f, rec) {
		if shown, _ := a.hostedFacts(); a.ui.onPage(pageCustom) && shown.HasFocused {
			a.tell(pageCustom, page.Show{Record: shown.Focused})
		}
		return name, false
	}
	a.openCustomPage(id)
	a.tell(pageCustom, page.Reveal{Record: rec})
	a.ui.setStatus(page.JoinHints(
		fmt.Sprintf("%s on %s", truncateTitle(firstText(rec.Title(), a.nounName(rec.Kind)), 40), name),
		page.Hint("back", a.actionKey("ui.nav.back", defaultNavBackKey)),
		page.Hint("opens it as itself", a.actionKey("record.show", "g o")),
	), false)
	return name, true
}

// focusIsOn is true when the page has the focus on rec, on a row that belongs to it (the
// newest turn of a pane), or names it as its selected record of that noun (the run of a pipeline).
func focusIsOn(f page.Facts, rec domain.Record) bool {
	if f.Extra[rec.Kind] == rec.ID {
		return true
	}
	return f.HasFocused && (f.Focused.Ref() == rec.Ref() || f.Focused.StringProp(rec.Kind+"Id") == rec.ID)
}

// nounName is the name of one record of a noun, as its schema has it.
func (a *App) nounName(kind string) string {
	return strings.ReplaceAll(kind, "_", " ")
}

func firstText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// revealState is the record that enter went to. Its page lists it also when the search of
// the shell or the archive leaves it out of the loaded records, until enter goes elsewhere.
type revealState struct {
	rec     domain.Record
	page    pageID
	epoch   int64
	arrived bool
}

func (r *revealState) with(rec domain.Record, id pageID) *revealState {
	return &revealState{rec: rec, page: id, epoch: -1}
}

func (r *revealState) landed() {
	if r != nil {
		r.arrived = true
	}
}

// record is the revealed record when it is of this noun and its page is the one in front.
// It is read again when the store has changed; gone is true when it is no longer there.
func (r *revealState) record(kind string, front func(pageID) bool, epoch int64, read func(domain.Ref) (domain.Record, bool)) (rec domain.Record, ok, gone bool) {
	if r == nil || r.rec.Kind != kind || (r.arrived && !front(r.page)) {
		return domain.Record{}, false, false
	}
	if epoch != r.epoch {
		fresh, found := read(r.rec.Ref())
		if !found {
			return domain.Record{}, false, true
		}
		r.rec, r.epoch = fresh, epoch
	}
	return r.rec, true, false
}

// revealedOf is the revealed record when it is of this noun and its page is the one shown.
func (a *App) revealedOf(kind string) (domain.Record, bool) {
	rec, ok, gone := a.revealed.record(kind, a.ui.onPage, a.store.Latest().Number(), a.lib.storedRecord)
	if gone {
		a.revealed = nil
	}
	return a.shownCopy(rec), ok
}

// withRevealed adds the revealed record to a list of its noun that does not have it.
func (a *App) withRevealed(kind string, recs iter.Seq[domain.Record]) iter.Seq[domain.Record] {
	extra, ok := a.revealedOf(kind)
	if !ok {
		return recs
	}
	return func(yield func(domain.Record) bool) {
		seen := false
		for rec := range recs {
			seen = seen || rec.ID == extra.ID
			if !yield(rec) {
				return
			}
		}
		if !seen {
			yield(extra)
		}
	}
}
