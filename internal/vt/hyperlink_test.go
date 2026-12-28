package vt

import (
	"fmt"
	"strings"
	"testing"
)

func TestTerminalOSC8Hyperlinks(t *testing.T) {
	term := New(40, 6)
	// BEL terminator with params, SGR reset inside link must NOT clear the link, ST closes it.
	_, _ = term.Write([]byte("go \x1b]8;id=doc1;https://bright.dev/docs\x07\x1b[1;34mDocs\x1b[0m!\x1b]8;;\x1b\\ end"))

	snap := term.Snapshot(nil)
	if _, ok := snap.LinkAt(0, 0); ok {
		t.Fatal("expected plain prefix 'g' to have no link")
	}
	for x := 3; x <= 7; x++ { // "Docs!"
		l, ok := snap.LinkAt(x, 0)
		if !ok || l.URI != "https://bright.dev/docs" || l.Params != "id=doc1" {
			t.Fatalf("cell (%d,0) link = %+v ok=%v, want bright.dev/docs id=doc1", x, l, ok)
		}
	}
	if _, ok := snap.LinkAt(8, 0); ok {
		t.Fatal("expected trailing ' end' after OSC 8 close to have no link")
	}
	if got := term.PlainText(); got != "go Docs! end" {
		t.Fatalf("PlainText = %q, want %q", got, "go Docs! end")
	}
}

func TestTerminalOSC8LongURLWideCharsAndResets(t *testing.T) {
	term := New(40, 4)
	longURL := "https://example.com/" + strings.Repeat("segment/", 120) // > 960 bytes (well above old 512 cap)
	_, _ = term.Write([]byte("\x1b]8;;" + longURL + "\x1b\\中A\x1b]8;;\x1b\\"))
	snap := term.Snapshot(nil)
	for x := 0; x <= 2; x++ { // wide '中' (cols 0..1) + 'A' (col 2)
		l, ok := snap.LinkAt(x, 0)
		if !ok || l.URI != longURL {
			t.Fatalf("cell (%d,0) long URL = %q ok=%v, want len=%d", x, l.URI, ok, len(longURL))
		}
	}

	// Oversized OSC 8 (> 4096 bytes) must be ignored without leaking or corrupting the grid.
	hugeURL := "https://example.com/" + strings.Repeat("x", 5000)
	_, _ = term.Write([]byte("\r\n\x1b]8;;" + hugeURL + "\x1b\\plain\x1b]8;;\x1b\\"))
	snap = term.Snapshot(nil)
	if _, ok := snap.LinkAt(0, 1); ok {
		t.Fatal("expected oversized OSC 8 URL to be ignored")
	}

	// DECSTR (CSI ! p) and RIS (ESC c) clear active link.
	_, _ = term.Write([]byte("\x1b]8;;https://open.example\x1b\\\x1b[!pB"))
	snap = term.Snapshot(nil)
	if _, ok := snap.LinkAt(5, 1); ok {
		t.Fatal("expected DECSTR to clear active hyperlink")
	}

	// Erase line (CSI 2 K) clears link cells.
	_, _ = term.Write([]byte("\x1b[1;1H\x1b[2K"))
	snap = term.Snapshot(nil)
	if _, ok := snap.LinkAt(0, 0); ok {
		t.Fatal("expected CSI 2K to clear link on row 0")
	}
}

func TestTerminalOSC8ScrollbackStateAndSplitUpgrade(t *testing.T) {
	term := New(30, 3)
	_, _ = term.Write([]byte("\x1b]8;id=s0;https://sb.example/0\x1b\\scroll-link\x1b]8;;\x1b\\\r\n"))
	_, _ = term.Write([]byte("row1\r\nrow2\r\n\x1b]8;;https://live.example\x1b\\live")) // note: active link left open!

	// Scrollback snapshot preserves evicted link.
	sbSnap := term.SnapshotAt(1, nil)
	if l, ok := sbSnap.LinkAt(0, 0); !ok || l.URI != "https://sb.example/0" || l.Params != "id=s0" {
		t.Fatalf("scrollback link = %+v ok=%v", l, ok)
	}

	// ExportState / Restore preserves live, scrollback, and open pen link.
	restored := Restore(term.ExportState())
	_, _ = restored.Write([]byte("-more\x1b]8;;\x1b\\"))
	rSnap := restored.Snapshot(nil)
	if l, ok := rSnap.LinkAt(5, 2); !ok || l.URI != "https://live.example" {
		t.Fatalf("open active link did not survive Restore: %+v ok=%v", l, ok)
	}
	rSB := restored.SnapshotAt(1, nil)
	if l, ok := rSB.LinkAt(0, 0); !ok || l.URI != "https://sb.example/0" {
		t.Fatalf("scrollback link did not survive Restore: %+v ok=%v", l, ok)
	}

	// StyledHistoryWithLinks preserves both scrollback and live links.
	styled, _, links, _, _, _, _, sb := restored.StyledHistoryWithLinks()
	if sb == 0 || len(links) < 2 {
		t.Fatalf("expected >=2 links in styled history, got sb=%d links=%+v", sb, links)
	}
	if id := styled[0][0].Link; id == 0 || links[id-1].URI != "https://sb.example/0" {
		t.Fatalf("styled scrollback cell link mismatch: id=%d links=%+v", id, links)
	}

	// Upgrade split mid-OSC-8 sequence at every byte boundary.
	const seq = "x\x1b]8;id=sp;https://split.example/a\x1b\\CLICK\x1b]8;;\x1b\\y"
	for i := range len(seq) {
		a := New(30, 2)
		_, _ = a.Write([]byte(seq[:i]))
		b := Restore(a.ExportState())
		_, _ = b.Write([]byte(seq[i:]))
		sn := b.Snapshot(nil)
		if l, ok := sn.LinkAt(1, 0); !ok || l.URI != "https://split.example/a" || l.Params != "id=sp" {
			t.Fatalf("split at %d: link = %+v ok=%v", i, l, ok)
		}
		if _, ok := sn.LinkAt(6, 0); ok {
			t.Fatalf("split at %d: trailing 'y' should have no link", i)
		}
	}
}

// Dead links are swept only when the table grows past its threshold, so between two sweeps
// it may hold up to that many. It must never hold more, and a sweep must keep live links.
func TestTerminalOSC8CompactsDeadLinks(t *testing.T) {
	const threshold = 1024
	term := New(20, 2)
	term.maxScroll = 5
	uri := func(i int) string { return fmt.Sprintf("https://dead.example/%d", i) }
	sweeps, before := 0, 0
	for i := range 3 * threshold {
		_, _ = term.Write([]byte(fmt.Sprintf("\x1b]8;;%s\x1b\\L%d\x1b]8;;\x1b\\\r\n", uri(i), i)))
		n := term.links.Len()
		if n > threshold {
			t.Fatalf("after link %d: table len=%d, want at most %d", i, n, threshold)
		}
		if n < before {
			sweeps++
		}
		before = n
		if i == 0 {
			continue
		}
		// The row before was written before this link's sweep, and sits in the scrollback now.
		snap := term.SnapshotAt(1, nil)
		for y, want := range []string{uri(i - 1), uri(i)} {
			if l, ok := snap.LinkAt(0, y); !ok || l.URI != want {
				t.Fatalf("after link %d: row %d link = %+v ok=%v, want %s", i, y, l, ok, want)
			}
		}
	}
	if sweeps < 2 {
		t.Fatalf("expected repeated sweeps of dead links, got %d", sweeps)
	}
}
