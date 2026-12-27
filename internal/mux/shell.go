package mux

import (
	"path/filepath"
	"strings"
)

// ShellState says what a pane that was started as a shell runs now. It is empty for agents.
type ShellState string

const (
	ShellPrompt  ShellState = "prompt"  // nothing: the shell would run a text as a command
	ShellProgram ShellState = "program" // something, which can be an agent
)

func (s *paneSession) shellState() ShellState {
	s.mu.RLock()
	pid, command, alive := s.pid, s.command, s.alive
	s.mu.RUnlock()
	if !alive || !s.isShell() {
		return ""
	}
	front := s.front()
	if front == 0 {
		return ""
	}
	if front == pid && onlyShell(command) {
		return ShellPrompt
	}
	return ShellProgram
}

// onlyShell is false for a command such as "sh build.sh", which never shows a prompt.
func onlyShell(command string) bool {
	words := strings.Fields(command)
	if len(words) == 0 {
		return false
	}
	for _, word := range words[1:] {
		if !strings.HasPrefix(word, "-") {
			return false
		}
	}
	switch strings.TrimPrefix(filepath.Base(words[0]), "-") {
	case "zsh", "bash", "sh", "fish", "dash", "ksh", "nu":
		return true
	}
	return false
}

// atPrompt means that no program can ask anything. What looks like a question is only text
// that the shell printed, such as the conversation of another pane.
func (s *paneSession) atPrompt() bool { return s.shellState() == ShellPrompt }

// shellIdle reports whether an interactive shell pane is sitting at its prompt (not
// blocked inside a foreground program waiting for input). When a command finishes and
// returns to the shell prompt, stale output containing "[y/n]" or "continue?" must not
// keep the pane in needs_input.
func (s *paneSession) shellIdle() bool {
	if !s.isShell() {
		return false
	}
	if s.atPrompt() {
		return true
	}
	s.mu.RLock()
	cmd := s.command
	s.mu.RUnlock()
	return onlyShell(cmd) && detectIdlePrompt(s.term.RecentLines(3))
}
