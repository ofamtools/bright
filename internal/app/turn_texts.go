package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turntext"
)

// keepTurnTexts bounds the texts that the app holds in memory, in bytes.
const (
	keepTurnTexts            = 16 << 20
	defaultLiveRefreshPeriod = 2 * time.Second
)

// turnTexts gives pages the whole text of turns that Mabuchii has not stored. It reads the
// files of the agents in the background; until then a page shows what is stored.
type turnTexts struct {
	mu           sync.Mutex
	store        *store.Store
	limit        int
	texts        map[string]turnCopy
	plain        map[string]plainAnswer // answers read from the screen, without the tool's own lines
	size         int
	busy         bool
	arrived      bool
	redraw       func()
	all          bool            // the setting: all replies of a turn joined, as before
	allHarnesses string          // comma-separated harnesses that always show all intermediate replies
	liveRefresh  time.Duration   // refresh period for unfinished live turns (from turns.live_refresh_seconds)
	opened       map[string]bool // turns whose earlier replies are open
}

// turnCopy is what was read for a turn, as the turn was then.
type turnCopy struct {
	turn    domain.Record
	of      time.Time
	checked time.Time
}

func newTurnTexts(st *store.Store, limit int, redraw func()) *turnTexts {
	return &turnTexts{store: st, limit: limit, texts: map[string]turnCopy{}, redraw: redraw}
}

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
		return a.turnTexts.shown([]domain.Record{rec})[0]
	}
	return rec
}

// news reports once that texts came in since the last call.
func (t *turnTexts) news() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	arrived := t.arrived
	t.arrived = false
	return arrived
}

func (t *turnTexts) refreshEvery() time.Duration {
	if t.liveRefresh > 0 {
		return t.liveRefresh
	}
	return defaultLiveRefreshPeriod
}

// shown is the turns as pages show them. Only copies change, never the records.
func (t *turnTexts) shown(turns []domain.Record) []domain.Record {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := turns
	var missing []domain.Record
	for i, turn := range turns {
		if turntext.Missing(turn) {
			have, ok := t.texts[turn.ID]
			if !ok || !have.of.Equal(turn.UpdatedAt) {
				missing = append(missing, turn)
			}
			if ok {
				if &out[0] == &turns[0] {
					out = slices.Clone(turns)
				}
				out[i] = withText(turn, have.turn)
			}
		} else if turntext.Live(turn) {
			have, ok := t.texts[turn.ID]
			if !ok || !have.of.Equal(turn.UpdatedAt) || time.Since(have.checked) >= t.refreshEvery() {
				missing = append(missing, turn)
			}
			if ok {
				if &out[0] == &turns[0] {
					out = slices.Clone(turns)
				}
				out[i] = withText(turn, have.turn)
			}
		}
		if text, changed := t.screenAnswer(out[i]); changed {
			if &out[0] == &turns[0] {
				out = slices.Clone(turns)
			}
			out[i] = out[i].Clone()
			out[i].Props["response"] = text
		}
		if answered := t.answered(out[i]); len(answered.Props) != 0 && !t.all && !domain.MatchesHarnessList(out[i].StringProp("harness"), t.allHarnesses) {
			if &out[0] == &turns[0] {
				out = slices.Clone(turns)
			}
			out[i] = answered
		}
	}
	if len(missing) > 0 && !t.busy && t.store != nil {
		t.busy = true
		go t.read(missing)
	}
	return out
}

// answered is the copy of a turn with several replies: its response is the last one, or all
// of them when the owner opened them. For a turn with one reply it is empty.
func (t *turnTexts) answered(turn domain.Record) domain.Record {
	if !domain.SeveralReplies(turn.StringProp("response")) {
		return domain.Record{}
	}
	if t.opened[turn.ID] {
		return domain.WithEarlierReplies(turn)
	}
	return domain.WithLastReply(turn)
}

// joinAll follows the global and per-harness settings that show all replies joined.
func (t *turnTexts) joinAll(on bool, harnesses string) {
	t.mu.Lock()
	t.all, t.allHarnesses = on, harnesses
	t.mu.Unlock()
}

