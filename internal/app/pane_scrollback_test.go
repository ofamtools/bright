package app

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/agents"
)

func TestDetachedPaneScrollbackWithPgUpPgDnAndCtrlBFUD(t *testing.T) {
	a, _, m := newRealShellTestApp(t)

	// Spawn a shell that emits 80 numbered lines so scrollback has plenty of history!
	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-scroll-test",
		Title:   "Scrollback Shell",
		Harness: "shell",
		Command: "i=1; while [ $i -le 80 ]; do echo LINE_$i; i=$((i+1)); done; sleep 10",
		Cols:    80,
		Rows:    12,
	})
	if err != nil {
		t.Fatalf("spawn scrollback pane: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText(info.ID)
		if strings.Contains(txt, "LINE_80") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	a.SetSize(120, 26)
	a.ui.inspectorOpen = false
	a.ui.page = pageAgents
	a.tell(pageAgents, agents.Zoom())
	a.refreshCacheIfNeeded()

	renderText := func() string {
		var sink bytes.Buffer
		a.RenderFrame(&sink)
		sw, sh := a.screen.Size()
		var sb strings.Builder
		for y := 0; y < sh; y++ {
			for x := 0; x < sw; x++ {
				r := a.screen.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				sb.WriteRune(r)
			}
			sb.WriteByte('\n')
		}
		return sb.String()
	}

	// Initially at live bottom: sees LINE_80, no SCROLL badge.
	frame := renderText()
	if !strings.Contains(frame, "LINE_80") {
		t.Fatalf("expected live bottom frame to contain LINE_80:\n%s", frame)
	}
	if strings.Contains(frame, "SCROLL -") {
		t.Fatalf("live bottom should not show SCROLL badge")
	}

	// pgup (up == back) scrolls BACK into history!
	a.HandleKeyForTest(keymap.Key{Name: "pgup"})
	off1 := a.terms.scroll(info.ID)
	if off1 <= 0 {
		t.Fatalf("expected pgup to scroll back (offset > 0), got %d", off1)
	}
	frame = renderText()
	if !strings.Contains(frame, fmt.Sprintf("SCROLL -%d/", off1)) {
		t.Fatalf("expected SCROLL -%d/ badge in header:\n%s", off1, frame)
	}

	// ctrl+u (up == back) scrolls further back; ctrl+b (back full page) scrolls even further!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	off2 := a.terms.scroll(info.ID)
	if off2 <= off1 {
		t.Fatalf("expected ctrl+u to increase scrollback offset (%d -> %d)", off1, off2)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+b"})
	off3 := a.terms.scroll(info.ID)
	if off3 <= off2 {
		t.Fatalf("expected ctrl+b to scroll further back (%d -> %d)", off2, off3)
	}
	frame = renderText()
	if strings.Contains(frame, "LINE_80") {
		t.Fatalf("scrolled-back view should no longer show bottom LINE_80:\n%s", frame)
	}

	// ctrl+d (down == forward) and pgdn and ctrl+f scroll forward toward bottom!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+d"})
	off4 := a.terms.scroll(info.ID)
	if off4 >= off3 {
		t.Fatalf("expected ctrl+d to move forward (%d -> %d)", off3, off4)
	}
	a.HandleKeyForTest(keymap.Key{Name: "pgdn"})
	off5 := a.terms.scroll(info.ID)
	if off5 >= off4 {
		t.Fatalf("expected pgdn to move forward (%d -> %d)", off4, off5)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+f"})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+f"})
	if a.terms.scroll(info.ID) != 0 {
		t.Fatalf("expected ctrl+f to reach live bottom (0), got %d", a.terms.scroll(info.ID))
	}
	frame = renderText()
	if !strings.Contains(frame, "LINE_80") || strings.Contains(frame, "SCROLL -") {
		t.Fatalf("expected live bottom restored with LINE_80 and no SCROLL badge:\n%s", frame)
	}
}
