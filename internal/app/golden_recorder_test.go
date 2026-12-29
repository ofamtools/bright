package app

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

// The golden recorder writes down what a page draws, what it asks the shell for and which actions
// its keys run, at four window sizes. A page that moves to a view has to give the same recording:
//
//	BRIGHT_GOLDEN_DIR=/tmp/before go test -run TestGoldenRecorder ./internal/app   # on main
//	BRIGHT_GOLDEN_DIR=/tmp/after  go test -run TestGoldenRecorder ./internal/app   # on the branch
//	diff -r /tmp/before /tmp/after
//
// Nothing is compared with a file in the repo, so that a page may still change its look.

const goldenDirEnv = "BRIGHT_GOLDEN_DIR"

type goldenSize struct{ w, h int }

func goldenSizes() []goldenSize { return []goldenSize{{80, 24}, {120, 36}, {160, 48}, {200, 56}} }

// goldenNow is the time at which every recording is made.
var goldenNow = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

// GoldenRecorder drives one page of a real App and keeps what it sees.
type GoldenRecorder struct {
	app   *App
	id    pageID
	watch *watchedPage
	out   strings.Builder
}

// goldenBase is the database that every recording begins with, as a file, so that the builtin
// records are made only once.
func goldenBase(t *testing.T, seed func(*testing.T, *store.Store)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "base.db")
	atGoldenNow(t, func(t *testing.T) {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := store.SeedDefaults(context.Background(), st); err != nil {
			t.Fatal(err)
		}
		seed(t, st)
	})
	return path
}

// atGoldenNow runs do in a bubble whose clock stands at goldenNow. Getting there takes no time.
func atGoldenNow(t *testing.T, do func(*testing.T)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(goldenNow))
		do(t)
	})
}

