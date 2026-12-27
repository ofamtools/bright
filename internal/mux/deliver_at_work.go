package mux

import (
	"errors"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

var errQuestionCame = errors.New("the text is in the input box, but a question of the program came before the enter")

// DeliverAtWork types a whole message into the box of an agent that works, and sends it. Such an
// agent can ask for a permission at any moment, and an enter would answer that. So it types
// only into an empty box that is on the screen, and looks again before each enter.
func (m *Multiplexer) DeliverAtWork(paneID, text string) (bool, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return false, err
	}
	return sess.deliverAtWork(text)
}

func (s *paneSession) deliverAtWork(text string) (bool, error) {
	s.input.lock()
	defer s.input.unlock()
	if s.isShell() || !s.takesText() || !s.hasRoomFor(text) || !s.boxEmpty() {
		return false, nil
	}
	if err := s.typeKeysLocked([]byte(text)); err != nil {
		return false, err
	}
	for range submitTries {
		time.Sleep(submitPause)
		if !s.takesText() {
			s.input.doubt()
			return false, errQuestionCame
		}
		pressed := time.Now()
		if err := s.typeKeysLocked([]byte{'\r'}); err != nil {
			return false, err
		}
		s.input.sent(pressed)
		if s.boxTaken() {
			return true, nil
		}
	}
	s.input.doubt()
	return true, nil
}

// takesText reports whether the box is on the screen and no question has the keys.
func (s *paneSession) takesText() bool {
	info := s.info()
	if !info.Alive || info.Status == "needs_input" || s.asking() {
		return false
	}
	_, found := s.shownBox()
	return found
}

// hasRoomFor is false if the text would push the edge of its box off the screen, because then
// nobody can tell the box from a question any more.
func (s *paneSession) hasRoomFor(text string) bool {
	info := s.info()
	width, lines := max(1, info.Cols-6), 2+belowBox
	for line := range strings.SplitSeq(text, "\n") {
		lines += 1 + runewidth.StringWidth(line)/width
	}
	return lines <= info.Rows
}
