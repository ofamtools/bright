package entry

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/entry/launch"
	"ofam.dev/mabuchii/internal/store"
)

// TestMain is also the other program that has a database open.
func TestMain(m *testing.M) {
	if path := os.Getenv("MABUCHII_TEST_HOLDS"); path != "" {
		st, err := store.Open(path)
		if err != nil {
			os.Exit(1)
		}
		os.Stdout.WriteString("open\n")
		_, _ = io.Copy(io.Discard, os.Stdin)
		st.Close()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOnlyTheDaemonMovesTheSavedDataOn(t *testing.T) {
	ctx := context.Background()
	dir, err := os.MkdirTemp("/tmp", "mabuchii-saved-*") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path, sock := filepath.Join(dir, "bright.db"), filepath.Join(dir, "b.sock")
	t.Setenv("HOME", dir)
	t.Setenv("MABUCHII_DB", path)
	t.Setenv("MABUCHII_SOCKET", sock)
	was := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = was })
	buildinfo.Version = buildinfo.Changelog()[0].Version

	// ui.zoom_covers came with v0.3.115. The data are as v0.3.114 left them.
	zoom := domain.Ref{Kind: "setting", ID: "ui.zoom_covers"}
	list := []string{"task", "list"}
	if err := run(list); err != nil {
		t.Fatalf("alone on a new database: %v", err)
	}
	change := func(do func(st *store.Store)) {
		t.Helper()
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		do(st)
	}
	hasZoom := func() (has bool) {
		change(func(st *store.Store) {
			_, err := st.Get(ctx, zoom)
			has = err == nil
		})
		return has
	}
	if !hasZoom() {
		t.Fatal("a command alone did not fill a new database")
	}
	change(func(st *store.Store) {
		if err := st.Delete(ctx, domain.Ref{Kind: "data_version", ID: "mabuchii"}); err != nil {
			t.Fatal(err)
		}
		recs, err := st.List(ctx, domain.Query{Kind: "change"})
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range recs {
			if buildinfo.Newer(rec.StringProp("version"), "v0.3.114") {
				_ = st.Delete(ctx, rec.Ref())
			}
		}
		if err := st.Delete(ctx, zoom); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Create(ctx, "setting", "other", map[string]any{"title": "Like ui.zoom_covers", "value": "mine"}); err != nil {
			t.Fatal(err)
		}
	})

	// Beside a daemon.
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	serving, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.NewServer(st, sock).Start(serving) }()
	dc, notice := launch.DaemonForWindow(path, sock)
	if dc == nil {
		t.Fatal(notice)
	}
	_ = dc.Detach()
	if err := run(list); err != nil {
		t.Error(err)
	}
	err = run([]string{"record", "set", "setting", zoom.ID, "value", "window"})
	if err == nil || !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "ui.zoom_covers needs v0.3.115; the saved data are of v0.3.114") {
		t.Errorf("a setting that is not there yet: %v", err)
	}
	if other, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "other"}); err != nil || other.StringProp("value") != "mine" {
		t.Errorf("the setting with a name like it is now %v, %v", other.Props["value"], err)
	}
	if err := run([]string{"daemon", "serve"}); err == nil || !strings.Contains(err.Error(), "already listening") {
		t.Errorf("a second daemon: %v", err)
	}
	if hasZoom() {
		t.Error("something else than the daemon moved the data on")
	}
	stop()
	<-done
	st.Close()

	// Without a daemon, beside another program.
	other := exec.Command(os.Args[0])
	other.Env = append(os.Environ(), "MABUCHII_TEST_HOLDS="+path)
	in, _ := other.StdinPipe()
	out, _ := other.StdoutPipe()
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "open\n" {
		t.Fatalf("the other program says %q, %v", line, err)
	}
	err = run(list)
	in.Close()
	_ = other.Wait()
	if err != nil || hasZoom() {
		t.Errorf("beside another program: %v, moved on: %v", err, hasZoom())
	}

	// Alone, but older than the data.
	buildinfo.Version = "v0.3.100"
	if err := run(list); err != nil || hasZoom() {
		t.Errorf("an older command: %v, changed the data: %v", err, hasZoom())
	}
	buildinfo.Version = buildinfo.Changelog()[0].Version
	if err := run(list); err != nil || !hasZoom() {
		t.Errorf("alone: %v, moved on: %v", err, hasZoom())
	}
}
