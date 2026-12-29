package mux

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/o-term/vt"
)

// ErrPlainKeysOnly is the answer of a daemon that is too old to know what a program asked for.
var ErrPlainKeysOnly = errors.New("the daemon only takes plain keys")

// KeyWriter is a multiplexer that sends keys in the form that the program in the pane asked for.
type KeyWriter interface {
	WriteKeys(paneID string, raw []byte) error
}

// SendKeys types raw, which are keys as Bright's own terminal sent them, into a pane. Without a
// KeyWriter the program gets the plain old bytes.
func SendKeys(b Backend, paneID string, raw []byte) error {
	if w, ok := b.(KeyWriter); ok {
		if err := w.WriteKeys(paneID, raw); !errors.Is(err, ErrPlainKeysOnly) {
			return err
		}
	}
	return SendPlainKeys(b, paneID, raw)
}

// SendPlainKeys types raw as the plain old bytes, whatever the program asked for.
func SendPlainKeys(b Backend, paneID string, raw []byte) error {
	var old []byte
	for _, k := range keymap.DecodeKeys(raw) {
		old = append(old, k.LegacyRaw()...)
	}
	if len(old) == 0 {
		return nil
	}
	return b.Write(paneID, old)
}

// WriteKeys sends the user's keys as a terminal would: in the form the program asked for.
func (m *Multiplexer) WriteKeys(paneID string, raw []byte) error {
	sess, err := m.session(paneID)
	if err != nil {
		return err
	}
	return sess.pressKeys(raw)
}

func (s *paneSession) pressKeys(raw []byte) error {
	s.input.lock()
	defer s.input.unlock()
	asked := s.keyProtocol()
	var sent, meant []byte
	for _, k := range keymap.DecodeKeys(raw) {
		send, means := k.RawFor(asked), k.LegacyRaw()
		if len(send) == 0 {
			continue
		}
		if k.NewLine() && asked != (keymap.Protocol{}) {
			means = []byte("\x1b\r")
		}
		// Only a write of its own tells the esc key from the start of a sequence.
		if len(sent) > 0 && (isEsc(means) || isEsc(meant)) {
			if err := s.typeLocked(sent, meant); err != nil {
				return err
			}
			sent, meant = nil, nil
		}
		sent, meant = append(sent, send...), append(meant, means...)
	}
	if len(sent) == 0 {
		return nil
	}
	return s.typeLocked(sent, meant)
}

func isEsc(keys []byte) bool { return len(keys) == 1 && keys[0] == 0x1b }

// paneKeys remembers whose wish the keyboard mode of a pane is.
type paneKeys struct {
	mu    sync.Mutex
	seen  uint64 // requests that the terminal counted so far
	asker int    // the process group in front at the last request
}

// note records who is in front if there was a new request.
func (p *paneKeys) note(asked uint64, front func() int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if asked != p.seen {
		p.seen, p.asker = asked, front()
	}
}

func (p *paneKeys) askedBy() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asker
}

func (s *paneSession) noteKeyRequest() {
	_, _, asked := s.term.Keyboard()
	s.keys.note(asked, s.front)
}

// keyProtocol is what the program in front asked for. A program that died without taking its
// wish back leaves it behind; the shell that is in front again must not get such keys.
func (s *paneSession) keyProtocol() keymap.Protocol {
	kitty, modify, _ := s.term.Keyboard()
	if kitty == 0 && modify == 0 {
		return keymap.Protocol{}
	}
	if s.askerLeft() {
		s.term.SetKeyboard(vt.KeyboardState{})
		return keymap.Protocol{}
	}
	return keymap.Protocol{Kitty: kitty, Modify: modify}
}

func (s *paneSession) askerLeft() bool {
	by, front := s.keys.askedBy(), s.front()
	if by == 0 || by == front {
		return false
	}
	return front == s.programPID() || errors.Is(syscall.Kill(-by, 0), syscall.ESRCH)
}

func (s *paneSession) programPID() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pid
}

// front returns the process group that the terminal of the pane gives its keys to, or 0.
func (s *paneSession) front() int {
	s.mu.RLock()
	file := s.ptmx
	s.mu.RUnlock()
	if file == nil {
		return 0
	}
	raw, err := file.SyscallConn()
	if err != nil {
		return 0
	}
	var group int32
	var problem syscall.Errno
	if raw.Control(func(fd uintptr) {
		_, _, problem = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&group)))
	}) != nil || problem != 0 {
		return 0
	}
	return int(group)
}

// knownKeyboards is what these programs ask for when they start. An older Bright did not write
// it down, and a program that lives through an upgrade does not ask again.
var knownKeyboards = map[string]vt.KeyboardState{
	"claude": {Main: []int{5}, Alt: []int{5}, Modify: 2},
	"codex":  {Main: []int{7}, Alt: []int{7}},
	"agy":    {Main: []int{5}, Alt: []int{5}, Modify: 2},
	"nvim":   {Main: []int{3}, Alt: []int{3}},
	"vim":    {Modify: 2},
}

// recallKeyboard sets the keyboard of a pane from an older Bright by the program that runs.
func (s *paneSession) recallKeyboard() {
	group := s.front()
	if group == 0 || s.atPrompt() {
		return
	}
	out, err := exec.Command("ps", "-e", "-ww", "-o", "pgid=", "-o", "args=").Output()
	if err != nil {
		return
	}
	if known, ok := knownKeyboards[knownProgram(string(out), group)]; ok {
		s.term.SetKeyboard(known)
		s.keys.adopt(group)
	}
}

// knownProgram finds a program of knownKeyboards in a process group. It is not always the
// group's first process: a shell can wait in front of it until it ends.
func knownProgram(processes string, group int) string {
	for line := range strings.Lines(processes) {
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != strconv.Itoa(group) {
			continue
		}
		name := programName(words[1:])
		if _, ok := knownKeyboards[name]; ok {
			return name
		}
	}
	return ""
}

// programName is the program that a command line runs, or the script if that is an interpreter.
// Any other argument only looks like a program.
func programName(words []string) string {
	name := baseName(words[0])
	switch name {
	case "sh", "bash", "dash", "zsh", "ksh", "node", "bun", "python", "python3", "ruby":
	default:
		return name
	}
	for _, word := range words[1:] {
		// Settings of node, as in the first line of a script; other options can take a value.
		if strings.HasPrefix(word, "--no-") || strings.HasPrefix(word, "--enable-") {
			continue
		}
		return baseName(word)
	}
	return name
}

// baseName also takes the dash off that marks a login shell.
func baseName(word string) string { return strings.TrimPrefix(filepath.Base(word), "-") }

func (p *paneKeys) adopt(asker int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asker = asker
}

func (s *paneSession) typeLocked(sent, meant []byte) error {
	s.endRepaint() // what follows answers the input
	s.input.feed(meant, time.Now(), scene{shell: s.isShell(), dialog: s.dialogShown})
	return s.write(sent)
}
