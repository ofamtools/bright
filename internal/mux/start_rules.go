package mux

import (
	"strings"

	"bright/internal/domain"
)

// StartRules decide whether a program may be started, and what its agent is told about that.
type StartRules interface {
	MayStart(start domain.ProgramStart) error
	// NoteFor is the news for an agent that knows the list told, and the list as it is now.
	NoteFor(told string) (note, now string)
}

// SetStartRules puts the rules in front of every new pane. The dispatcher does this.
func (m *Multiplexer) SetStartRules(rules StartRules) {
	m.mu.Lock()
	m.rules = rules
	m.mu.Unlock()
}

func (m *Multiplexer) startRules() StartRules {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rules
}

// mayStart asks the rules about the program and the arguments that would really run, and adds
// to the first prompt of an agent what is off limits. told is the list that it then knows.
func (m *Multiplexer) mayStart(opts *SpawnOptions, h HarnessSpec) (told string, err error) {
	rules := m.startRules()
	if rules == nil {
		return "", nil
	}
	bin, args := h.BuildCommand(opts.Command, opts.InitialPrompt)
	start := domain.ProgramStart{Harness: opts.Harness, Binary: bin, Args: args, Model: opts.Model}
	shell := h.ID == "shell" || strings.EqualFold(strings.TrimSpace(opts.Harness), "shell")
	switch {
	case strings.TrimSpace(opts.Command) != "":
		start.Harness, start.Model = "", "" // the command runs instead of the program
	case shell:
		start.Text = opts.InitialPrompt
	}
	if err := rules.MayStart(start); err != nil {
		return "", err
	}
	if shell || strings.TrimSpace(opts.Command) != "" || strings.TrimSpace(opts.InitialPrompt) == "" {
		return "", nil
	}
	note, now := rules.NoteFor("")
	if note != "" {
		opts.InitialPrompt = strings.TrimRight(opts.InitialPrompt, "\n") + "\n\n" + note
	}
	return now, nil
}

// withNews gives send a prompt with what changed in the list since the agent of the pane last
// heard of it, and remembers that once it went out. A shell, a command of the agent such as
// /clear, and a text without enter stay as they are.
func (m *Multiplexer) withNews(paneID, text string, submit bool, send func(text string) (bool, error)) (bool, error) {
	sess, err := m.session(paneID)
	rules := m.startRules()
	if err != nil || rules == nil || !submit || !sess.isPrompt(text) {
		return send(text)
	}
	note, now := rules.NoteFor(sess.toldList())
	if note != "" {
		text = strings.TrimRight(text, "\n") + "\n\n" + note
	}
	sent, err := send(text)
	if sent && err == nil {
		sess.wasTold(now)
	}
	return sent, err
}

// isPrompt is false for what a shell, a menu or a question takes: a command or a single word.
func (s *paneSession) isPrompt(text string) bool {
	text = strings.TrimSpace(text)
	return !s.isShell() && !strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "!") && len(strings.Fields(text)) > 1
}

func (s *paneSession) wasTold(list string) {
	s.mu.Lock()
	s.told = list
	s.mu.Unlock()
}

func (s *paneSession) toldList() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.told
}

// SetPaneEnv registers a function that adds variables to the environment of each new pane.
// It gets the environment the pane would have without it.
func (m *Multiplexer) SetPaneEnv(fn func(env []string) []string) {
	m.mu.Lock()
	m.paneEnv = fn
	m.mu.Unlock()
}

func (m *Multiplexer) moreEnv(env []string) []string {
	m.mu.RLock()
	fn := m.paneEnv
	m.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(env)
}
