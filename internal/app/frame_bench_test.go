package app

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"modernc.org/libc"
	sqlite "modernc.org/sqlite/lib"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// BenchmarkFrameStages uses a fresh copy of the same database in every case.
// MAB_FRAME_DB selects an existing snapshot. Without it we use demo records.
// The ordinary ns/op includes Flush to io.Discard; compare frameWithoutFlush
// for the UI budget. A key is timed separately and a setup write is excluded.
func BenchmarkFrameStages(b *testing.B) {
	source := os.Getenv("MAB_FRAME_DB")
	if source == "" {
		source = filepath.Join(b.TempDir(), "demo.db")
		st, err := store.Open(source)
		if err != nil {
			b.Fatal(err)
		}
		defer st.Close()
		if err := store.SeedDefaults(b.Context(), st); err != nil {
			b.Fatal(err)
		}
		if err := store.SeedDemo(b.Context(), st); err != nil {
			b.Fatal(err)
		}
		for i := range 4 {
			id := fmt.Sprintf("frame-%d", i)
			for _, kind := range []string{"pane", "checklist", "queue", "pipeline"} {
				if _, err := st.Create(b.Context(), kind, id, map[string]any{"title": "Example " + id}); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	for _, id := range []pageID{pageFocus, pageFeed, pageTasks, pageAgents, pageByPane, pagePipelines, pageChecklists, pageQueues} {
		for _, load := range []string{"quiet", "fourBusyPanes", "backgroundList", "writerLock"} {
			for _, action := range []string{"steady", "j", "postWrite"} {
				// A write cannot be used to prime a frame under a held write lock.
				if load == "writerLock" && action == "postWrite" {
					continue
				}
				b.Run(string(id)+"/"+load+"/"+action, func(b *testing.B) {
					benchmarkFrames(b, source, id, load, action)
				})
			}
		}
	}
}

func benchmarkFrames(b *testing.B, source string, id pageID, load, action string) {
	st := frameStore(b, source)
	client, calls := frameClient(b, load == "fourBusyPanes")
	cat := catalog.NewDefault()
	a := New(Options{Store: st, Catalog: cat, Mux: client, Pipeline: client, Dispatcher: dispatch.New(st, cat, client, client)})
	a.SetSize(200, 56)
	note, err := st.Create(b.Context(), "note", "", map[string]any{"title": "Frame probe"})
	if err != nil {
		b.Fatal(err)
	}
	// Fail loudly if a driver or protocol change disables either probe.
	sqlProbe, rpcProbe := countFrameCalls(calls, func() {
		if _, err := st.Get(b.Context(), note.Ref()); err != nil {
			b.Fatal(err)
		}
		if _, err := client.Status(); err != nil {
			b.Fatal(err)
		}
	})
	if sqlProbe == 0 || rpcProbe == 0 {
		b.Fatalf("counter calibration failed: SQL=%d daemon=%d", sqlProbe, rpcProbe)
	}
	a.prepareFramePage(b, id)
	switch load {
	case "backgroundList":
		frameLists(b, st)
	case "writerLock":
		frameWriterLock(b, st.Path())
	}

	var times frameTiming
	var keyTimes []time.Duration
	var queries, requests, maxQueries, maxRequests int64
	n := 0
	measure := func(timed bool) {
		if timed {
			b.StopTimer()
		}
		if action == "postWrite" {
			if _, err := st.SetProperty(b.Context(), note.Ref(), "title", fmt.Sprintf("Frame %d", n)); err != nil {
				b.Fatal(err)
			}
		}
		if action == "j" {
			// Restore the starting row between samples instead of measuring
			// hundreds of attempts to move past the final row.
			if n > 0 {
				a.HandleKeyForTest(keymap.Key{Name: "k", Rune: 'k'})
				a.renderAndFlush(io.Discard)
			}
			start := time.Now()
			a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
			keyTimes = append(keyTimes, time.Since(start))
		}
		if timed {
			b.StartTimer()
		}
		sqlCalls, rpcCalls := countFrameCalls(calls, func() { a.renderFrame(io.Discard, &times) })
		queries += sqlCalls
		requests += rpcCalls
		maxQueries = max(maxQueries, sqlCalls)
		maxRequests = max(maxRequests, rpcCalls)
		n++
	}
	for b.Loop() {
		measure(true)
	}
	for n < 1000 {
		measure(false)
	}
	b.ReportMetric(float64(n), "frames")
	b.ReportMetric(float64(queries)/float64(n), "SQL/frame")
	b.ReportMetric(float64(requests)/float64(n), "daemon/frame")
	b.ReportMetric(float64(maxQueries), "SQL-max/frame")
	b.ReportMetric(float64(maxRequests), "daemon-max/frame")
	report := func(name string, median, p99, worst time.Duration) {
		b.ReportMetric(float64(median), name+"-p50-ns")
		b.ReportMetric(float64(p99), name+"-p99-ns")
		b.ReportMetric(float64(worst), name+"-max-ns")
	}
	times.report(report)
	if len(keyTimes) > 0 {
		reportFrameTimes("handleKey", keyTimes, report)
	}
}

func (a *App) prepareFramePage(b testing.TB, id pageID) {
	a.refreshCacheIfNeeded()
	// Go directly to the named host even if navigation replaces Agents by Panes.
	a.ui.standOn(id)
	a.renderAndFlush(io.Discard)
	if _, ok := a.hostedFacts(); !ok {
		b.Fatalf("no page for %s", id)
	}
	a.renderAndFlush(io.Discard)
}

// Register the SQLite trace only while opening this scratch store. The
// resulting callback dies with the connection. Match the measured call site
// on the stack to exclude concurrent lists and other background helpers.
func frameStore(b testing.TB, source string) *store.Store {
	path := filepath.Join(b.TempDir(), "frame.db")
	abs, err := filepath.Abs(source)
	if err != nil {
		b.Fatal(err)
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", path); err != nil {
		b.Fatal(err)
	}
	tls := libc.NewTLS()
	b.Cleanup(tls.Close)
	hook := frameCallback(installFrameTrace)
	if rc := sqlite.Xsqlite3_auto_extension(tls, hook); rc != sqlite.SQLITE_OK {
		b.Fatalf("register SQLite trace: %d", rc)
	}
	// Until the end: the store opens more connections to read from when it needs them.
	b.Cleanup(func() { sqlite.Xsqlite3_cancel_auto_extension(tls, hook) })
	st, err := store.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	return st
}

// The ccgo callback ABI matches modernc.org/sqlite's cFuncPointer. Only
// package-level functions have the static lifetime required here.
func frameCallback[T any](f T) uintptr { return *(*uintptr)(unsafe.Pointer(&f)) }

func installFrameTrace(tls *libc.TLS, db, _, _ uintptr) int32 {
	return sqlite.Xsqlite3_trace_v2(tls, db, sqlite.SQLITE_TRACE_STMT, frameCallback(countFrameSQL), 0)
}

var frameCaller atomic.Uintptr
var frameSQL atomic.Int64

// frameWaits counts the requests to the daemon for which the measured frame itself waited. It is nil
// in the benchmark, because looking for that stops all goroutines.
var frameWaits atomic.Pointer[atomic.Int64]

// noteFrameWait looks who waits for the answer: the server calls it before it gives one.
func noteFrameWait() {
	waits := frameWaits.Load()
	if waits == nil || frameCaller.Load() == 0 {
		return
	}
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	for ; n == len(buf); n = runtime.Stack(buf, true) {
		buf = make([]byte, 2*len(buf))
	}
	for stack := range strings.SplitSeq(string(buf[:n]), "\n\n") {
		if strings.Contains(stack, "app.countFrameCalls(") && strings.Contains(stack, "daemon.(*Client).callOn(") {
			waits.Add(1)
			return
		}
	}
}

func countFrameSQL(_ *libc.TLS, _ uint32, _, _, _ uintptr) int32 {
	if pc := frameCaller.Load(); pc != 0 {
		var buf [64]uintptr
		for stack := buf[:]; ; stack = make([]uintptr, len(stack)*2) {
			n := runtime.Callers(2, stack)
			if slices.Contains(stack[:n], pc) {
				frameSQL.Add(1)
				break
			}
			if n < len(stack) {
				break
			}
		}
	}
	return 0
}

//go:noinline
func countFrameCalls(calls *atomic.Int64, run func()) (int64, int64) {
	var caller [1]uintptr
	runtime.Callers(2, caller[:])
	frameSQL.Store(0)
	frameCaller.Store(caller[0])
	defer frameCaller.Store(0)
	before := calls.Load()
	run()
	return frameSQL.Load(), calls.Load() - before
}

// Use the real client and its caches against a private socket. Count requests
// received on the wire, including any concurrent client activity during the
// frame. Cached lookups and subscription traffic do not count as calls.
func frameClient(b testing.TB, busy bool) (*daemon.Client, *atomic.Int64) {
	dir, err := os.MkdirTemp("/tmp", "frame-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { os.Remove(dir) })
	path := filepath.Join(dir, "rpc")
	listener, err := net.Listen("unix", path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { listener.Close() })
	var panes []mux.PaneInfo
	if busy {
		for i := range 4 {
			id := fmt.Sprintf("frame-%d", i)
			panes = append(panes, mux.PaneInfo{ID: id, Title: "Busy " + id, Harness: "claude", Status: "running", TermStatus: "active", Alive: true, Cols: 80, Rows: 24})
		}
	}
	var calls atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveFrameRPC(conn, panes, &calls)
		}
	}()
	client, err := daemon.Dial(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { client.Detach() })
	return client, &calls
}

func serveFrameRPC(conn net.Conn, panes []mux.PaneInfo, calls *atomic.Int64) {
	defer conn.Close()
	in, out := json.NewDecoder(conn), json.NewEncoder(conn)
	sizes := map[string][2]int{}
	for {
		var req struct {
			ID     uint64
			Method string
			Params json.RawMessage
		}
		if in.Decode(&req) != nil {
			return
		}
		if req.Method == "subscribe" || req.Method == "subscribe_app" {
			if req.Method == "subscribe_app" {
				_ = out.Encode(map[string]string{"event": "app_subscribed"})
			}
			_, _ = io.Copy(io.Discard, conn)
			return
		}
		var data any
		if req.ID != 0 {
			calls.Add(1)
			noteFrameWait()
		}
		switch req.Method {
		case "mux.list":
			data = panes
		case "mux.resize", "mux.snapshot_cells":
			var p struct {
				ID         string
				Cols, Rows int
			}
			if json.Unmarshal(req.Params, &p) != nil {
				return
			}
			if req.Method == "mux.resize" {
				sizes[p.ID] = [2]int{p.Cols, p.Rows}
				break
			}
			size, ok := sizes[p.ID]
			if !ok {
				size = [2]int{80, 24}
			}
			// Epoch zero in the list means every visible pane needs a
			// fresh picture. Change the picture with every request.
			epoch := calls.Load()
			cells := make([]vt.Cell, size[0]*size[1])
			for i := range cells {
				cells[i] = vt.Cell{Rune: 'a' + rune((int64(i)+epoch)%26), Width: 1}
			}
			data = map[string]any{"cols": size[0], "rows": size[1], "epoch": epoch, "cellsB64": daemon.EncodeCells(cells)}
		}
		if out.Encode(map[string]any{"id": req.ID, "data": data}) != nil {
			return
		}
	}
}

func frameLists(b *testing.B, st *store.Store) {
	stop := make(chan struct{})
	done := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		close(started)
		for {
			if _, err := st.List(context.Background(), domain.Query{Kind: "turn"}); err != nil {
				done <- err
				return
			}
			select {
			case <-stop:
				done <- nil
				return
			case <-ticker.C:
			}
		}
	}()
	b.Cleanup(func() {
		close(stop)
		if err := <-done; err != nil {
			b.Error(err)
		}
	})
	<-started
}

// Hold a real SQLite writer lock in a second process until the parent closes
// stdin. No shell or system SQLite binary is needed.
func frameWriterLock(b *testing.B, path string) {
	exe, err := os.Executable()
	if err != nil {
		b.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestFrameWriterProcess$")
	cmd.Env = append(os.Environ(), "MAB_FRAME_LOCK_DB="+path)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		b.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		b.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			b.Error(err)
		}
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "locked\n" {
		b.Fatalf("writer lock: %q %v", line, err)
	}
}

func TestFrameWriterProcess(t *testing.T) {
	path := os.Getenv("MAB_FRAME_LOCK_DB")
	if path == "" {
		t.Skip("benchmark helper")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
	if _, err := db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
}
