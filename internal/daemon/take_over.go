package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// takePanes takes the panes of the daemon before this one, which ran in the same process. They end
// with the process, so whatever is wrong with a part of the handoff, the rest is taken. notes say
// what did not come along. It is nil when there was no handoff.
func (s *Server) takePanes(path string) (h *daemonHandoff, notes []string) {
	if path == "" {
		return nil, nil
	}
	raw, _ := os.ReadFile(path)
	h, err := loadHandoff(path)
	if err != nil {
		h, notes = readWhatCanBeRead(raw)
		notes = append([]string{err.Error()}, notes...)
	}
	for _, pane := range h.Panes {
		if note := s.takePane(pane); note != "" {
			notes = append(notes, note)
		}
	}
	return h, notes
}

// readWhatCanBeRead reads a handoff of which something is not as this version expects it.
func readWhatCanBeRead(raw []byte) (h *daemonHandoff, notes []string) {
	h = &daemonHandoff{UnixFD: -1}
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return h, []string{"Nothing of it can be read, so no pane is known. Their programs go on until the daemon ends"}
	}
	fd := -1
	if json.Unmarshal(parts["unixFD"], &fd) == nil {
		h.UnixFD = fd
	}
	_ = json.Unmarshal(parts["generation"], &h.Generation)
	_ = json.Unmarshal(parts["startedAt"], &h.StartedAt)
	var panes []json.RawMessage
	if err := json.Unmarshal(parts["panes"], &panes); err != nil {
		notes = append(notes, "The list of the panes cannot be read: "+err.Error())
	}
	for _, one := range panes {
		pane := mux.HandoffPane{FD: -1}
		if err := json.Unmarshal(one, &pane); err != nil { // what it could read is in it all the same
			notes = append(notes, fmt.Sprintf("Not all of the pane %q can be read: %v", pane.ID, err))
		}
		h.Panes = append(h.Panes, pane)
	}
	return h, notes
}

// takePane takes one pane, if need be without its picture: the program draws it again. A copy of
// its terminal is tried first, so that a try that fails does not close it.
func (s *Server) takePane(pane mux.HandoffPane) (note string) {
	if pane.ID == "" {
		return "A pane has no ID, so it cannot be shown"
	}
	tried := pane
	if pane.FD >= 0 {
		fd, err := unix.FcntlInt(uintptr(pane.FD), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			pane.FD, pane.Alive = -1, false
			_ = s.adopt(pane)
			return fmt.Sprintf("The terminal of the pane %q did not come along: %v", pane.ID, err)
		}
		tried.FD = fd
	}
	err := s.adopt(tried)
	if err == nil {
		if pane.FD >= 0 {
			_ = syscall.Close(pane.FD)
		}
		return ""
	}
	bare := mux.HandoffPane{
		ID: pane.ID, Title: pane.Title, Harness: pane.Harness, Model: pane.Model, Command: pane.Command, Cwd: pane.Cwd,
		TaskID: pane.TaskID, LaneID: pane.LaneID, ProjectID: pane.ProjectID, FD: pane.FD, PID: pane.PID, Alive: pane.Alive,
		ExitCode: pane.ExitCode, Cols: pane.Cols, Rows: pane.Rows, StartedAt: pane.StartedAt, LastOutput: pane.LastOutput,
		WorkOutput: pane.WorkOutput, AgentHooked: pane.AgentHooked, ReportsPrompts: pane.ReportsPrompts, AgentStatus: pane.AgentStatus, AgentStatusAt: pane.AgentStatusAt,
		InTurn: pane.InTurn, TurnOver: pane.TurnOver, EverSubmitted: pane.EverSubmitted, SubmittedAt: pane.SubmittedAt,
		HasOverrideCmd: pane.HasOverrideCmd, HasInitialTask: pane.HasInitialTask,
		TermState: vt.State{},
	}
	if again := s.adopt(bare); again != nil {
		return fmt.Sprintf("The pane %q cannot be shown (%v). Its program %d goes on until the daemon ends", pane.ID, again, pane.PID)
	}
	return fmt.Sprintf("The pane %q came without its earlier text: %v", pane.ID, err)
}

func (s *Server) adopt(pane mux.HandoffPane) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return s.mux.AdoptFromUpgrade([]mux.HandoffPane{pane})
}

// listenAgain gives the socket of the daemon before this one, or a new one in its place. With
// panes it does not give up: until it has one, the panes at least go on.
func (s *Server) listenAgain(ctx context.Context, fd int) (ln net.Listener, notes []string, err error) {
	if fd >= 0 {
		if ln, err = adoptUnixListener(fd); err == nil {
			return ln, nil, nil
		}
		notes = append(notes, "The socket did not come along, so there is a new one: "+err.Error())
		_ = syscall.Close(fd)
	}
	// The socket of before can still take calls, although nobody here can answer them. The process is
	// the same one, so the file with its number says that the socket is its own.
	if raw, err := os.ReadFile(PIDPath(s.sockPath)); err == nil && strings.TrimSpace(string(raw)) == strconv.Itoa(os.Getpid()) {
		_ = os.Remove(s.sockPath)
	}
	for said := ""; ; {
		if ln, err = s.listen(); err == nil {
			return ln, notes, nil
		}
		if text := err.Error(); text != said {
			fmt.Fprintf(os.Stderr, "mabuchii daemon: it holds the panes that it took over, and tries again: %v\n", err)
			said = text
		}
		select {
		case <-ctx.Done():
			return nil, notes, err
		case <-time.After(time.Second):
		}
	}
}

var listenUmaskMu sync.Mutex

func (s *Server) listen() (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(s.sockPath), 0o700); err != nil {
		return nil, err
	}
	// Remove stale socket only if no live daemon responds on it.
	if _, err := os.Stat(s.sockPath); err == nil {
		if conn, derr := net.DialTimeout("unix", s.sockPath, 200*time.Millisecond); derr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("mabu daemon already listening on %s", s.sockPath)
		}
		_ = os.Remove(s.sockPath)
	}
	// Restrict umask around bind so the socket is never world/group-accessible
	// in the window between bind(2) and chmod(2).
	listenUmaskMu.Lock()
	oldMask := syscall.Umask(0o077)
	ln, err := net.Listen("unix", s.sockPath)
	syscall.Umask(oldMask)
	listenUmaskMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", s.sockPath, err)
	}
	_ = os.Chmod(s.sockPath, 0o600)
	return ln, nil
}

// tellTakeOver puts what did not come along where the owner reads it: in the feed.
func (s *Server) tellTakeOver(ctx context.Context, notes []string) {
	if len(notes) == 0 {
		return
	}
	for _, note := range notes {
		fmt.Fprintf(os.Stderr, "mabuchii daemon: take over the panes: %s\n", note)
	}
	_, err := s.store.Create(store.Automatic(ctx), "turn", "", map[string]any{
		"title": "The update of the daemon did not take over everything", "role": "system", "status": "done", "source": "daemon",
		"initiatedBy": domain.TurnInitiatedBySystem,
		"response":    "All other panes live on.\n\n- " + strings.Join(notes, "\n- "), "unread": true,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mabuchii daemon: put that in the feed: %v\n", err)
	}
}
