package data

import "ofam.dev/mabuchii/internal/domain"

// Outline puts records that belong to each other in tree order, with the lines to draw
// before each title. It is false when none belongs to another one in the list.
func Outline(sc domain.NounSchema, recs []domain.Record) (order []domain.Record, prefixes []string, ok bool) {
	for _, row := range buildTreeRows(recs, parentPropOf(sc, recs), nil) {
		order, prefixes = append(order, row.record()), append(prefixes, row.branch())
		ok = ok || row.level() > 0
	}
	return order, prefixes, ok
}
