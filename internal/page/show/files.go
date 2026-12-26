package show

import (
	"path/filepath"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/view"
)

// unsavedIn is what is not saved in the worktrees of a record, where the shell knows it.
func unsavedIn(s page.Snapshot, ref domain.Ref) page.Unsaved {
	if src, ok := s.(page.UnsavedFiles); ok {
		return src.Unsaved(ref)
	}
	return page.Unsaved{}
}

// filesOf are the full paths of the changed files on the page.
func filesOf(b view.Bound) []string {
	var out []string
	for _, spot := range b.Spots() {
		if file, from, ok := spot.File(); ok {
			out = append(out, filepath.Join(from.Dir, file.Path))
		}
	}
	return out
}

// onFile does something with the changed file on a spot, as every list of files does it.
func onFile(b view.Bound, at int, command string) []page.Effect {
	if at >= b.Len() {
		return nil
	}
	file, from, ok := b.Spots()[at].File()
	if !ok {
		return nil
	}
	return filelist.Act(command, from, file, filesOf(b))
}
