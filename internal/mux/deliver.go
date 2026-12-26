package mux

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// submitPause separates a text from the enter after it. Without it, agents take the enter
	// for a part of a pasted text: Codex does so for 120 ms.
	submitPause = 180 * time.Millisecond
	// takenWithin is how long a tool gets to take a text out of its box after an enter.
	takenWithin = 700 * time.Millisecond
	submitTries = 4
	// lookPause is how long the user's keys have to be still before the screen shows their result.
	lookPause = 1500 * time.Millisecond
	// lookLines is how much of the screen can hold a question.
	lookLines = 14
)

// typeKeys sends the user's keys and follows what they do to the input box.
func (s *paneSession) typeKeys(data []byte) error {
	s.input.lock()
	defer s.input.unlock()
	return s.typeKeysLocked(data)
}

func (s *paneSession) typeKeysLocked(data []byte) error {
	s.endRepaint() // what follows answers the input
	s.input.feed(data, time.Now(), scene{shell: s.isShell(), dialog: s.dialogShown})
	return s.write(data)
}

func (s *paneSession) isShell() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.harness == "" || strings.EqualFold(s.harness, "shell")
}

// Deliver types a whole message into a pane, unless its input box may hold unsent text: then
// it returns false. No key of the user can land inside the message. Force skips the look at
// the box.
func (m *Multiplexer) Deliver(paneID, text string, submit, force bool) (bool, error) {
	sess, err := m.session(paneID)
	if err != nil {
		return false, err
	}
	return sess.deliver(text, submit, force)
}

func (s *paneSession) deliver(text string, submit, force bool) (bool, error) {
	s.input.lock()
	defer s.input.unlock()
	if !force && !s.boxEmpty() {
		return false, nil
	}
	if force {
		s.input.settle()
	}
	if err := s.typeKeysLocked([]byte(text)); err != nil {
		return false, err
	}
	if submit {
		return true, s.submitLocked()
	}
	return true, nil
}

// submitLocked presses enter until the text is out of the box. The box was empty before it and
// no key of the user can get in between, so what is in there is the message.
func (s *paneSession) submitLocked() error {
	for range submitTries {
		time.Sleep(submitPause)
		if err := s.typeKeysLocked([]byte{'\r'}); err != nil {
			return fmt.Errorf("the text is in the pane, but enter failed: %w", err)
		}
		s.input.settle() // a quote or an @ in the message is not the user's text
		if s.boxTaken() {
			return nil
		}
	}
	s.input.doubt() // the message may still be in the box, so nothing else may go there
	return nil
}

func (s *paneSession) boxTaken() bool {
	for end := time.Now().Add(takenWithin); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if box, found := s.shownBox(); s.isShell() || !found || !box.plain {
			return true
		}
	}
	return false
}

// boxEmpty also believes the screen: agents draw their box. An empty one settles a doubt, and
// text in it counts more than the keys, because a tool can ignore a key that should erase.
func (s *paneSession) boxEmpty() bool {
	state, _ := s.input.export()
	if s.isShell() || s.input.quietFor(time.Now()) < lookPause {
		return state == BoxEmpty
	}
	box, found := s.shownBox()
	if state == BoxEmpty {
		if found && box.plain {
			s.input.doubt()
			return false
		}
		return true
	}
	if !found || box.text != "" {
		return false
	}
	s.input.settle()
	return true
}

// BoxEmpty reports whether a pane's input box has no unsent text for sure.
func (m *Multiplexer) BoxEmpty(paneID string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.boxEmpty()
}

// Ready reports whether a pane's agent has finished its turn and asks nothing.
func (m *Multiplexer) Ready(paneID string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.ready()
}

func (s *paneSession) ready() bool {
	switch s.info().Status {
	case "exited":
		return false
	case "running":
		// A clock in a tool's status line is output too, so the tool's own word counts more.
		if !s.input.turnOver() {
			return false
		}
	}
	return !s.input.midTurn(time.Now()) && !s.asking()
}

func (s *paneSession) promptTaken() { s.input.promptTaken() }
func (s *paneSession) turnEnded()   { s.input.turnEnded() }

// PromptTaken notes that the pane's tool took in a prompt, which emptied its box.
func (m *Multiplexer) PromptTaken(paneID string) {
	if sess, err := m.session(paneID); err == nil {
		sess.promptTaken()
	}
}

// TurnEnded notes that the pane's tool said its turn is over.
func (m *Multiplexer) TurnEnded(paneID string) {
	if sess, err := m.session(paneID); err == nil {
		sess.turnEnded()
	}
}

var pickRow = regexp.MustCompile(`^[\s│|]*[❯›>●]\s*\d+[.)]\s`)

// asking reports whether a question of the program is on screen, such as a permission. While
// the input box is there, nothing is asked: "Do you want to go on?" is only the end of an
// answer then, and must not stop messages for a whole night.
func (s *paneSession) asking() bool {
	if s.dialogShown() {
		return true
	}
	if s.info().Status != "needs_input" || s.atPrompt() {
		return false
	}
	_, found := s.shownBox()
	return !found
}

// dialogShown is a question of a program that takes the user's keys.
func (s *paneSession) dialogShown() bool { return s.questionShown() && !s.atPrompt() }

func (s *paneSession) questionShown() bool {
	if _, found := s.shownBox(); found {
		return false
	}
	for _, line := range s.recentLines(lookLines) {
		low := strings.ToLower(line)
		if pickRow.MatchString(line) || strings.Contains(low, "[y/n]") || strings.Contains(low, "(y/n)") ||
			strings.Contains(low, "esc to cancel") || strings.Contains(low, "enter to select") {
			return true
		}
	}
	return false
}

// Asking reports whether a pane's program waits for an answer of the user.
func (m *Multiplexer) Asking(paneID string) bool {
	sess, err := m.session(paneID)
	return err == nil && sess.asking()
}

// attendance is which panes the user looks at now. Each look runs out by itself, so a closed
// or crashed app does not keep the user in a pane.
type attendance struct {
	mu    sync.Mutex
	until map[string]time.Time
	last  time.Time // the user was in the app, in any pane or none
}

const attendFor = 6 * time.Second

func (a *attendance) note(paneID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.until == nil {
		a.until = map[string]time.Time{}
	}
	a.last = time.Now()
	if paneID != "" {
		a.until[paneID] = a.last.Add(attendFor)
	}
}

// awayFor counts from the first question about it, if the user was not seen since the start.
func (a *attendance) awayFor() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.last.IsZero() {
		a.last = time.Now()
	}
	return time.Since(a.last)
}

func (a *attendance) has(paneID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.until[paneID])
}

// Attend notes that the user is in a pane, or with no pane, only in the app. It has to be
// repeated.
func (m *Multiplexer) Attend(paneID string) error {
	m.attended.note(paneID)
	return nil
}

// Attended reports whether the user is in a pane.
func (m *Multiplexer) Attended(paneID string) bool { return m.attended.has(paneID) }

// AwayFor is how long the user has not been in the app.
func (m *Multiplexer) AwayFor() time.Duration { return m.attended.awayFor() }
