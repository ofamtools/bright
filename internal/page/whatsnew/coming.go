package whatsnew

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/here"
)

// Coming is what an update brings: the versions, oldest first, and how many changes they have.
type Coming struct {
	Versions []string
	Changes  int
}

// After is what recs has after version from, up to version to, or up to the newest without one.
func After(recs []domain.Record, from, to string) Coming {
	var out Coming
	low, high := here.Parts(from), here.Parts(to)
	for _, rec := range recs {
		v := rec.StringProp("version")
		at := here.Parts(v)
		if slices.Compare(at[:], low[:]) <= 0 || to != "" && slices.Compare(at[:], high[:]) > 0 {
			continue
		}
		out.Changes++
		if !slices.Contains(out.Versions, v) {
			out.Versions = append(out.Versions, v)
		}
	}
	slices.SortFunc(out.Versions, func(a, b string) int {
		va, vb := here.Parts(a), here.Parts(b)
		return slices.Compare(va[:], vb[:])
	})
	return out
}

func (w window) coming(recs []domain.Record) Coming {
	if !w.known() {
		return Coming{}
	}
	return After(recs, w.version(), "")
}

func counted(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// Count is such as "3 versions, 7 changes".
func (c Coming) Count() string {
	return counted(len(c.Versions), "version") + ", " + counted(c.Changes, "change")
}

// Gives names the versions, or the first and the last when they are many: "v0.3.118, v0.3.119
// and v0.3.120: 7 changes".
func (c Coming) Gives() string {
	n := len(c.Versions)
	names := strings.Join(c.Versions, "")
	switch {
	case n > 4:
		names = fmt.Sprintf("%d versions, %s to %s", n, c.Versions[0], c.Versions[n-1])
	case n > 1:
		names = strings.Join(c.Versions[:n-1], ", ") + " and " + c.Versions[n-1]
	}
	return names + ": " + counted(c.Changes, "change")
}
