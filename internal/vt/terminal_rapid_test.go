package vt

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

type terminalMachine struct {
	term      *Terminal
	lastEpoch uint64
}

func (m *terminalMachine) init(t *rapid.T) {
	cols := rapid.IntRange(1, 120).Draw(t, "cols")
	rows := rapid.IntRange(1, 50).Draw(t, "rows")
	m.term = New(cols, rows)
	m.lastEpoch = m.term.Epoch()
}

func (m *terminalMachine) WritePlainText(t *rapid.T) {
	s := rapid.StringOf(rapid.RuneFrom([]rune("abcXYZ 0123\r\n\t\b中🚀🔥✨—•"))).Draw(t, "text")
	_, err := m.term.Write([]byte(s))
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
}

func (m *terminalMachine) WriteCSI(t *rapid.T) {
	p1 := rapid.IntRange(0, 60).Draw(t, "p1")
	p2 := rapid.IntRange(0, 60).Draw(t, "p2")
	seq := rapid.SampledFrom([]string{
		fmt.Sprintf("\x1b[%dA", p1),        // CUU
		fmt.Sprintf("\x1b[%dB", p1),        // CUD
		fmt.Sprintf("\x1b[%dC", p1),        // CUF
		fmt.Sprintf("\x1b[%dD", p1),        // CUB
		fmt.Sprintf("\x1b[%dE", p1),        // CNL
		fmt.Sprintf("\x1b[%dF", p1),        // CPL
		fmt.Sprintf("\x1b[%dG", p1),        // CHA
		fmt.Sprintf("\x1b[%d;%dH", p1, p2), // CUP
		fmt.Sprintf("\x1b[%dJ", p1%4),      // ED
		fmt.Sprintf("\x1b[%dK", p1%3),      // EL
		fmt.Sprintf("\x1b[%dX", p1),        // ECH
		fmt.Sprintf("\x1b[%dL", p1%10),     // IL
		fmt.Sprintf("\x1b[%dM", p1%10),     // DL
		fmt.Sprintf("\x1b[%dP", p1%10),     // DCH
		fmt.Sprintf("\x1b[%d@", p1%10),     // ICH
		fmt.Sprintf("\x1b[%dS", p1%10),     // SU
		fmt.Sprintf("\x1b[%dT", p1%10),     // SD
		fmt.Sprintf("\x1b[%d;%dr", p1, p2), // DECSTBM scroll region
		"\x1b[?1049h",                      // Alt screen enter
		"\x1b[?1049l",                      // Alt screen leave
		"\x1b[?2026h",                      // Sync output begin
		"\x1b[?2026l",                      // Sync output end
		"\x1b[?25h",                        // Show cursor
		"\x1b[?25l",                        // Hide cursor
		"\x1b7",                            // DECSC
		"\x1b8",                            // DECRC
		"\x1b[38;5;196;1m",                 // SGR 256-color bold
		"\x1b[0m",                          // SGR reset
		"\x1b]0;bright-title\x07",          // OSC title
		"\x1bPignored-dcs\x1b\\",           // DCS string
	}).Draw(t, "csi")
	_, _ = m.term.Write([]byte(seq))
}

func (m *terminalMachine) WriteRawBytes(t *rapid.T) {
	b := rapid.SliceOfN(rapid.Byte(), 1, 32).Draw(t, "raw")
	_, _ = m.term.Write(b)
}

func (m *terminalMachine) Resize(t *rapid.T) {
	cols := rapid.IntRange(1, 140).Draw(t, "newCols")
	rows := rapid.IntRange(1, 60).Draw(t, "newRows")
	m.term.Resize(cols, rows)
}

func (m *terminalMachine) Check(t *rapid.T) {
	ep := m.term.Epoch()
	if ep < m.lastEpoch {
		t.Fatalf("epoch moved backwards: %d < %d", ep, m.lastEpoch)
	}
	m.lastEpoch = ep

	snap := m.term.Snapshot(nil)
	if snap.Cols < 1 || snap.Rows < 1 {
		t.Fatalf("invalid snapshot dims: %dx%d", snap.Cols, snap.Rows)
	}
	if len(snap.Cells) != snap.Cols*snap.Rows {
		t.Fatalf("cell buffer length %d != %d*%d", len(snap.Cells), snap.Cols, snap.Rows)
	}
	if snap.CursorX < 0 || snap.CursorX >= snap.Cols {
		t.Fatalf("cursorX %d out of bounds [0, %d)", snap.CursorX, snap.Cols)
	}
	if snap.CursorY < 0 || snap.CursorY >= snap.Rows {
		t.Fatalf("cursorY %d out of bounds [0, %d)", snap.CursorY, snap.Rows)
	}
	_ = m.term.PlainText()
	_ = m.term.RecentLines(5)
}

func TestTerminalStateMachineRapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := &terminalMachine{}
		m.init(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}
