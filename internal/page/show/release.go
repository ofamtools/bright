package show

import (
	"bright/internal/domain"
	"bright/internal/page"
)

// outIn is in which release the work for a record went out, where the shell knows it.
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
