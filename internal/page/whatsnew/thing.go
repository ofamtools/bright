package whatsnew

import (
	"cmp"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Thing is a key, setting, action, page or noun that a release added, changed or removed. Other pages
// draw and change it with a Shelf.
type Thing struct{ row releaseRow }

func thingOf(row releaseRow) Thing { return Thing{row} }

// Things are all that a release added, changed or removed.
func Things(s page.Snapshot, rel domain.Release) []Thing {
	var out []Thing
	for _, row := range thingRows(s, rel) {
		out = append(out, thingOf(row))
	}
	return out
}

func (t Thing) data() releaseRow { return t.row }

// Section is the heading that it stands under, and ID tells it from the others there.
func (t Thing) Section() string { return t.row.section }
func (t Thing) ID() string      { return idOf(t.row) }

// Name is its title, and What says whether it is new, changed or removed.
func (t Thing) Name() string { return cmp.Or(t.row.item.Now.Title, t.row.item.Now.ID) }
func (t Thing) What() string { return t.row.item.What }

// Record is the thing as it is stored here now. What is not here has none, and an action or a page of
// Mabuchii neither.
func (t Thing) Record() (domain.Record, bool) { return t.row.rec, t.row.has }

// idOf tells a row from the others of its section.
func idOf(row releaseRow) string { return cmp.Or(row.item.Now.ID, row.rec.ID) }