// toggleReplies opens or closes the earlier replies of a turn, and reports whether they are
// open now.
func (t *turnTexts) toggleReplies(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.opened == nil {
		t.opened = map[string]bool{}
	}
	t.opened[id] = !t.opened[id]
	t.arrived = true // the pages take new copies
	return t.opened[id]
}

// plainAnswer is a screen answer as it was cleaned.
type plainAnswer struct {
	text string
	from string // the answer that was cleaned
}

// screenAnswer is the answer of a turn that was read from the screen, without the rules and
// status bars of the agent tool. An answer that the agent gave itself stays as it is.
func (t *turnTexts) screenAnswer(turn domain.Record) (string, bool) {
	answer := turn.StringProp("response")
	if answer == "" || domain.AnswerFromAgent(turn) {
		return answer, false
	}
	have, ok := t.plain[turn.ID]
	if !ok || have.from != answer {
		if t.plain == nil || len(t.plain) > 4000 {
			t.plain = map[string]plainAnswer{}
		}
		have = plainAnswer{text: signals.WithoutChrome(answer), from: answer}
		t.plain[turn.ID] = have
	}
	return have.text, have.text != answer
}

// withText puts what was read into a copy of the turn as it is now. When there was nothing
// to read, the answer that Mabuchii stored stays the answer, and the reason goes into the
// note (turntext.NoteProp), which says plainly what the reader is looking at. A view shows
// the note after the answer; a place of one line leaves it out.
func withText(turn, read domain.Record) domain.Record {
	out := turn.Clone()
	for _, key := range []string{"prompt", "promptSource", "response", "captureSource"} {
		if v, ok := read.Props[key]; ok {
			out.Props[key] = v
		}
	}
	if note := read.StringProp(turntext.NoteProp); turn.StringProp(domain.AnsweredWithProp) != "" && note != "" {
		out.Props[turntext.NoteProp] = note // where the answer is
	} else if note != "" {
		why := strings.TrimSpace(strings.TrimSuffix(note, "This is what Mabuchii stored."))
		switch stored := turn.StringProp("response"); {
		case strings.TrimSpace(stored) == "":
			why += " Mabuchii has no answer saved for this turn."
		case turntext.CutShort(stored):
			why += " This is the text that Mabuchii had saved; it is cut short."
		default:
			why += " This is the text that Mabuchii had saved."
		}
		out.Props[turntext.NoteProp] = why
	}
	return out
}

func (t *turnTexts) read(turns []domain.Record) {
	slices.SortFunc(turns, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	got := turntext.All(context.Background(), t.store, turns)
	refresh := defaultLiveRefreshPeriod
	if t.store != nil {
		if rec, err := t.store.Get(context.Background(), domain.Ref{Kind: "setting", ID: domain.LiveRefreshSecondsSetting}); err == nil {
			if sec := rec.IntProp("value"); sec > 0 {
				refresh = time.Duration(sec) * time.Second
			}
		}
	}
	t.mu.Lock()
	t.liveRefresh = refresh
	changed := false
	for i, turn := range got {
		if t.keep(turn, turns[i].UpdatedAt) {
			changed = true
		}
	}
	t.busy = false
	if changed {
		t.arrived = true
	}
	t.mu.Unlock()
	if changed {
		t.redraw()
	}
}

// keep holds a text. When there is no more room, a turn keeps what is stored of it, so the
// same files are not read over and over. It reports whether the displayed text changed.
func (t *turnTexts) keep(turn domain.Record, of time.Time) bool {
	size := func(rec domain.Record) int { return len(rec.StringProp("prompt")) + len(rec.StringProp("response")) }
	prev, had := t.texts[turn.ID]
	t.size -= size(prev.turn)
	if t.size+size(turn) > t.limit {
		turn = domain.Record{ID: turn.ID, Props: map[string]any{turntext.NoteProp: "Too many texts are open to read this one from the agent's file. This is what Mabuchii stored."}}
	}
	t.size += size(turn)
	t.texts[turn.ID] = turnCopy{turn: turn, of: of, checked: time.Now()}
	if !had {
		return true
	}
	return prev.turn.StringProp("response") != turn.StringProp("response") ||
		prev.turn.StringProp("prompt") != turn.StringProp("prompt") ||
		prev.turn.StringProp(turntext.NoteProp) != turn.StringProp(turntext.NoteProp)
}
