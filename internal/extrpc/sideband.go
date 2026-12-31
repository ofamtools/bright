package extrpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"

	okeymap "ofam.dev/o-tui/keymap"
)

type SidebandState struct {
	SocketPath, ToolID, Title string
	Connected                 bool
	Bindings                  []okeymap.Binding
	Facts                     *okeymap.Facts
	Row                       *Row
}

// Sideband serves a Unix socket (MABUCHII_SIDEBAND / MAB_SIDEBAND) for stateful PTY tools.
type Sideband struct {
	mu                  sync.Mutex
	path, toolID, title string
	owned, closed       bool
	ln                  net.Listener
	conns               map[net.Conn]struct{}
	bindings            []okeymap.Binding
	facts               *okeymap.Facts
	row                 *Row
	effects             []EffectSpec
}

func ListenSideband(socketPath string) (*Sideband, error) {
	owned := socketPath == ""
	if owned {
		dir, err := os.MkdirTemp("", "mabuchii-sideband-*")
		if err != nil {
			return nil, err
		}
		socketPath = filepath.Join(dir, "sideband.sock")
	} else if os.Mkdir(filepath.Dir(socketPath), 0o700) == nil {
		owned = true // the folder of an earlier sideband, which took it away when it closed
	} else {
		_ = os.Remove(socketPath)
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		if owned {
			_ = os.RemoveAll(filepath.Dir(socketPath))
		}
		return nil, err
	}
	sb := &Sideband{path: socketPath, owned: owned, ln: ln, conns: map[net.Conn]struct{}{}}
	go sb.acceptLoop()
	return sb, nil
}
func (s *Sideband) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		go s.readConn(conn)
	}
}

func (s *Sideband) readConn(c net.Conn) {
	defer func() { s.mu.Lock(); delete(s.conns, c); s.mu.Unlock(); _ = c.Close() }()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 32*1024), 1024*1024)
	for sc.Scan() {
		var msg SidebandMessage
		if len(sc.Bytes()) == 0 || json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		s.mu.Lock()
		if msg.ToolID != "" {
			s.toolID = msg.ToolID
		}
		switch msg.Method {
		case "tool.hello":
			if msg.Title != "" {
				s.title = msg.Title
			}
			if len(msg.Bindings) > 0 {
				s.bindings = slices.Clone(msg.Bindings)
			}
		case "tool.facts":
			if msg.Facts != nil {
				cp := *msg.Facts
				cp.MinorModes = slices.Clone(msg.Facts.MinorModes)
				s.facts = &cp
			}
			if msg.Row != nil {
				cp := *msg.Row
				s.row = &cp
			}
		case "tool.effect":
			if msg.Effect != nil {
				s.effects = append(s.effects, *msg.Effect)
			}
		}
		s.mu.Unlock()
	}
}

func (s *Sideband) SendDo(req ActionRequest) error {
	return s.broadcast(SidebandMessage{Method: "host.do", Action: &req})
}
func (s *Sideband) SendSync(msg HostSyncMessage) error {
	return s.broadcast(SidebandMessage{Method: "host.sync", Sync: &msg})
}
func (s *Sideband) broadcast(msg SidebandMessage) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("sideband closed")
	}
	var targets []net.Conn
	for c := range s.conns {
		targets = append(targets, c)
	}
	s.mu.Unlock()
	for _, c := range targets {
		if _, werr := c.Write(append(raw, '\n')); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}
func (s *Sideband) State() SidebandState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := SidebandState{SocketPath: s.path, Connected: len(s.conns) > 0, ToolID: s.toolID, Title: s.title, Bindings: slices.Clone(s.bindings)}
	if s.facts != nil {
		cp := *s.facts
		cp.MinorModes = slices.Clone(s.facts.MinorModes)
		st.Facts = &cp
	}
	if s.row != nil {
		cp := *s.row
		st.Row = &cp
	}
	return st
}
func (s *Sideband) DrainEffects() (out []EffectSpec) {
	s.mu.Lock()
	out, s.effects = s.effects, nil
	s.mu.Unlock()
	return out
}
func (s *Sideband) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln, path, owned := s.ln, s.path, s.owned
	for c := range s.conns {
		_ = c.Close()
	}
	clear(s.conns)
	s.mu.Unlock()
	err := ln.Close()
	if owned {
		_ = os.RemoveAll(filepath.Dir(path))
	} else {
		_ = os.Remove(path)
	}
	return err
}
