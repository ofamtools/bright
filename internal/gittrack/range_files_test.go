package gittrack

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestFilesOfARange(t *testing.T) {
	l := newLab(t)
	long := strings.Repeat("the same line\n", 30)
	l.commit(l.repo, "old name", long)
	l.commit(l.repo, "gone", "x")
	wt := l.worktree("feat")
	l.git(wt, "mv", "old name", "new\tname")
	l.git(wt, "rm", "-q", "gone")
	l.commit(wt, "new", "1\n2")
	l.commit(l.repo, "only in main", "x") // after they parted: not in the range
	if err := os.WriteFile(filepath.Join(wt, "loose"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	text := func(list domain.FileList) string {
		var out []string
		for _, f := range list.Files {
			out = append(out, strings.TrimSpace(fmt.Sprintf("%s %q %s %s", f.Letter, f.Path, domain.LinesText(f.Added, f.Removed), f.OldPath)))
		}
		return strings.Join(out, "\n")
	}
	saved := "D \"gone\" −1\nA \"new\" +2\nR \"new\\tname\"  old name"
	for source, want := range map[string]string{
		"compare:main..feat":     saved,
		"commit:feat":            saved,
		"compare:feat..main":     `A "only in main" +1`,
		"compare:main.." + wt:    saved + "\n?? \"loose\" +3",
		"commit:main~3":          `A "readme" +1`, // the first commit has no parent
		"compare:..main~3":       `A "readme" +1`,
		"compare:main~1..main~1": "",
		"compare:main..feat~1":   "",
	} {
		from, err := domain.ParseFileSource(source)
		if err != nil {
			t.Fatal(err)
		}
		from.Dir = l.repo
		list, err := ListFiles(t.Context(), from)
		if got := text(list); err != nil || got != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", source, err, got, want)
		}
	}
	if _, err := ListFiles(t.Context(), domain.FileSource{Kind: domain.FilesCompare, ID: "main", To: "--output=x", Dir: l.repo}); err == nil {
		t.Error("a name that is an option for git gives no error")
	}
	diff := func(to, path string) domain.FileDiff {
		t.Helper()
		d, err := DiffFile(t.Context(), domain.FileSource{Kind: domain.FilesCompare, ID: "main", To: to, Dir: l.repo}, path)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := diff("feat", "new"); d.Added != 2 || d.Letter != domain.LetterAdded || len(d.Parts) != 1 {
		t.Errorf("diff of a new file: %+v", d)
	}
	if d := diff("feat", "new\tname"); d.Note != "Only its name changed. It was old name" || d.Added+d.Removed != 0 {
		t.Errorf("diff of a renamed file: %+v", d)
	}
	if d := diff(wt, "loose"); d.Added != 3 || d.Letter != domain.LetterNew {
		t.Errorf("diff of a file that is not saved: %+v", d)
	}
}

func TestDiffAllNamesEachFile(t *testing.T) {
	l := newLab(t)
	l.commit(l.repo, "gone", "x")
	wt := l.worktree("feat")
	l.git(wt, "rm", "-q", "gone")
	l.commit(wt, "zwei ä.txt", "1\n2")
	from, err := domain.ParseFileSource("compare:main..feat")
	if err != nil {
		t.Fatal(err)
	}
	from.Dir = l.repo
	all, err := DiffAll(t.Context(), from)
	if err != nil || len(all.Parts) != 2 || all.Added != 2 || all.Removed != 1 {
		t.Fatalf("%+v, %v", all, err)
	}
	for i, name := range []string{"gone", "zwei ä.txt"} {
		if !strings.HasPrefix(all.Parts[i].Title, name) {
			t.Errorf("part %d is %q, want the name %q", i, all.Parts[i].Title, name)
		}
	}
	from.Dir, from.To = l.repo, "main"
	if none, err := DiffAll(t.Context(), from); err != nil || none.Note == "" {
		t.Errorf("no difference is said: %+v, %v", none, err)
	}
}
