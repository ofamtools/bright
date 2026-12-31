package release

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// oldRun makes a run that ended before anybody wrote releases down.
func (l *lab) oldRun(id, status string, answers map[string]any, more map[string]any) {
	l.Helper()
	var logs []any
	for _, name := range []string{"take", "merge", "number", "push"} {
		log := map[string]any{"id": name, "name": name, "status": "pending"}
		if a, ok := answers[name]; ok {
			raw, _ := json.Marshal(a)
			log["output"], log["status"] = string(raw), "passed"
		} else if status == "failed" {
			log["status"] = "failed"
			status = "failed "
		}
		logs = append(logs, log)
	}
	props := map[string]any{"status": strings.TrimSpace(status), "stepLogs": logs}
	maps.Copy(props, more)
	l.run(id, props)
}

func took(ids ...string) map[string]any {
	var branches, commits []string
	for _, id := range ids {
		branches, commits = append(branches, "fix/"+id), append(commits, "c-"+id)
	}
	return map[string]any{"answer": "taken", "entryIds": ids, "titles": ids, "branches": branches, "commits": commits}
}

// history has a version of before the queue, one with two tries, and one that the program knows.
func (l *lab) history() (known string) {
	l.Helper()
	known = buildinfo.Changelog()[0].Version
	l.tag("v0.0.1", "The first")
	l.git("checkout", "-q", "-b", "feat/old")
	l.git("commit", "-q", "--allow-empty", "-m", "old work")
	l.git("checkout", "-q", "main")
	l.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat/old'", "feat/old")
	l.tag("v0.0.2", "The second")
	commit := l.tag("v0.0.3", "The third")
	l.tag(known, "What the tag says")

	number := map[string]any{"tag": "v0.0.3"}
	l.oldRun("cut", "cancelled", nil, map[string]any{"goesOnAs": "lost"})
	l.oldRun("lost", "failed", map[string]any{"take": took("a", "b"), "merge": map[string]any{"merged": []string{"fix/a", "fix/b"}}, "number": number}, map[string]any{"goesOnFrom": "cut"})
	l.oldRun("won", "passed", map[string]any{
		"take":   took("a", "b"),
		"merge":  map[string]any{"base": "b0", "merged": []string{"fix/a"}, "clashes": []any{map[string]any{"branch": "fix/b", "with": "fix/a", "files": []string{"x.go"}}}},
		"number": number, "push": map[string]any{"tag": "v0.0.3", "commit": commit},
	}, nil)
	l.oldRun("empty", "passed", map[string]any{"take": map[string]any{"answer": "nothing", "entryIds": []string{}}}, nil)
	l.entry("a", "won", domain.EntryDone)
	l.entry("b", "", domain.EntryReady)
	l.make("change", "wrong-1", map[string]any{"title": "Wrong", "version": "v0.0.1", "setting": "no.such.setting"})
	return known
}

// written is all that the takeover makes, without the dates of the writes.
func (l *lab) written() map[string]string {
	l.Helper()
	out := map[string]string{}
	for _, kind := range []string{kindRelease, kindPart} {
		for _, rec := range l.all(kind) {
			raw, _ := json.Marshal(rec.Props)
			out[rec.ID] = rec.CreatedAt.String() + string(raw)
		}
	}
	return out
}

