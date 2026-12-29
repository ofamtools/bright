package gittrack

import "ofam.dev/mabuchii/internal/domain"

// PatchDiff reads the changes of one file from a patch that somebody else made, such as the one
// GitHub gives for a file of a pull request: only the parts that start with @@, no head. The
// lines are counted anew.
func PatchDiff(from domain.FileSource, file domain.ChangedFile, patch string) domain.FileDiff {
	d := domain.FileDiff{Source: from, Path: file.Path, Letter: file.Letter}
	if patch == "" {
		d.Added, d.Removed = file.Added, file.Removed
		d.Note = "GitHub gives no lines for this file: it is binary, or too large"
		return d
	}
	parseDiff(&d, patch, false)
	return d
}
