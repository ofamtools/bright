package mux

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// ShellState says what a pane that was started as a shell runs now. It is empty for agents.
type ShellState string

const (
	ShellPrompt  ShellState = "prompt"  // nothing: the shell would run a text as a command
	ShellProgram ShellState = "program" // something, which can be an agent
)

func (s *paneSession) shellState() ShellState {
	s.mu.RLock()
	file, pid, command, alive := s.ptmx, s.pid, s.command, s.alive
	s.mu.RUnlock()
	if !alive || file == nil || !s.isShell() {
		return ""
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return ""
	}
	var front int32
	var problem syscall.Errno
	if raw.Control(func(fd uintptr) {
		_, _, problem = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&front)))
	}) != nil || problem != 0 {
		return ""
	}
	if int(front) == pid && onlyShell(command) {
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
