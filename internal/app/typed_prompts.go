package app

import "strings"

// typedPrompts is what the owner types into the programs of the panes, until they send it.
type typedPrompts struct {
	of       map[string][]rune
	altEpoch map[string]uint64
}

func (t *typedPrompts) syncAlt(paneID string, epoch uint64) bool {
	if epoch == 0 {
		return false
	}
	if t.altEpoch == nil {
		t.altEpoch = map[string]uint64{}
	}
	if prev, ok := t.altEpoch[paneID]; ok && prev == epoch {
		return false
	}
	t.altEpoch[paneID] = epoch
	delete(t.of, paneID)
	return true
}

func (t *typedPrompts) clear(paneID string) {
	delete(t.of, paneID)
}

func (t *typedPrompts) add(paneID string, text ...rune) {
	if t.of == nil {
		t.of = map[string][]rune{}
	}
	t.of[paneID] = append(t.of[paneID], text...)
}

func (t *typedPrompts) take(paneID string) string {
	text := string(t.of[paneID])
	delete(t.of, paneID)
	return strings.TrimSpace(text)
}

func (t *typedPrompts) rubOut(paneID string) {
	if text := t.of[paneID]; len(text) > 0 {
		t.of[paneID] = text[:len(text)-1]
	}
}

func (t *typedPrompts) rubOutWord(paneID string) {
	blank := func(r rune) bool { return r == ' ' || r == '\t' }
	text := t.of[paneID]
	for len(text) > 0 && blank(text[len(text)-1]) {
		text = text[:len(text)-1]
	}
	for len(text) > 0 && !blank(text[len(text)-1]) {
		text = text[:len(text)-1]
	}
	if len(text) > 0 {
		t.of[paneID] = text
	} else {
		delete(t.of, paneID)
	}
}
