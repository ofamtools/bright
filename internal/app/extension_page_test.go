package app

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/extrpc"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/extpage"
)

// fakeTool speaks --mabuchii-api. It writes its process ID and each page.do to files.
const fakeTool = `#!/bin/sh
echo $$ >> "$(dirname "$0")/pids"
while IFS= read -r l; do
  id=${l#*\"id\":}; id=${id%%,*}; id=${id%%\}*}; d='{}'
  case "$l" in
    *page.spec*) d='{"title":"Fake Tool"}' ;;
    *page.read*) d='{"rows":[{"id":"r1","title":"Row one"},{"id":"r2","title":"Row two"}],"total":2}' ;;
    *page.do*) printf '%s\n' "$l" >> "$(dirname "$0")/done" ;;
  esac
  printf '{"id":%s,"data":%s}\n' "$id" "$d"
done
`

func newToolUI(t *testing.T) *uiHarness {
	u := newUI(t)
	t.Setenv("MABUCHII_NO_EXEC", "0")
	u.a = New(Options{Store: u.st, Catalog: u.a.catalog, Mux: u.a.mux, Pipeline: u.a.pipeline, Dispatcher: dispatch.New(u.st, u.a.catalog, u.a.mux, u.a.pipeline)})
	u.a.SetSize(uiW, uiH)
	t.Cleanup(u.a.endTools)
	return u
}

