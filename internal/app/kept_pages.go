package app

import (
	"encoding/json"
	"maps"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// sharedWith are the pages whose state a modal shows, so that they come back before it opens.
var sharedWith = map[overlayKind]pageID{overlayTasks: pageTasks, overlayChecklist: pageChecklists, overlayToday: pageToday, overlayFiles: pageFiles, overlayCard: pageFeed, overlaySummary: pageFocus}

// keptPages gives each page its own part of what was kept before an update, when somebody needs
// the page for the first time. The pages that nobody opened keep theirs for the next update.
type keptPages struct {
	parts map[string]json.RawMessage
	used  map[string]bool
	see   func() page.Snapshot
	about domain.Ref // the record that the open modal was opened for
}

func (k *keptPages) hold(parts map[string]json.RawMessage, see func() page.Snapshot) {
	k.parts, k.see = maps.Clone(parts), see
}

func (k *keptPages) opened(ref domain.Ref) { k.about = ref }
func (k *keptPages) openedFor() domain.Ref { return k.about }

// wake gives a page its part, once.
func (k *keptPages) wake(name string, p page.Page) {
	if k.used == nil {
		k.used = map[string]bool{}
	}
	k.used[name] = true
	raw, ok := k.parts[name]
	if !ok {
		return
	}
	delete(k.parts, name) // first: Resume can need the page itself
	if keeper, ok := p.(page.Keeper); ok {
		guarded(func() { keeper.Resume(raw, k.see()) })
	}
}

// collect adds what a page keeps now to the parts for the next program.
func (k *keptPages) collect(name string, p page.Page, s page.Snapshot, into map[string]json.RawMessage) {
	if raw, waits := k.parts[name]; waits {
		into[name] = raw
		return
	}
	if keeper, ok := p.(page.Keeper); ok && k.used[name] {
		guarded(func() { keepPart(into, name, keeper.Keep(s)) })
	}
}

func keepPart(into map[string]json.RawMessage, name string, v any) {
	if v == nil {
		return
	}
	if raw, err := json.Marshal(v); err == nil {
		into[name] = raw
	}
}

// guarded runs one part of coming back. What goes wrong in it costs only that part.
func guarded(do func()) {
	defer func() { _ = recover() }()
	do()
}

func (h *pageHost) page(id pageID) (page.Page, bool) {
	p, ok := h.pages[id]
	if ok {
		h.kept.wake(string(id), p)
	}
	return p, ok
}

// standingModal is a modal that is not made anew each time it opens.
func (h *pageHost) standingModal(kind overlayKind) (page.Page, bool) {
	if kind == overlayPage && h.pageModal != "" {
		return h.page(h.pageModal)
	}
	p, ok := h.modals[kind]
	if ok {
		if id, shares := sharedWith[kind]; shares {
			h.page(id)
		}
	}
	return p, ok
}

func (h *pageHost) opened(ref domain.Ref) { h.kept.opened(ref) }

func (h *pageHost) keepPages(s page.Snapshot) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for id, p := range h.pages {
		h.kept.collect(string(id), p, s, out)
	}
	return out
}

func (h *pageHost) holdPages(parts map[string]json.RawMessage, see func() page.Snapshot) {
	h.kept.hold(parts, see)
}

// keepsPlace is whether a page comes back as it was. One that does not would come back empty.
func (h *pageHost) keepsPlace(id pageID) bool {
	_, ok := h.pages[id].(page.Keeper)
	return ok
}

// keptOverlay is a modal that shows a record or a list. Forms and pickers do not come back: they
// belong to an action that was under way.
type keptOverlay struct {
	Kind  string          `json:"kind"`
	About domain.Ref      `json:"about"`
	State json.RawMessage `json:"state,omitempty"`
}

func (h *pageHost) keepOverlay(kind overlayKind, s page.Snapshot) any {
	p, ok := h.modals[kind]
	if _, asks := h.dialogs.top(kind); asks || !ok {
		return nil // what waits for the answer of a dialog is gone with this program
	}
	k := keptOverlay{Kind: string(kind), About: h.kept.openedFor()}
	if keeper, ok := p.(page.Keeper); ok {
		k.State, _ = json.Marshal(keeper.Keep(s))
	}
	return k
}

func (h *pageHost) resumeOverlay(k keptOverlay, s page.Snapshot) {
	if keeper, ok := h.modals[overlayKind(k.Kind)].(page.Keeper); ok && k.State != nil {
		keeper.Resume(k.State, s)
	}
}

// unsaved gives the texts in the open forms and prompts that are in no record yet.
func (h *pageHost) unsaved() []unsavedText { return h.dialogs.unsaved() }
