package mux

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// BeforeStart hears of a program right before it starts in a folder, with the environment that
// it gets. The start waits for it, and nothing that it does can stop the start.
type BeforeStart func(start domain.ProgramStart, cwd string, env []string)

// SetBeforeStart registers it for each new pane. The dispatcher does this.
func (m *Multiplexer) SetBeforeStart(fn BeforeStart) {
	m.mu.Lock()
	m.beforeStart = fn
	m.mu.Unlock()
}

func (m *Multiplexer) aboutToStart(opts SpawnOptions, h HarnessSpec, bin string, args, env []string) {
	m.mu.RLock()
	fn := m.beforeStart
	m.mu.RUnlock()
	if fn == nil {
		return
	}
	start := domain.ProgramStart{Harness: h.ID, Binary: bin, Args: args, Text: opts.Command}
	if strings.TrimSpace(opts.Command) != "" {
		start.Harness = "" // the command runs instead of the program
	} else if h.ID == "shell" || strings.EqualFold(strings.TrimSpace(opts.Harness), "shell") {
		start.Text = opts.InitialPrompt // the shell runs it
	}
	fn(start, opts.Cwd, env)
}