// newGoldenRecorder opens a page over a copy of base. It has to run inside atGoldenNow.
func newGoldenRecorder(t *testing.T, id pageID, size goldenSize, base string) *GoldenRecorder {
	t.Helper()
	raw, err := os.ReadFile(base)
	path := filepath.Join(t.TempDir(), "bright.db")
	if err == nil {
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cat := catalog.NewDefault()
	m := &hubMux{recent: map[string][]string{}}
	a := New(Options{Store: st, Catalog: cat, Mux: m, Dispatcher: dispatch.New(st, cat, m, nil)})
	// The pages about this machine would show its devices and its load.
	a.audio.readAt(goldenNow.AddDate(1, 0, 0))
	a.system.readAt(goldenNow.AddDate(1, 0, 0))
	r := &GoldenRecorder{app: a, id: id}
	if p, ok := a.hosted.pages[id]; ok {
		r.watch = &watchedPage{inner: p}
		a.hosted.pages[id] = r.watch
	}
	a.SetSize(size.w, size.h)
	a.switchPage(id)
	fmt.Fprintf(&r.out, "# %s at %dx%d\n", id, size.w, size.h)
	r.frame()
	return r
}

// Press sends one key through the shell and records what came of it.
func (r *GoldenRecorder) Press(k keymap.Key) {
	action := r.boundAction(k.Name)
	r.app.HandleKeyForTest(k)
	fmt.Fprintf(&r.out, "\n## key %s\n", k.Name)
	if action != "" {
		fmt.Fprintf(&r.out, "action %s\n", action)
	}
	r.frame()
}

// boundAction is the action that a binding of the shell gives a key now, by the shell's own rule
// for which keys the page takes itself.
func (r *GoldenRecorder) boundAction(key string) string {
	seq := strings.TrimSpace(r.app.keymap.Pending() + " " + key)
	for _, b := range r.app.hintBindings(r.app.currentFacts()) {
		if b.Key == seq {
			return b.Action
		}
	}
	return ""
}

// frame draws three times, since work that a frame starts in the background shows up in the next
// one, and lets that work end each time. Then it writes down what the page did since the
// last frame and what is on the screen.
func (r *GoldenRecorder) frame() {
	for range 3 {
		_, _, _ = r.app.RenderFrame(io.Discard)
		synctest.Wait()
	}
	if r.watch != nil {
		for _, line := range r.watch.take() {
			fmt.Fprintln(&r.out, line)
		}
	}
	if status := r.app.ui.statusMsg; status != "" {
		fmt.Fprintf(&r.out, "status %s\n", status)
	}
	fmt.Fprintf(&r.out, "page %s overlay %q colors %08x\n", r.app.ui.currentPage(), r.app.ui.currentOverlay(), r.colors())
	for line := range strings.Lines(screenText(r.app)) {
		fmt.Fprintln(&r.out, strings.TrimRight(line, " \n"))
	}
}

// colors is one number for the colors and attributes of all cells, and for the cursor.
func (r *GoldenRecorder) colors() uint32 {
	sum := fnv.New32a()
	w, h := r.app.screen.Size()
	for y := range h {
		for x := range w {
			c := r.app.screen.CellAt(x, y)
			fmt.Fprint(sum, c.FG, c.BG, c.Attrs, ";")
		}
	}
	x, y, shown := r.app.screen.Cursor()
	fmt.Fprint(sum, x, y, shown)
	return sum.Sum32()
}

func (r *GoldenRecorder) String() string { return r.out.String() }

// watchedPage passes everything on to a page and writes down its intents and effects. It has the
// optional methods of a page too, and answers for a page without them as if they were missing.
// ponytail: the shell also asks the Result page for its own type while a form lies over it, so a
// recording cannot open a form there.
type watchedPage struct {
	inner page.Page
	heard []string
}

func (w *watchedPage) Facts(s page.Snapshot) page.Facts    { return w.inner.Facts(s) }
func (w *watchedPage) Draw(c page.Canvas, s page.Snapshot) { w.inner.Draw(c, s) }
func (w *watchedPage) take() (heard []string)              { heard, w.heard = w.heard, nil; return heard }
func (w *watchedPage) note(what string, v any)             { w.heard = append(w.heard, what+" "+goldenText(v)) }
func (w *watchedPage) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if _, settle := in.(page.Settle); !settle { // one comes before each frame
		w.note("intent", in)
	}
	effects := w.inner.Do(in, s)
	for _, e := range effects {
		w.note("effect", e)
	}
	return effects
}

func (w *watchedPage) WakeAt() time.Time {
	if p, ok := w.inner.(page.Waker); ok {
		return p.WakeAt()
	}
	return time.Time{}
}

func (w *watchedPage) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p, ok := w.inner.(page.Finder); ok {
		return p.Found(s, match)
	}
	return nil, false
}

func (w *watchedPage) InSight(s page.Snapshot) []domain.Record {
	if p, ok := w.inner.(page.InSight); ok {
		return p.InSight(s)
	}
	return nil
}

func (w *watchedPage) Keep(s page.Snapshot) any {
	if p, ok := w.inner.(page.Keeper); ok {
		return p.Keep(s)
	}
	return nil
}

func (w *watchedPage) Resume(kept json.RawMessage, s page.Snapshot) {
	if p, ok := w.inner.(page.Keeper); ok {
		p.Resume(kept, s)
	}
}

var goldenAddress = regexp.MustCompile(`0x[0-9a-f]{6,}| m=[+-][0-9.]+`)

// goldenText is a value without what differs from run to run: addresses and the running clock.
func goldenText(v any) string {
	return goldenAddress.ReplaceAllString(fmt.Sprintf("%T%+v", v, v), "")
}

// RecordPageAtSizes records a page at the four sizes: as it opens, and after each key. The same
// page, base and keys always give the same text.
func RecordPageAtSizes(t *testing.T, id pageID, keys []string, base string) string {
	t.Helper()
	var out strings.Builder
	for _, size := range goldenSizes() {
		atGoldenNow(t, func(t *testing.T) {
			r := newGoldenRecorder(t, id, size, base)
			for _, name := range keys {
				k, err := keymap.ParseKey(name)
				if err != nil {
					t.Fatal(err)
				}
				r.Press(k)
			}
			out.WriteString(r.String() + "\n")
		})
	}
	return out.String()
}