func TestOldReleasesAreTakenOver(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	known := l.history()
	runBefore, _ := l.st.Get(ctx, domain.Ref{Kind: "run", ID: "won"})
	if n, err := l.b.TakeOver(ctx); err != nil || n != 4 {
		t.Fatalf("%d releases, %v", n, err)
	}

	first, second, third, newest := l.version("v0.0.1"), l.version("v0.0.2"), l.version("v0.0.3"), l.version(known)
	if first.Title() != "v0.0.1: The first" || first.StringProp("news") != "" || first.StringProp("base") != "" || first.StringProp("madeBy") != "tag" || l.parts(first) != "" {
		t.Errorf("what nobody knows is not empty: %v %s", first.Props, l.parts(first))
	}
	merged, _ := l.b.partsOf(ctx, second, 1)
	if len(merged) != 1 || merged[0].StringProp("branch") != "feat/old" || merged[0].StringProp("commit") != l.git("rev-parse", "feat/old") {
		t.Errorf("the merge is not a part: %v", merged)
	}
	if third.IntProp("tries") != 2 || third.StringProp("state") != domain.ReleaseOut || third.StringProp("base") != "b0" || l.parts(third) != "a1 stopped,a2 went_out,b1 stopped,b2 left_out" {
		t.Errorf("%v %s", third.Props, l.parts(third))
	}
	entry := buildinfo.Changelog()[0]
	if newest.StringProp("summary") != buildinfo.PlainText(entry.Summary) || strings.Count(newest.StringProp("news"), "\n- ") != len(entry.Changes)-1 {
		t.Errorf("the news of the program are not on it: %v", newest.Props)
	}
	if run, _ := l.st.Get(ctx, runBefore.Ref()); run.StringProp("releaseId") != third.ID || run.UpdatedAt.Sub(runBefore.UpdatedAt) > time.Microsecond {
		t.Errorf("the old run is not linked, or moved to the top of the list")
	}
	l.noBrokenLinks()

	// What the owner changed or deleted stays so, and nothing is made twice.
	l.set(kindRelease, newest.ID, map[string]any{"title": "Mine", "news": "My own words"})
	if err := l.st.Delete(ctx, first.Ref()); err != nil {
		t.Fatal(err)
	}
	before := l.written()
	if err := l.b.oldTries(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l.b.oldVersions(ctx, false); err != nil {
		t.Fatal(err)
	}
	if after := l.written(); !maps.Equal(before, after) {
		t.Errorf("a second time changes something: %d and %d", len(before), len(after))
	}
	l.tag("v0.0.4", "By hand") // that one is new
	if err := l.b.oldVersions(ctx, false); err != nil {
		t.Fatal(err)
	}
	if rel := l.version("v0.0.4"); rel.StringProp("state") != domain.ReleaseOut || len(l.all(kindRelease)) != 4 {
		t.Errorf("%d releases", len(l.all(kindRelease)))
	}
}

// noBrokenLinks: no release, part or change links to something that is not there.
func (l *lab) noBrokenLinks() {
	l.Helper()
	for _, kind := range []string{kindRelease, kindPart, "change"} {
		for _, rec := range l.all(kind) {
			links, err := l.st.Related(l.Context(), rec.Ref(), "")
			if err != nil {
				l.Fatal(err)
			}
			for _, link := range links {
				if _, err := l.st.Get(l.Context(), link.To); link.From == rec.Ref() && err != nil {
					l.Errorf("%s has the link %s to %s, and that is not there", rec.Title(), link.Edge, link.To)
				}
			}
		}
	}
}

// TestATakeoverThatIsCutOffGoesOn ends it after each of its first writes, as a restart would.
func TestATakeoverThatIsCutOffGoesOn(t *testing.T) {
	whole := newLab(t)
	whole.history()
	if _, err := whole.b.TakeOver(t.Context()); err != nil {
		t.Fatal(err)
	}
	l := newLab(t)
	l.history()
	cuts := 0
	for after := 1; ; after += 2 {
		ctx, cut := context.WithCancel(t.Context())
		n := 0
		off := l.st.Subscribe(func(domain.Event) {
			if n++; n == after {
				cut()
			}
		})
		_, err := NewBook(l.st).TakeOver(ctx)
		off()
		cut()
		if err == nil {
			break
		}
		cuts++
	}
	if cuts < 3 {
		t.Fatalf("it was cut off only %d times, so this checks nothing", cuts)
	}
	for _, v := range []string{"v0.0.1", "v0.0.2", "v0.0.3"} {
		a, b := whole.version(v), l.version(v)
		if a.IntProp("tries") != b.IntProp("tries") || a.Title() != b.Title() || a.StringProp("state") != b.StringProp("state") || whole.parts(a) != l.parts(b) {
			t.Errorf("%s: %v %s, want %v %s", v, b.Props, l.parts(b), a.Props, whole.parts(a))
		}
	}
	if n, want := len(l.all(kindPart)), len(whole.all(kindPart)); n != want {
		t.Errorf("%d parts, want %d", n, want)
	}
}

// TestAnEmptyStoreHasTheReleasesOfTheProgram, as on another machine without the repo.
func TestAnEmptyStoreHasTheReleasesOfTheProgram(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	n, err := NewBook(st).TakeOver(t.Context())
	if err != nil || n != len(buildinfo.Changelog()) {
		t.Fatalf("%d releases of %d, %v", n, len(buildinfo.Changelog()), err)
	}
	rels, _ := st.List(t.Context(), domain.Query{Kind: kindRelease})
	i := slices.IndexFunc(rels, func(r domain.Record) bool { return strings.Contains(r.StringProp("brings"), "new noun · ") })
	if i < 0 {
		t.Fatal("no release brings a noun")
	}
	if links, _ := st.Related(t.Context(), rels[i].Ref(), bringsEdge); len(links) == 0 {
		t.Errorf("%s links to nothing that it brought", rels[i].Title())
	}
}

// TestTakeoverOfALongHistory measures it, when MABUCHII_LONG_HISTORY says how many runs there are.
func TestTakeoverOfALongHistory(t *testing.T) {
	runs, _ := strconv.Atoi(os.Getenv("MABUCHII_LONG_HISTORY"))
	if runs == 0 {
		t.Skip("set MABUCHII_LONG_HISTORY=3000 to measure it")
	}
	l, ctx := newLab(t), t.Context()
	for i := range 170 {
		l.tag(fmt.Sprintf("v0.1.%d", i), "Version")
	}
	filler := strings.Repeat("what a step said ", 120)
	for i := range runs {
		id := fmt.Sprintf("run%d", i)
		answers := map[string]any{"take": took("e" + id), "number": map[string]any{"tag": "x"}, "merge": map[string]any{"merged": []string{"fix/e" + id}, "output": filler}}
		more := map[string]any{"output": filler}
		if i%20 != 0 {
			more["pipelineId"], more["steps"], more["values"] = "other", nil, map[string]any{}
		}
		l.oldRun(id, "failed", answers, more)
	}
	for i := range 700 {
		l.make("change", fmt.Sprintf("more-%d", i), map[string]any{"title": "A change", "version": buildinfo.Changelog()[i%100].Version})
	}
	begin := time.Now()
	if err := l.b.oldTries(ctx); err != nil {
		t.Fatal(err)
	}
	tries := time.Since(begin)
	if err := l.b.oldVersions(ctx, false); err != nil {
		t.Fatal(err)
	}
	all := time.Since(begin)
	begin = time.Now()
	if err := l.b.oldTries(ctx); err != nil {
		t.Fatal(err)
	}
	if err := l.b.oldVersions(ctx, false); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d runs, %d releases, %d parts: the tries %v, all %v, the next start %v", runs, len(l.all(kindRelease)), len(l.all(kindPart)), tries, all, time.Since(begin))
}

// TestAStartAfterThePushFindsItsRelease is for a Mabuchii that ended between the push and its record. The
// tags are read before anybody looks at the run.
func TestAStartAfterThePushFindsItsRelease(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.run("one", nil)
	l.entry("a", "one", domain.EntryTaken)
	l.b.Took(ctx, "basket", "one", []string{"a"})
	l.git("commit", "-q", "--allow-empty", "-m", "the beginning")
	l.git("checkout", "-q", "-b", "fix/a")
	l.git("commit", "-q", "--allow-empty", "-m", "work")
	l.git("checkout", "-q", "main")
	l.git("merge", "-q", "--no-ff", "-m", "Merge branch 'fix/a'", "fix/a")
	commit := l.tag("v1.0.1", "One thing")
	l.b.Pushing(ctx, "one", "v1.0.1", commit)
	l.set("queue_entry", "a", map[string]any{"sendingAt": "2026-12-27T12:00:00Z"})

	if err := l.b.oldVersions(ctx, false); err != nil {
		t.Fatal(err)
	}
	rel := l.one()
	if rel.StringProp("state") != domain.ReleaseOut || l.parts(rel) != "a1 went_out" || len(l.all(kindRelease)) != 1 {
		t.Errorf("%d releases, %v, %s", len(l.all(kindRelease)), rel.Props, l.parts(rel))
	}
	if n := len(l.all(kindPart)); n != 1 {
		t.Errorf("%d parts, want 1", n)
	}
	l.noBrokenLinks()
}

// TestAnOldTryFindsTheReleaseOfItsTag, whoever made that: from the tag, or from the program.
func TestAnOldTryFindsTheReleaseOfItsTag(t *testing.T) {
	for _, from := range []string{"tag", "program"} {
		t.Run(from, func(t *testing.T) {
			l, ctx := newLab(t), t.Context()
			l.git("commit", "-q", "--allow-empty", "-m", "the beginning")
			l.git("checkout", "-q", "-b", "fix/a")
			l.git("commit", "-q", "--allow-empty", "-m", "work")
			tip := l.git("rev-parse", "HEAD")
			l.git("checkout", "-q", "main")
			l.git("merge", "-q", "--no-ff", "-m", "Merge branch 'fix/a'", "fix/a")
			commit := l.tag("v0.0.3", "The third")
			if from == "tag" {
				if err := l.b.oldVersions(ctx, false); err != nil {
					t.Fatal(err)
				}
			} else {
				l.make(kindRelease, "copied", map[string]any{"title": "v0.0.3", "version": "v0.0.3", "state": domain.ReleaseOut, "madeBy": "copy"})
			}
			take := took("a")
			take["commits"] = []string{tip}
			l.oldRun("won", "passed", map[string]any{
				"take": take, "merge": map[string]any{"base": "b0", "merged": []string{"fix/a"}},
				"number": map[string]any{"tag": "v0.0.3"}, "push": map[string]any{"tag": "v0.0.3", "commit": commit},
			}, nil)
			l.entry("a", "won", domain.EntryDone)
			for range 2 {
				if _, err := l.b.TakeOver(ctx); err != nil {
					t.Fatal(err)
				}
			}
			rel := l.version("v0.0.3")
			if n := len(l.all(kindRelease)); n != 1 || rel.StringProp("repoId") != "shop" || rel.StringProp("commit") != commit || rel.IntProp("tries") != 1 {
				t.Errorf("%d releases, %v", n, rel.Props)
			}
			if n := len(l.all(kindPart)); n != 1 || l.parts(rel) != "a1 went_out" {
				t.Errorf("%d parts, %s", n, l.parts(rel))
			}
			if run, _ := l.st.Get(ctx, domain.Ref{Kind: "run", ID: "won"}); run.StringProp("releaseId") != rel.ID {
				t.Error("the run is not linked to it")
			}
			l.noBrokenLinks()
		})
	}
}

// A part says what it is for over the links of its other records: those there already get it once, and
// names say nothing.
func TestPartsGetTheLinksTheyMiss(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	l.make("task", "wish", map[string]any{"title": "A wish"})
	l.make("lane", "above", map[string]any{"title": "Above", "taskId": "wish"})
	l.make("lane", "below", map[string]any{"title": "Below", "parentId": "above", "worktreeId": "tree"})
	l.make("worktree", "tree", map[string]any{"title": "fix/x", "branch": "fix/x", "path": "/x"})
	l.make("pane", "agent", map[string]any{"title": "Agent", "laneId": "below"})
	l.make(kindRelease, "rel", map[string]any{"title": "v1", "version": "v1", "state": domain.ReleaseOut})
	l.make(kindPart, "old", map[string]any{"title": "fix/x", "releaseId": "rel", "worktreeId": "tree", "branch": "fix/x"})
	l.make(kindPart, "reused", map[string]any{"title": "fix/other", "releaseId": "rel", "worktreeId": "tree", "branch": "fix/other"})
	l.make(kindPart, "only-pane", map[string]any{"title": "Below", "releaseId": "rel", "paneId": "agent"})
	for range 2 {
		if err := l.b.linkParts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	added, err := l.b.AddPart(ctx, "rel", "", "fix/y", "", 1, map[string]string{"paneId": "agent"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range l.all(kindPart) {
		id := p.ID
		if id == added.ID {
			id = "added"
		}
		got[id] = p.StringProp("laneId") + " " + p.StringProp("taskId")
	}
	want := map[string]string{"old": "below wish", "reused": " ", "only-pane": " ", "added": "below wish"}
	if !maps.Equal(got, want) {
		t.Errorf("links %v, want %v", got, want)
	}
	changes, _ := l.st.RecordHistory(ctx, domain.Ref{Kind: kindPart, ID: "old"}, 0)
	if len(changes) != 2 {
		t.Errorf("%d writes, want the making and one for the links", len(changes))
	}
}
