package gitwork

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFindBreakingInvertedBisectAndReusableWorktree(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	// Check script fails when `bad` exists, or when (`p1` and `p2`) both exist, and also leaves an
	// untracked file behind on every run to verify git clean resets the single scratch worktree.
	check := strings.Join([]string{
		`echo "$MERGED_FOLDER" >> "$MERGED_FOLDER/../seen-folders"`,
		`test ! -e dirty-from-prev || { echo "dirty scratch worktree"; exit 2; }`,
		`echo junk > dirty-from-prev`,
		`! test -e bad && ! { test -e p1 && test -e p2; }`,
	}, "\n") + "\n"
	l.commit(l.repo, "check.sh", check)
	l.git(l.repo, "push", "-q", "origin", "main")

	var eight []string
	for i := range 8 {
		name := fmt.Sprintf("b%d", i)
		file := name
		if i == 5 {
			file = "bad"
		}
		l.branch(name, file, "x\n")
		eight = append(eight, name)
	}
	l.branch("p1", "p1", "x\n")
	l.branch("p2", "p2", "x\n")
	r := In(l.repo, "")
	r.AskFirst(anyStart)

	// 1. O(1) flake detection across 7 good branches (no onTop): exactly 1 try.
	goodSeven := []string{"b0", "b1", "b2", "b3", "b4", "b6", "b7"}
	got, err := r.FindBreaking(ctx, "", goodSeven, "", `sh "$BASE_FOLDER/check.sh"`, 0)
	if err != nil || len(got.Breaking) != 0 || len(got.Tries) != 1 || !got.Tries[0].OK {
		t.Fatalf("flake without onTop: got=%+v err=%v", got, err)
	}

	// 2. O(1) flake detection and O(1) onTop detection with an onTop commit.
	set, err := r.MergeSet(ctx, "", goodSeven, filepath.Join(t.TempDir(), "merged"), Claim{})
	l.must(err)
	goodTop := l.commit(set.Folder, "news", "ok\n")
	badTop := l.commit(set.Folder, "bad", "oops\n")

	got, err = r.FindBreaking(ctx, "", goodSeven, goodTop, `sh "$BASE_FOLDER/check.sh"`, 0)
	if err != nil || len(got.Breaking) != 0 || got.OnTop != "" || len(got.Tries) != 1 {
		t.Fatalf("flake with good onTop: got=%+v err=%v", got, err)
	}
	got, err = r.FindBreaking(ctx, "", goodSeven, badTop, `sh "$BASE_FOLDER/check.sh"`, 0)
	if err != nil || len(got.Breaking) != 0 || got.OnTop != "bad" || len(got.Tries) != 2 {
		t.Fatalf("bad onTop: got=%+v err=%v", got, err)
	}

	// 3. O(log N) bisect over 8 branches with b5 broken, reusing one scratch worktree and cleaning it between tries.
	folderLog := filepath.Join(t.TempDir(), "folders.log")
	cmd := fmt.Sprintf(`echo "$MERGED_FOLDER" >> %q && sh "$BASE_FOLDER/check.sh"`, folderLog)
	got, err = r.FindBreaking(ctx, "", eight, "", cmd, 0)
	if err != nil || !slices.Equal(got.Breaking, []string{"b5"}) {
		t.Fatalf("bisect 8 branches: got=%+v err=%v", got, err)
	}
	// Expected tries: all(1), base(2), [0..3](3), [4..7](4), [4..5](5), [4](6), [5](7) -> 7 tries (<= 2+2*log2(8)).
	if len(got.Tries) > 8 {
		t.Errorf("bisect took %d tries, want <= 8: %+v", len(got.Tries), got.Tries)
	}
	rawFolders, err := os.ReadFile(folderLog)
	l.must(err)
	uniqueNonBase := map[string]bool{}
	for _, f := range strings.Fields(string(rawFolders)) {
		if filepath.Base(f) != "base" {
			uniqueNonBase[f] = true
		}
	}
	if len(uniqueNonBase) != 1 {
		t.Errorf("expected exactly 1 reusable scratch worktree across all non-base tries, got %d: %v", len(uniqueNonBase), uniqueNonBase)
	}

	// 4. Pair interaction across 6 branches where p1+p2 fails while both halves pass alone.
	pairSet := []string{"b0", "p1", "b1", "b2", "p2", "b3"}
	got, err = r.FindBreaking(ctx, "", pairSet, "", `sh "$BASE_FOLDER/check.sh"`, 0)
	if err != nil || !slices.Equal(got.Breaking, []string{"p2"}) {
		t.Fatalf("pair interaction: got=%+v err=%v", got, err)
	}
	if list := l.git(l.repo, "worktree", "list"); strings.Contains(list, "bright-try-") {
		t.Errorf("scratch worktrees left behind:\n%s", list)
	}
}
