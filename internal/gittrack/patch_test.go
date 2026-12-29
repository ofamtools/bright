package gittrack

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// GitHub's patch of a file has no head, only the parts.
func TestAPatchWithoutHeadIsRead(t *testing.T) {
	file := domain.ChangedFile{Path: "tax/lookup.go", Letter: domain.LetterModified, Added: 2, Removed: 1}
	d := PatchDiff(domain.FileSource{Kind: domain.FilesPull, ID: "x"}, file, "@@ -10,3 +10,4 @@ func Lookup() {\n \ta := 1\n-\tb := 2\n+\tb := 3\n+\tc := 4\n@@ -40,2 +41,2 @@\n-old\n+new\n")
	if len(d.Parts) != 2 || d.Added != 3 || d.Removed != 2 || d.Parts[0].Title != "line 10, in func Lookup() {" {
		t.Fatalf("parts %d, +%d −%d, %q", len(d.Parts), d.Added, d.Removed, d.Parts[0].Title)
	}
	if l := d.Parts[0].Lines[2]; l.Kind != "+" || l.New != 11 || l.Old != 0 {
		t.Fatalf("the line numbers go on from the head of the part: %+v", l)
	}
	if none := PatchDiff(domain.FileSource{}, file, ""); none.Note == "" || none.Added != 2 {
		t.Fatalf("a file without lines says why: %+v", none)
	}
}