// steadyMachine keeps the place, the time zone and the programs of this machine out of a recording.
func steadyMachine(t *testing.T) {
	t.Helper()
	home := filepath.Join("/tmp", "bright-golden-home")
	file := filepath.Join(home, "notes.md")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, home} {
		if err := os.Chtimes(path, goldenNow, goldenNow); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("BRIGHT_NO_EXEC", "1")
	zone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = zone })
}

// goldenRecords gives the pages of Phase 2 something to show.
func goldenRecords(t *testing.T, st *store.Store) {
	t.Helper()
	add := func(kind, id string, props map[string]any) {
		if _, err := st.Upsert(context.Background(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("task", "task-a", map[string]any{"title": "Move the list pages", "status": "doing", "level": 1, "order": 10})
	add("task", "task-b", map[string]any{"title": "Read the 日本語 notes", "status": "todo", "level": 1, "order": 20, "starStatus": "starred"})
	add("schedule", "sched-a", map[string]any{"title": "Morning report", "everySeconds": 3600, "action": "today.sweep", "enabled": true})
	add("schedule", "sched-b", map[string]any{"title": "Clean the caches", "everySeconds": 600, "action": "connector.sync", "enabled": false})
	add("release", "v9.1.0", map[string]any{"title": "v9.1.0", "version": "v9.1.0", "summary": "Lists are views", "status": "done"})
	add("release", "v9.2.0", map[string]any{"title": "v9.2.0", "version": "v9.2.0", "summary": "Tables are views", "status": "running"})
	add("checklist", "list-a", map[string]any{"title": "Before a release", "order": 10})
	add("checklist_item", "item-a", map[string]any{"title": "Read the diff", "checklistId": "list-a", "order": 10, "state": "done"})
	add("checklist_item", "item-b", map[string]any{"title": "Hand it in", "checklistId": "list-a", "order": 20, "state": "todo"})
}

// TestGoldenRecorder records the first pages of Phase 2 twice and wants the same text. With
// BRIGHT_GOLDEN_DIR it also writes a recording of every page there.
func TestGoldenRecorder(t *testing.T) {
	steadyMachine(t)
	base := goldenBase(t, goldenRecords)
	keys := []string{"j", "k", "G", "g", "g", "enter", "esc"}
	for _, id := range []pageID{pageSchedules, pageReleases, pageNouns, pageChecklists} {
		t.Run(string(id), func(t *testing.T) {
			first := RecordPageAtSizes(t, id, keys, base)
			if again := RecordPageAtSizes(t, id, keys, base); again != first {
				t.Errorf("two recordings differ:\n%s", firstDifference(first, again))
			}
			for _, size := range goldenSizes() {
				if head := fmt.Sprintf("# %s at %dx%d\n", id, size.w, size.h); !strings.Contains(first, head) {
					t.Errorf("no recording %q", head)
				}
			}
			if !strings.Contains(first, "\nintent ") || !strings.Contains(first, "\naction ") {
				t.Errorf("no intent or no action in the recording:\n%.4000s", first)
			}
		})
	}
	dir := os.Getenv(goldenDirEnv)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pages := append(slices.Collect(maps.Keys(newPageHost(nil).pages)), pagePrototypes) // the one that the shell draws
	for _, id := range pages {
		t.Run("write "+string(id), func(t *testing.T) {
			text := RecordPageAtSizes(t, id, keys, base)
			if err := os.WriteFile(filepath.Join(dir, string(id)+".txt"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return fmt.Sprintf("line %d\n- %s\n+ %s", i+1, x[i], y[i])
		}
	}
	return fmt.Sprintf("%d and %d lines", len(x), len(y))
}