func (h *uiHarness) save(kind, id string, props map[string]any) {
	h.t.Helper()
	if _, err := h.st.Upsert(context.Background(), kind, id, props); err != nil {
		h.t.Fatal(err)
	}
	h.a.refreshCacheIfNeeded()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func TestExtensionPageHasAnIdentityItsToolKeysAndEndsItsProcess(t *testing.T) {
	u := newToolUI(t)
	u.save("setting", extpage.SettingAsync, map[string]any{"value": false})
	u.save("setting", extpage.SettingIdleTTL, map[string]any{"value": 0})
	dir := t.TempDir()
	bin := filepath.Join(dir, "o-fake")
	if err := os.WriteFile(bin, []byte(fakeTool), 0o755); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	runs := func(n int) bool {
		pids := strings.Fields(read("pids"))
		if len(pids) != n {
			return false
		}
		pid, _ := strconv.Atoi(pids[n-1])
		return syscall.Kill(pid, 0) == nil
	}
	u.save("setting", domain.SideNavCustomPagesSetting, map[string]any{"value": "pinned_only"})
	u.save("page", "pg-fake", map[string]any{"title": "Fake", "pageKind": "extension", "binary": bin, "extensionId": "ext-o-fake", "pinned": true})
	u.save("binding", "ext.o-fake.flat", map[string]any{"key": "alt+y", "mode": "minor.tool.o-fake", "action": "json.flatten", "enabled": true})

	u.a.openCustomPage("pg-fake")
	u.wantScreen("Row one")
	if tok, _ := u.a.currentPinToken(); !u.a.ui.onPage(pageExtension) || u.a.openPageID() != "pg-fake" || tok != "page:pg-fake" {
		t.Fatalf("page %q, open %q, pin %q", u.a.ui.currentPage(), u.a.openPageID(), tok)
	}
	tabs := u.a.topBarTabs()
	if at := u.a.ui.currentTab(tabs, u.a.openPageID()); at < 0 || tabs[at].customID != "pg-fake" {
		t.Fatalf("its own tab is not the current one: %d of %+v", at, tabs)
	}

	u.press("j", "alt+y")
	if got := read("done"); !strings.Contains(got, `"action":"json.flatten"`) || !strings.Contains(got, `"rowId":"r2"`) {
		t.Fatalf("the key of the tool did not reach page.do: %q, status %q", got, u.a.ui.statusMsg)
	}

	if !runs(1) {
		t.Fatal("the tool does not run while its page is open")
	}
	u.a.switchPage(pageTasks)
	if runs(1) {
		t.Fatal("the tool still runs after its page was left")
	}
	if !u.a.navBack() || u.a.openPageID() != "pg-fake" || !runs(2) {
		t.Fatalf("back did not open the page again: page %q, open %q", u.a.ui.currentPage(), u.a.openPageID())
	}
	u.a.ui.standOn(pageTasks)
	u.a.ui.standOn(pageExtension) // as page.Back does, which shows no record
	u.wantScreen("Row two")
	if !runs(3) {
		t.Fatal("the page that came back has no tool")
	}

	u.a.ui.standOn(pageTasks)
	if u.a.previewSideTab("page:pg-fake"); !u.a.ui.onPage(pageExtension) {
		t.Fatalf("the list previews it on %q", u.a.ui.currentPage())
	}
	u.a.cancelSideTabs()

	u.save("setting", domain.OffLimitsSetting, map[string]any{"value": "program:o-fake"})
	before := read("pids")
	u.a.openCustomPage("pg-fake")
	if read("pids") != before || !strings.Contains(u.a.ui.statusMsg, "Off limits") {
		t.Fatalf("a tool that is off limits was started, status %q", u.a.ui.statusMsg)
	}
	u.save("setting", extpage.SettingEnabled, map[string]any{"value": false})
	if u.a.openCustomPage("pg-fake"); !u.a.ui.onPage(pageCustom) {
		t.Fatalf("switched off, it opened on %q", u.a.ui.currentPage())
	}
}

func TestExtensionPageKeepsItsToolWarmAndLoadsInTheBackground(t *testing.T) {
	u := newToolUI(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "o-fake")
	if err := os.WriteFile(bin, []byte(fakeTool), 0o755); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	shown := func() bool { return strings.Contains(u.screen(), "Row two") }
	u.save("page", "pg-fake", map[string]any{"title": "Fake", "pageKind": "extension", "binary": bin, "extensionId": "ext-o-fake"})
	u.save("binding", "ext.o-fake.flat", map[string]any{"key": "alt+y", "mode": "minor.tool.o-fake", "action": "json.flatten", "enabled": true})

	u.a.openCustomPage("pg-fake")
	eventually(t, "the rows come in", shown)
	u.press("j", "alt+y")
	eventually(t, "the key reaches the tool", func() bool { return strings.Contains(read("done"), `"rowId":"r2"`) })

	first := read("pids")
	u.a.switchPage(pageTasks)
	u.a.openCustomPage("pg-fake")
	eventually(t, "the rows come in again", shown)
	if got := read("pids"); got != first {
		t.Fatalf("coming back started another process: %q, then %q", first, got)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(first))
	u.a.switchPage(pageTasks)
	if u.a.endTools(); syscall.Kill(pid, 0) == nil {
		t.Fatal("the warm tool outlives Mabuchii")
	}
}

func TestPanePageGivesItsSocketTakesKeysAndFindsItsPaneAgain(t *testing.T) {
	u := newToolUI(t)
	out := filepath.Join(t.TempDir(), "env")
	u.save("page", "pg-tty", map[string]any{"title": "Terminal Tool", "pageKind": "pane", "extensionId": "ext-tty",
		"command": `printf '%s' "$MAB_SIDEBAND $MABUCHII_SIDEBAND" > ` + out + `; exec cat`})
	u.save("binding", "ext.tty.kill", map[string]any{"key": "alt+y", "mode": "minor.tool.tty", "action": "proc.kill", "enabled": true})

	u.a.openCustomPage("pg-tty")
	var sock string
	eventually(t, "the program got the socket", func() bool {
		b, _ := os.ReadFile(out)
		one, two, _ := strings.Cut(string(b), " ")
		sock = one
		return one != "" && one == two
	})
	u.screen()
	panes := u.a.mux.List()
	if len(panes) != 1 {
		t.Fatalf("panes: %+v", panes)
	}
	if rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "pane", ID: panes[0].ID}); err != nil || rec.StringProp("pageId") != "pg-tty" {
		t.Fatalf("the pane does not name its page: %+v %v", rec.Props, err)
	}

	dial := func() *bufio.Scanner {
		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_ = json.NewEncoder(conn).Encode(extrpc.SidebandMessage{Method: "tool.hello", ToolID: "tty", Title: "Said Hello"})
		return bufio.NewScanner(conn)
	}
	lines := dial()
	eventually(t, "the page wakes up for the hello", func() bool {
		return u.a.over.hostedWakeDue(time.Now()) && strings.Contains(u.screen(), "Said Hello")
	})
	// The key that the owner gave comes first, then what the key does.
	if !lines.Scan() || !strings.Contains(lines.Text(), `"host.sync"`) || !strings.Contains(lines.Text(), `"proc.kill":"alt+y"`) {
		t.Fatalf("the kept key did not reach the tool: %q", lines.Text())
	}
	u.press("alt+y")
	if !lines.Scan() || !strings.Contains(lines.Text(), `"host.do"`) || !strings.Contains(lines.Text(), "proc.kill") {
		t.Fatalf("the key of the tool did not reach it: %q", lines.Text())
	}

	u.press("enter")
	if !u.a.ui.inTerminal() || u.a.ui.attachedPane() != panes[0].ID {
		t.Fatalf("enter attached %q, status %q", u.a.ui.attachedPane(), u.a.ui.statusMsg)
	}
	u.a.ui.detachTerminal()

	u.a.switchPage(pageTasks)
	if _, err := os.Stat(sock); err == nil {
		t.Fatal("the socket is still there after the page was left")
	}
	u.a.openCustomPage("pg-tty")
	u.screen()
	if got := u.a.mux.List(); len(got) != 1 {
		t.Fatalf("coming back started another pane: %+v", got)
	}
	dial()

	u.a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	u.screen()
	if u.press("enter"); len(u.a.mux.List()) != 2 || u.a.ui.attachedPane() == panes[0].ID {
		t.Fatalf("restart stayed on the old pane %q of %+v", u.a.ui.attachedPane(), u.a.mux.List())
	}
}
