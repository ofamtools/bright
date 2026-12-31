package filelist

import "ofam.dev/mabuchii/internal/page/list"

// Keep is the place of the cursor for the next run of Mabuchii.
func (l *List) Keep(rows []Row) list.Kept {
	return l.cursor.Keep(len(rows), func(i int) string { return rows[i].name() })
}

// GoBack goes to a kept place.
func (l *List) GoBack(to list.Kept, rows []Row) {
	l.cursor.Return(to, len(rows), func(i int) string { return rows[i].name() })
	l.on = to.ID
}
