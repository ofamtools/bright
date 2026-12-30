package mux

import (
	"time"
	"unicode/utf8"
)

const (
	// maxDraft is the longest draft that is taken out key by key.
	maxDraft = 4000
	// draftKeyPause separates the keys, so that no tool takes them for a paste.
	draftKeyPause = 2 * time.Millisecond
	// clearedWithin is how long a tool gets to show an empty box.
	clearedWithin = 3 * time.Second
)

// Draft returns the unsent text of an agent's input box, if it is known exactly: the keys and
// the screen must tell the same.
func (m *Multiplexer) Draft(paneID string) (string, bool) {
	sess, err := m.session(paneID)
	if err != nil {
		return "", false
	}
	return sess.draft()
}

func (s *paneSession) draft() (string, bool) {
	text, exact := s.input.exact()
	if !exact || s.isShell() || utf8.RuneCountInString(text) > maxDraft || s.input.quietFor(time.Now()) < lookPause {
		return "", false
	}
	shown, found := s.shownBox()
	return text, found && shown.text == withoutSpace(text)
}

// ClearDraft erases a draft and reports whether the screen shows an empty box then. Whoever
// calls it has saved the draft before.
func (m *Multiplexer) ClearDraft(paneID, want string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.clearDraft(want)
}

func (s *paneSession) clearDraft(want string) bool {
	s.input.lock()
	defer s.input.unlock()
	if text, ok := s.draft(); !ok || text != want {
		return false
	}
	for range utf8.RuneCountInString(want) {
		if s.typeKeysLocked([]byte{0x7f}) != nil {
			return false
		}
		time.Sleep(draftKeyPause)
	}
	for end := time.Now().Add(clearedWithin); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if shown, found := s.shownBox(); found && shown.text == "" {
			s.input.settle()
			return true
		}
	}
	s.input.doubt()
	return false
}

// PutDraft types a draft into an empty box again, without enter.
func (m *Multiplexer) PutDraft(paneID, text string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.putDraft(text)
}

func (s *paneSession) putDraft(text string) bool {
	s.input.lock()
	defer s.input.unlock()
	if !s.boxEmpty() || s.asking() {
		return false
	}
	for _, r := range text {
		if s.typeKeysLocked([]byte(string(r))) != nil {
			return false
		}
		time.Sleep(draftKeyPause)
	}
	return true
}

// ClearAndDeliver atomically clears any unsent text currently in paneID's input box and
// optionally types and submits text. When text is empty and submit is false, it simply
// clears the box.
func (m *Multiplexer) ClearAndDeliver(paneID, text string, submit bool) (bool, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return false, err
	}
	if text == "" && !submit {
		return sess.clearAndDeliver("", false)
	}
	return m.withNews(paneID, text, submit, func(t string) (bool, error) {
		return sess.clearAndDeliver(t, submit)
	})
}

func (s *paneSession) clearAndDeliver(text string, submit bool) (bool, error) {
	s.input.lock()
	defer s.input.unlock()
	s.clearBoxLocked()
	if text == "" {
		return true, nil
	}
	if err := s.typeKeysLocked([]byte(text)); err != nil {
		return false, err
	}
	if submit {
		return true, s.submitLocked()
	}
	return true, nil
}

// clearBoxLocked clears whatever unsent text sits in the pane's input box.
func (s *paneSession) clearBoxLocked() {
	if s.boxEmpty() {
		return
	}
	if draft, exact := s.draft(); exact && draft != "" {
		for range utf8.RuneCountInString(draft) {
			if s.typeKeysLocked([]byte{0x7f}) != nil {
				break
			}
			time.Sleep(draftKeyPause)
		}
	} else {
		// Ctrl+E (end of line) + Ctrl+U (kill line backward) clears standard line/TUI editors
		// without sending Ctrl+C (which could interrupt an active agent).
		_ = s.typeKeysLocked([]byte{0x05, 0x15})
		time.Sleep(draftKeyPause)
		if shown, found := s.shownBox(); found && shown.text != "" {
			for range min(maxDraft, utf8.RuneCountInString(shown.text)+4) {
				if s.typeKeysLocked([]byte{0x7f}) != nil {
					break
				}
				time.Sleep(draftKeyPause)
			}
		}
	}
	for end := time.Now().Add(clearedWithin); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if s.isShell() {
			break
		}
		if shown, found := s.shownBox(); !found || shown.text == "" {
			break
		}
	}
	s.input.settle()
}

func (s *paneSession) shownBox() (boxOnScreen, bool) { return readBox(s.term.Snapshot(nil)) }
