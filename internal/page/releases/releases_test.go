package releases

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

var now = time.Date(2026, 12, 26, 15, 0, 0, 0, time.Local)

// store is the little of a snapshot that the page reads.
type store struct {
	page.Snapshot
	recs   map[string][]domain.Record
	search string
}

func (d *store) Now() time.Time         { return now }
func (d *store) Epoch() int64           { return 1 }
func (d *store) Version() int64         { return 1 }
func (d *store) Search() string         { return d.search }
func (d *store) Flag(string, bool) bool { return true }
func (d *store) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (d *store) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(d.recs[kind])
}
func (d *store) Run(domain.Record) page.RunInfo {
	return page.RunInfo{Results: []page.StepResult{
		{ID: "a", Name: "1. Take what is ready", Status: "passed"},
		{ID: "b", Name: "2. The full test", Status: "running", DurationMs: 120_000, Started: now.Add(-2 * time.Minute)},
		{ID: "c", Name: "3. Push it", Status: "pending"},
	}}
}

func (d *store) add(kind, id string, old time.Duration, props map[string]any) {
	d.recs[kind] = append(d.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: now.Add(-old), UpdatedAt: now.Add(-old)})
}

func (d *store) release(id, repo, state string, old time.Duration, summary string) {
	d.add("release", id, old, map[string]any{"version": id, "summary": summary, "state": state, "tries": 2, "repoId": repo, "madeBy": "queue", "runId": "run-" + id, "releasedAt": now.Add(-old).Format(time.RFC3339)})
	d.add("run", "run-"+id, old, map[string]any{"status": "running", "releaseId": id})
}

func newStore() *store {
	d := &store{recs: map[string][]domain.Record{}}
	d.add("repo", "one", time.Hour, map[string]any{"title": "first-repo"})
	d.add("repo", "two", time.Hour, map[string]any{"title": "second-repo"})
	d.add("queue", "q", time.Hour, map[string]any{"repoId": "one"})
	d.add("queue_entry", "waits", time.Hour, map[string]any{"title": "Red buttons", "queueId": "q", "state": "waits_for_you", "reason": "it changes a locked file"})
	d.add("queue_entry", "late", time.Hour, map[string]any{"title": "Big wave", "queueId": "q", "state": "taken", "releaseId": "v1.3.0"})
	d.release("v1.3.0", "one", "at_work", time.Minute, "Waves")
	d.release("v1.2.0", "one", "out", 2*time.Hour, "Night comes")
	d.release("v1.1.0", "one", "out", 50*time.Hour, "Long ago")
	d.release("v7.0.0", "two", "out", 3*time.Hour, "Elsewhere")
	d.add("release_part", "p1", 2*time.Hour, map[string]any{"title": "Night mode", "releaseId": "v1.2.0", "try": 2, "outcome": "went_out"})
	d.add("release_part", "p2", 3*time.Hour, map[string]any{"title": "Big wave", "releaseId": "v1.2.0", "entryId": "late", "try": 1, "outcome": "went_back", "reason": "TestAge failed"})
	d.add("release_part", "p3", time.Minute, map[string]any{"title": "Big wave", "releaseId": "v1.3.0", "entryId": "late", "try": 1, "outcome": "taken"})
	return d
}

func open(d *store) (*Page, func(page.Intent) []page.Effect, func() string) {
	p := Spec().New().(*Page)
	do := func(in page.Intent) []page.Effect { return p.Do(in, d) }
	do(page.Settle{W: 140, H: 40})
	return p, do, func() string {
		scr := render.NewScreen(140, 40)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 40}, Palette: render.DefaultPalette(), Live: true}, d)
		var out strings.Builder
		for y := range 40 {
			for x := range 140 {
				if cell := scr.CellAt(x, y); cell.Rune != 0 {
					out.WriteRune(cell.Rune)
				} else {
					out.WriteByte(' ')
				}
			}
			out.WriteString("\n")
		}
		return out.String()
	}
}

// inOrder fails for the first text that does not come after the ones before it.
func inOrder(t *testing.T, screen string, texts ...string) {
	t.Helper()
	at := 0
	for _, text := range texts {
		i := strings.Index(screen[at:], text)
		if i < 0 {
			t.Fatalf("no %q in its place:\n%s", text, screen)
		}
		at += i + len(text)
	}
}

func TestReleasesAreSortedByHowFarTheyAre(t *testing.T) {
	_, do, screen := open(newStore())
	inOrder(t, screen(), "AT WORK", "v1.3.0", "Waves", "1 of 3 · The full test: 2 minutes",
		"NOT OUT YET", "Red buttons", "it changes a locked file", "waits for you",
		"OUT TODAY", "v1.2.0", "Night comes", "Big wave", "1st try", "TestAge failed", "goes into v1.3.0", "EARLIER", "1 release")
	if got := screen(); strings.Contains(got, "Long ago") || strings.Contains(got, "Elsewhere") || strings.Contains(got, "Night mode") {
		t.Errorf("an old release, one of another repo, or what went along is shown at once:\n%s", got)
	}

	do(page.Command{Name: "fold"})
	do(page.Select{Index: 99})
	do(page.Command{Name: "fold"})
	inOrder(t, screen(), "EARLIER", "v1.1.0", "Long ago")
}

func TestAReleaseOpens(t *testing.T) {
	d := newStore()
	_, do, screen := open(d)
	do(page.Show{Record: d.recs["release"][1]})
	do(page.Command{Name: "fold"})
	inOrder(t, screen(), "v1.2.0", "Night mode", "went out", "Big wave")
	out := do(page.Command{Name: "open"})
	if len(out) != 1 || out[0].(page.Open).Ref != d.recs["release"][1].Ref() {
		t.Errorf("enter gives %v", out)
	}
}

func TestOtherReposAndOldReleasesAreFound(t *testing.T) {
	d := newStore()
	_, do, screen := open(d)
	if out := do(page.Command{Name: "repo"}); len(out) != 1 || len(out[0].(page.Pick).Choices) != 2 {
		t.Fatalf("f gives %v", out)
	}
	do(page.Command{Name: "show repo", Arg: "two"})
	if got := screen(); !strings.Contains(got, "Elsewhere") || strings.Contains(got, "Night comes") {
		t.Errorf("not the other repo:\n%s", got)
	}
	do(page.Command{Name: "show repo", Arg: "one"})
	d.search = "long ago"
	do(page.Settle{W: 140, H: 40})
	if got := screen(); !strings.Contains(got, "v1.1.0") || strings.Contains(got, "Night comes") {
		t.Errorf("the search does not look through old releases:\n%s", got)
	}
}

func TestARepoWithoutReleasesIsLeft(t *testing.T) {
	d := newStore()
	p, _, _ := open(d)
	p.Resume([]byte(`{"repo":"gone"}`), d)
	if p.repo != "one" {
		t.Errorf("on the repo %q, want the one with the newest release", p.repo)
	}
}
