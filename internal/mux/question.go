package mux

import (
	"regexp"
	"strings"
	"sync"
)

// lookLines is how much of the screen can hold a question.
const lookLines = 14

var (
	pickRow = regexp.MustCompile(`^[\s│|]*[❯›>●]\s*\d+[.)]\s`)
	// pointedRow is the choice under the cursor of a menu without numbers. Quotes and prompts look
	// the same, so it counts only above a row with the keys of the menu.
	pointedRow = regexp.MustCompile(`^[\s│|]*[❯›>●]\s+\S`)
)

// menuKeys reports whether a row names the keys that choose in a menu: up, down and enter.
func menuKeys(low string) bool {
	return strings.Contains(low, "↑") && strings.Contains(low, "↓") && strings.Contains(low, "enter")
}

// asking reports whether a question of the program is on screen, such as a permission. While
// the input box is there, nothing is asked: "Do you want to go on?" is only the end of an
// answer then, and must not stop messages for a whole night.
func (s *paneSession) asking() bool {
	if s.dialogShown() {
		return true
	}
	if s.info().Status != "needs_input" || s.shellIdle() {
		return false
	}
	_, found := s.shownBox()
	return !found
}

// dialogShown is a question of a program that takes the user's keys.
func (s *paneSession) dialogShown() bool { return s.questionShown() && !s.shellIdle() }

func (s *paneSession) questionShown() bool {
	if _, found := s.shownBox(); found {
		return false
	}
	return s.questionLinesShown()
}

func isEditorStatusLine(low string) bool {
	return strings.Contains(low, "-- insert --") ||
		strings.Contains(low, "-- normal --") ||
		strings.Contains(low, "-- visual --") ||
		strings.Contains(low, "-- replace --") ||
		strings.Contains(low, "· /tasks") ||
		strings.Contains(low, "? for shortcuts")
}

func (s *paneSession) questionLinesShown() bool {
	pointed := false
	for _, line := range s.recentLines(lookLines) {
		low := strings.ToLower(line)
		if isEditorStatusLine(low) {
			continue
		}
		if pickRow.MatchString(line) || strings.Contains(low, "[y/n]") || strings.Contains(low, "(y/n)") ||
			strings.Contains(low, "esc to cancel") || strings.Contains(low, "enter to select") ||
			pointed && menuKeys(low) {
			return true
		}
		pointed = pointed || pointedRow.MatchString(line)
	}
	return false
}

// Asking reports whether a pane's program waits for an answer of the user.
func (m *Multiplexer) Asking(paneID string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.asking()
}

// questionSeen keeps whether a question or input box is on the screen, until the screen changes.
// The status of a pane is asked for far more often than that.
type questionSeen struct {
	mu     sync.Mutex
	read   bool
	epoch  uint64
	shown  bool
	hasBox bool
}

func (q *questionSeen) inspect(epoch uint64, look func() (shown, hasBox bool)) (shown, hasBox bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.read || q.epoch != epoch {
		q.shown, q.hasBox = look()
		q.read, q.epoch = true, epoch
	}
	return q.shown, q.hasBox
}

func (s *paneSession) inspectScreen() (shown, hasBox bool) {
	return s.question.inspect(s.term.Epoch(), func() (bool, bool) {
		if _, found := s.shownBox(); found {
			return false, true
		}
		return s.questionLinesShown(), false
	})
}

// waitsAtQuestion is for an agent that is quiet: it has not finished if a question of its program
// is on the screen. In a shell, any text can look like one.
func (s *paneSession) waitsAtQuestion() bool {
	if s.isShell() {
		return false
	}
	shown, _ := s.inspectScreen()
	return shown
}

// hasShownBox reports whether an agent's input box is currently drawn on screen.
func (s *paneSession) hasShownBox() bool {
	if s.isShell() {
		return false
	}
	_, hasBox := s.inspectScreen()
	return hasBox
}
