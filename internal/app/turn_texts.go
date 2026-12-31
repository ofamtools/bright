package app

import (
	"context"
	"crypto/sha256"
	"maps"
	"reflect"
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

// Default memory bounds for turnTexts (overridden by turns.text_cache_mb and turns.plain_cache_mb).
const (
	defaultTurnTextCacheMB   = 16
	defaultTurnPlainCacheMB  = 4
	keepTurnTexts            = defaultTurnTextCacheMB << 20
	keepTurnPlain            = defaultTurnPlainCacheMB << 20
	defaultLiveRefreshPeriod = 2 * time.Second
)

// turnTexts gives pages the whole text of turns that Mabuchii has not stored. It reads the
// files of the agents in the background; until then a page shows what is stored.
type turnTexts struct {
	mu           sync.Mutex
	store        *store.Store
	limit        int
	plainLimit   int
	texts        map[string]turnCopy
	plain        map[string]plainAnswer // chrome-stripped answers, keyed by turn ID + content hash
	plainBytes   int
	shownCache   map[string]shownTurnEntry // memoized display copies for modified turns only
	nextGen      uint64
	size         int
	busy         bool
	arrived      bool
	redraw       func()
	all          bool            // the setting: all replies of a turn joined, as before
	allHarnesses string          // comma-separated harnesses that always show all intermediate replies
	liveRefresh  time.Duration   // refresh period for unfinished live turns (from turns.live_refresh_seconds)
	opened       map[string]bool // turns whose earlier replies are open
}

// turnOverlay stores only the 5 transcript-derived fields instead of pinning a cloned Props map.
type turnOverlay struct {
	prompt, promptSource, response, captureSource, note string
	hasPrompt, hasPromptSource, hasResponse, hasCapture bool
}

func overlayFromRecord(rec domain.Record) turnOverlay {
	o := turnOverlay{note: rec.StringProp(turntext.NoteProp)}
	if v, ok := rec.Props["prompt"]; ok && v != nil {
		if s, ok := v.(string); ok {
			o.prompt, o.hasPrompt = s, true
		} else {
			o.prompt, o.hasPrompt = domain.FormatValue(v), true
		}
	}
	if v, ok := rec.Props["promptSource"]; ok && v != nil {
		if s, ok := v.(string); ok {
			o.promptSource, o.hasPromptSource = s, true
		} else {
			o.promptSource, o.hasPromptSource = domain.FormatValue(v), true
		}
	}
	if v, ok := rec.Props["response"]; ok && v != nil {
		if s, ok := v.(string); ok {
			o.response, o.hasResponse = s, true
		} else {
			o.response, o.hasResponse = domain.FormatValue(v), true
		}
	}
	if v, ok := rec.Props["captureSource"]; ok && v != nil {
		if s, ok := v.(string); ok {
			o.captureSource, o.hasCapture = s, true
		} else {
			o.captureSource, o.hasCapture = domain.FormatValue(v), true
		}
	}
	return o
}

func (o turnOverlay) byteSize() int { return len(o.prompt) + len(o.response) }

func (o turnOverlay) sameDisplay(other turnOverlay) bool {
	return o.response == other.response && o.prompt == other.prompt && o.note == other.note
}

// turnCopy is what was read for a turn, as the turn was then.
type turnCopy struct {
	overlay turnOverlay
	gen     uint64
	of      time.Time
	checked time.Time
}

type shownTurnKey struct {
	propsPtr  uintptr
	propsLen  int
	respLen   int
	promptLen int
	updatedAt time.Time
	epoch     int64
	textGen   uint64
	opened    bool
	joinAll   bool
}

type shownTurnEntry struct {
	key shownTurnKey
	rec domain.Record
}

func newTurnTexts(st *store.Store, limit int, redraw func()) *turnTexts {
	return &turnTexts{
		store:      st,
		limit:      limit,
		plainLimit: keepTurnPlain,
		texts:      map[string]turnCopy{},
		redraw:     redraw,
	}
}

// setLimits updates the memory caps from live settings without disturbing existing entries
// unless the new cap is smaller than current usage.
func (t *turnTexts) setLimits(textLimit, plainLimit int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if textLimit > 0 {
		t.limit = textLimit
	}
	if plainLimit > 0 {
		t.plainLimit = plainLimit
		if t.plainBytes > t.plainLimit {
			t.plain = nil
			t.plainBytes = 0
		}
	}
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

func propsIdentity(props map[string]any) uintptr {
	if props == nil {
		return 0
	}
	return reflect.ValueOf(props).Pointer()
}

// shown is the turns as pages show them. Only copies change, never the records.
func (t *turnTexts) shown(turns []domain.Record) []domain.Record {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := turns
	var missing []domain.Record
	for i, turn := range turns {
		var overlay turnOverlay
		var hasOverlay bool
		var textGen uint64
		if turntext.Missing(turn) {
			have, ok := t.texts[turn.ID]
			if !ok || !have.of.Equal(turn.UpdatedAt) {
				missing = append(missing, turn)
			}
			if ok {
				overlay, hasOverlay, textGen = have.overlay, true, have.gen
			}
		} else if turntext.Live(turn) {
			have, ok := t.texts[turn.ID]
			if !ok || !have.of.Equal(turn.UpdatedAt) || time.Since(have.checked) >= t.refreshEvery() {
				missing = append(missing, turn)
			}
			if ok {
				overlay, hasOverlay, textGen = have.overlay, true, have.gen
			}
		}

		joinAll := t.all || domain.MatchesHarnessList(turn.StringProp("harness"), t.allHarnesses)
		opened := t.opened[turn.ID]
		key := shownTurnKey{
			propsPtr:  propsIdentity(turn.Props),
			propsLen:  len(turn.Props),
			respLen:   len(turn.StringProp("response")),
			promptLen: len(turn.StringProp("prompt")),
			updatedAt: turn.UpdatedAt,
			epoch:     turn.Epoch,
			textGen:   textGen,
			opened:    opened,
			joinAll:   joinAll,
		}
		if entry, ok := t.shownCache[turn.ID]; ok && entry.key == key {
			if &out[0] == &turns[0] {
				out = slices.Clone(turns)
			}
			out[i] = entry.rec
			continue
		}

		rec := turn
		cloned := false
		ensureClone := func() {
			if !cloned {
				rec = rec.Clone()
				cloned = true
			}
		}
		if hasOverlay {
			storedResponse := turn.StringProp("response")
			ensureClone()
			overlay.apply(rec, storedResponse)
		}
		if text, changed := t.screenAnswer(rec); changed {
			ensureClone()
			rec.Props["response"] = text
		}
		if !joinAll && domain.SeveralReplies(rec.StringProp("response")) {
			if patch, ok := domain.ReplyPatch(rec, opened); ok {
				ensureClone()
				maps.Copy(rec.Props, patch)
			}
		}
		if cloned {
			if &out[0] == &turns[0] {
				out = slices.Clone(turns)
			}
			out[i] = rec
			if t.shownCache == nil {
				t.shownCache = map[string]shownTurnEntry{}
			}
			t.shownCache[turn.ID] = shownTurnEntry{key: key, rec: rec}
		} else {
			delete(t.shownCache, turn.ID)
		}
	}
	if len(turns) > 1 && len(t.shownCache) > max(len(turns)*2, 256) {
		keep := make(map[string]bool, len(turns))
		for _, turn := range turns {
			keep[turn.ID] = true
		}
		for id := range t.shownCache {
			if !keep[id] {
				delete(t.shownCache, id)
			}
		}
	}
	if len(missing) > 0 && !t.busy && t.store != nil {
		t.busy = true
		go t.read(missing)
	}
	return out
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

// plainAnswer caches a chrome-stripped screen answer without pinning the raw response string.
// When WithoutChrome produced no change, unchanged is true and text stays empty.
type plainAnswer struct {
	fromSum   [32]byte
	text      string
	unchanged bool
}

// screenAnswer is the answer of a turn that was read from the screen, without the rules and
// status bars of the agent tool. An answer that the agent gave itself stays as it is.
func (t *turnTexts) screenAnswer(turn domain.Record) (string, bool) {
	answer := turn.StringProp("response")
	if answer == "" || domain.AnswerFromAgent(turn) {
		return answer, false
	}
	sum := sha256.Sum256([]byte(answer))
	have, ok := t.plain[turn.ID]
	if !ok || have.fromSum != sum {
		cleaned := signals.WithoutChrome(answer)
		unchanged := cleaned == answer
		entry := plainAnswer{fromSum: sum, unchanged: unchanged}
		if !unchanged {
			entry.text = cleaned
		}
		limit := t.plainLimit
		if limit <= 0 {
			limit = keepTurnPlain
		}
		if ok {
			t.plainBytes -= len(have.text)
		}
		if t.plain == nil || len(t.plain) >= 4000 || t.plainBytes+len(entry.text) > limit {
			t.plain = map[string]plainAnswer{}
			t.plainBytes = 0
		}
		if len(entry.text) <= limit {
			t.plain[turn.ID] = entry
			t.plainBytes += len(entry.text)
		}
		have = entry
	}
	if have.unchanged {
		return answer, false
	}
	return have.text, true
}

// apply writes the transcript-derived fields onto an already-cloned turn copy.
func (read turnOverlay) apply(out domain.Record, storedResponse string) {
	if read.hasPrompt {
		out.Props["prompt"] = read.prompt
	}
	if read.hasPromptSource {
		out.Props["promptSource"] = read.promptSource
	}
	if read.hasResponse {
		out.Props["response"] = read.response
	}
	if read.hasCapture {
		out.Props["captureSource"] = read.captureSource
	}
	if note := read.note; out.StringProp(domain.AnsweredWithProp) != "" && note != "" {
		out.Props[turntext.NoteProp] = note // where the answer is
	} else if note != "" {
		why := strings.TrimSpace(strings.TrimSuffix(note, "This is what Mabuchii stored."))
		switch {
		case strings.TrimSpace(storedResponse) == "":
			why += " Mabuchii has no answer saved for this turn."
		case turntext.CutShort(storedResponse):
			why += " This is the text that Mabuchii had saved; it is cut short."
		default:
			why += " This is the text that Mabuchii had saved."
		}
		out.Props[turntext.NoteProp] = why
	}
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
	overlay := overlayFromRecord(turn)
	prev, had := t.texts[turn.ID]
	t.size -= prev.overlay.byteSize()
	if t.size+overlay.byteSize() > t.limit {
		overlay = turnOverlay{note: "Too many texts are open to read this one from the agent's file. This is what Mabuchii stored."}
	}
	t.size += overlay.byteSize()
	changed := !had || !prev.overlay.sameDisplay(overlay)
	gen := prev.gen
	if !had || changed {
		t.nextGen++
		gen = t.nextGen
	}
	t.texts[turn.ID] = turnCopy{overlay: overlay, gen: gen, of: of, checked: time.Now()}
	return changed
}
