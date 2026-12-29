package show

import (
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/view"
)

// dirtyIn is what is dirty in the worktrees of a record, where the shell knows it.
func dirtyIn(s page.Snapshot, ref domain.Ref) page.Dirty {
	if src, ok := s.(page.DirtyFiles); ok {
		return src.Dirty(ref)
	}
	return page.Dirty{}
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

func outIn(s page.Snapshot, ref domain.Ref) page.OutIn {
	if src, ok := s.(page.Releases); ok {
		return src.OutIn(ref)
	}
	return page.OutIn{}
}

func outInShort(s page.Snapshot, ref domain.Ref) string {
	if src, ok := s.(page.Releases); ok {
		return src.OutInShort(ref)
	}
	return ""
}
