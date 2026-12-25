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
	// for a part of a pasted text.
	submitPause = 60 * time.Millisecond
	// lookPause is how long the user's keys have to be still before the screen shows their result.
	lookPause = 1500 * time.Millisecond
	// lookLines is how much of the screen can hold the input box or a question.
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
	s.input.feed(data, time.Now(), scene{shell: s.isShell(), dialog: s.asking})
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
		time.Sleep(submitPause)
		if err := s.typeKeysLocked([]byte{'\r'}); err != nil {
			return false, fmt.Errorf("the text is in the pane, but enter failed: %w", err)
		}
		s.input.settle() // a quote or an @ in the message is not the user's text
	}
	return true, nil
}

// boxEmpty also believes the screen: agents draw their box, so an empty one can be seen.
func (s *paneSession) boxEmpty() bool {
	if state, _ := s.input.export(); state == BoxEmpty {
		return true
	}
	if s.isShell() || s.input.quietFor(time.Now()) < lookPause || !showsEmptyBox(s.recentLines(lookLines)) {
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
	return s.info().Status == "idle" && !s.input.midTurn(time.Now()) && !s.asking()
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

// asking reports whether a question of the program is on screen, such as a permission.
func (s *paneSession) asking() bool {
	for _, line := range s.recentLines(lookLines) {
		low := strings.ToLower(line)
		if pickRow.MatchString(line) || strings.Contains(low, "[y/n]") || strings.Contains(low, "(y/n)") ||
			strings.Contains(low, "esc to cancel") || strings.Contains(low, "enter to select") {
			return true
		}
	}
	return false
}

// showsEmptyBox finds a bare prompt sign between two lines, as Claude Code draws an empty box.
func showsEmptyBox(lines []string) bool {
	rule := func(i int) bool {
		return i >= 0 && i < len(lines) && strings.Count(lines[i], "─") >= 10
	}
	for i := len(lines) - 1; i >= 0; i-- {
		switch strings.Trim(lines[i], " \u00a0│|") {
		case "❯", "›", ">":
			return rule(i-1) && rule(i+1)
		}
	}
	return false
}

// attendance is which panes the user looks at now. Each look runs out by itself, so a closed
// or crashed app does not keep the user in a pane.
type attendance struct {
	mu    sync.Mutex
	until map[string]time.Time
}

const attendFor = 6 * time.Second

func (a *attendance) note(paneID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.until == nil {
		a.until = map[string]time.Time{}
	}
	a.until[paneID] = time.Now().Add(attendFor)
}

func (a *attendance) has(paneID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.until[paneID])
}

// Attend notes that the user is in a pane. It has to be repeated.
func (m *Multiplexer) Attend(paneID string) error {
	m.attended.note(paneID)
	return nil
}

// Attended reports whether the user is in a pane.
func (m *Multiplexer) Attended(paneID string) bool { return m.attended.has(paneID) }
