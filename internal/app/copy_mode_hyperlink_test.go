package app

import (
	"bytes"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestCopyModePreservesOSC8Hyperlinks(t *testing.T) {
	term := vt.New(40, 4)
	_, _ = term.Write([]byte("see \x1b]8;id=cm1;https://copy.example\x1b\\Docs\x1b]8;;\x1b\\ ok"))
	styled, lines, links, _, _, curX, curY, _ := term.StyledHistoryWithLinks()

	cm := newCopyModeState("pane-1", "test", lines, styled, curY, curX, 0, 4, false, false)
	cm.setLinks(links)

	scr := render.NewScreen(40, 6)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	cm.renderInline(scr, render.Rect{X: 0, Y: 0, W: 40, H: 4}, pal)

	if l, ok := scr.LinkAt(4, 0); !ok || l.URI != "https://copy.example" || l.Params != "id=cm1" {
		t.Fatalf("copy mode link = %+v ok=%v", l, ok)
	}
	var out bytes.Buffer
	if _, _, err := scr.Flush(&out); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if !strings.Contains(out.String(), "\x1b]8;id=cm1;https://copy.example\x1b\\") {
		t.Fatalf("expected OSC 8 in copy mode flush: %q", out.String())
	}
}
