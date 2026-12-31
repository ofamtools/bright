package store

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// What a window leaves out at first. Each has a setting, and counts while that is not there. A
// change counts when everything is read the next time, which is at the next start at the latest.
const (
	WindowLazyKindsSetting    = "store.window_lazy_kinds"
	WindowLoadArchivedSetting = "store.window_load_archived"
	WindowLazyMinSetting      = "store.window_lazy_min_records"

	defaultWindowLazyKinds    = "document,code_file,answer,step_signal,change,comment,summary_report,stage_log,topic,topic_sort,provider_usage,message,trusted_folder"
	defaultWindowLoadArchived = false
	defaultWindowLazyMin      = 200
)

// activeSQL is notArchivedSQL that also bears a record whose properties are broken.
const activeSQL = `(CASE WHEN json_valid(props_json) THEN ` + notArchivedSQL + ` ELSE 1 END)`

// windowRule is what these settings say.
type windowRule struct {
	lazy     map[string]bool
	archived bool // archived records are read at once too
	least    int  // of fewer records none is left out
}

func (t tables) windowRule(ctx context.Context) windowRule {
	kinds, archived, least := defaultWindowLazyKinds, defaultWindowLoadArchived, defaultWindowLazyMin
	setting := func(id string) (domain.Record, bool) {
		rec, err := t.get(ctx, domain.Ref{Kind: "setting", ID: id})
		return rec, err == nil && rec.Props["value"] != nil
	}
	if rec, ok := setting(WindowLazyKindsSetting); ok {
		kinds = rec.StringProp("value")
	}
	if rec, ok := setting(WindowLoadArchivedSetting); ok {
		archived = rec.BoolProp("value")
	}
	if rec, ok := setting(WindowLazyMinSetting); ok {
		least = max(rec.IntProp("value"), 0)
	}
	return newWindowRule(kinds, archived, least)
}

func newWindowRule(kinds string, archived bool, least int) windowRule {
	rule := windowRule{lazy: map[string]bool{}, archived: archived, least: least}
	for kind := range strings.SplitSeq(kinds, ",") {
		if kind = strings.TrimSpace(kind); kind != "" && !readsItself(kind) {
			rule.lazy[kind] = true
		}
	}
	return rule
}

// readsItself is true for what a snapshot needs to answer at all: the nouns say how a record is
// called, and Snapshot.Setting has every setting.
func readsItself(kind string) bool { return kind == "noun" || kind == "setting" }

func (r windowRule) takesAll() bool { return r.archived && len(r.lazy) == 0 }

// leaves says whether the active and the archived records of a noun are left out. there is how many
// it has, and kept how many of them a window has read already.
func (r windowRule) leaves(kind string, there, kept coldCount, keep wants) (active, archived bool) {
	wanted, wantedArchived := keep.kind(kind)
	active = r.lazy[kind] && !wanted && there.sum(true) > r.least && kept.sum(false) <= mostTouched
	archived = active || !readsItself(kind) && !r.archived && !wantedArchived &&
		there.sum(true)-there.sum(false) > r.least && kept.sum(true)-kept.sum(false) <= mostTouched
	return active, archived
}

// wants is what has to be read also when everything is read anew, because somebody asked for it.
type wants struct {
	kinds map[string]bool // with the value true, the archived records too
	refs  map[domain.Ref]bool
	had   func(domain.Ref) bool // what the snapshot before has; may be nil
}

func (w wants) and(asked []demand) wants {
	if w.kinds == nil {
		w.kinds, w.refs = map[string]bool{}, map[domain.Ref]bool{}
	}
	for _, d := range asked {
		if ref := d.on(); d.wholeNoun() {
			w.kinds[ref.Kind] = w.kinds[ref.Kind] || d.withArchived()
		} else {
			w.refs[ref] = true
		}
	}
	return w
}

func (w wants) after(last *Snapshot) wants {
	w.had = last.holds
	return w
}

func (w wants) kind(kind string) (active, archived bool) {
	archived, active = w.kinds[kind]
	return active, archived
}

func (w wants) asked(ref domain.Ref) bool { return w.refs[ref] }
func (w wants) has(ref domain.Ref) bool   { return w.asked(ref) || w.hadBefore(ref) }
func (w wants) hadBefore(ref domain.Ref) bool {
	return w.had != nil && w.had(ref)
}

// leftOut is what one reading of everything leaves out.
type leftOut struct {
	kinds    []string     // nothing of these nouns is read
	archived []string     // of these, only what is not archived
	rows     []domain.Ref // but these records are
	links    []domain.Ref // and all relations of these
	names    []coldRow    // the records that are not read
	linked   []domain.Ref // the records some of whose relations are not read
}

func (l leftOut) index() coldRecords          { return newColdRecords(l.names, l.linked) }
func (l leftOut) singleRows() []domain.Ref    { return l.rows }
func (l leftOut) singleLinked() []domain.Ref  { return l.links }
func (l leftOut) relations() (string, []any)  { return coldLinks(" WHERE NOT ", l.kinds) }
func (l leftOut) coldLinked() (string, []any) { return coldLinks(" WHERE ", l.kinds) }

func (l leftOut) where() (which string, args []any) {
	which = `1`
	if len(l.kinds) > 0 {
		which, args = which+` AND kind NOT IN `+places(l.kinds), addNames(args, l.kinds)
	}
	if len(l.archived) > 0 {
		which, args = which+` AND (kind NOT IN `+places(l.archived)+` OR `+activeSQL+`)`, addNames(args, l.archived)
	}
	return which, args
}

// coldLinks is the condition for relations with an end in one of the nouns. Without nouns there is
// nothing to say.
func coldLinks(before string, kinds []string) (string, []any) {
	if len(kinds) == 0 {
		return "", nil
	}
	in := places(kinds)
	return before + `(from_kind IN ` + in + ` OR to_kind IN ` + in + `)`, addNames(addNames(nil, kinds), kinds)
}

func places(names []string) string {
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
}

func addNames(args []any, names []string) []any {
	for _, name := range names {
		args = append(args, name)
	}
	return args
}

// leftOut looks at the names of all records and says which are not read now.
func (t tables) leftOut(ctx context.Context, keep wants) (leftOut, error) {
	rule := t.windowRule(ctx)
	if rule.takesAll() {
		return leftOut{}, nil
	}
	names, err := t.names(ctx)
	if err != nil {
		return leftOut{}, err
	}
	out := newLeftOut(rule, names, keep)
	where, args := out.coldLinked()
	if where == "" { // every relation is read
		return out, nil
	}
	linked, err := t.linkedRefs(ctx, where, args)
	if err != nil {
		return leftOut{}, err
	}
	return out.withLinked(linked, keep), nil
}

func newLeftOut(rule windowRule, names []coldRow, keep wants) (out leftOut) {
	there, kept := map[string]coldCount{}, map[string]coldCount{}
	for _, row := range names {
		ref := row.ref()
		there[ref.Kind] = there[ref.Kind].and(row.isArchived(), 1)
		if keep.hadBefore(ref) {
			kept[ref.Kind] = kept[ref.Kind].and(row.isArchived(), 1)
		}
	}
	noActive, noArchived := map[string]bool{}, map[string]bool{}
	for kind, count := range there {
		noActive[kind], noArchived[kind] = rule.leaves(kind, count, kept[kind], keep)
		if noActive[kind] {
			out.kinds = append(out.kinds, kind)
		} else if noArchived[kind] {
			out.archived = append(out.archived, kind)
		}
	}
	for _, row := range names {
		ref := row.ref()
		if !noActive[ref.Kind] && !(row.isArchived() && noArchived[ref.Kind]) {
			continue
		}
		if keep.has(ref) {
			out.rows = append(out.rows, ref)
		} else {
			out.names = append(out.names, row)
		}
	}
	return out
}

// withLinked takes the records that have relations with a noun that is left out. Those that a
// window has asked for, or has read, get theirs all the same.
func (l leftOut) withLinked(linked []domain.Ref, keep wants) leftOut {
	single := map[domain.Ref]bool{}
	for _, ref := range l.rows {
		single[ref] = true
	}
	for _, ref := range linked {
		if single[ref] || keep.asked(ref) {
			l.links = append(l.links, ref)
		} else {
			l.linked = append(l.linked, ref)
		}
	}
	return l
}

// names reads which records there are, and which of them are archived.
func (t tables) names(ctx context.Context) (out []coldRow, err error) {
	rows, err := t.QueryContext(ctx, `SELECT kind, id, `+activeSQL+` FROM records`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref domain.Ref
		var active bool
		if err := rows.Scan(&ref.Kind, &ref.ID, &active); err != nil {
			return nil, err
		}
		out = append(out, coldRow{of: ref, archived: !active})
	}
	return out, rows.Err()
}

// linkedRefs are the records at both ends of some relations.
func (t tables) linkedRefs(ctx context.Context, where string, args []any) (out []domain.Ref, err error) {
	rows, err := t.QueryContext(ctx, `SELECT from_kind, from_id FROM relations`+where+` UNION SELECT to_kind, to_id FROM relations`+where, slices.Concat(args, args)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref domain.Ref
		if err := rows.Scan(&ref.Kind, &ref.ID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

const (
	oneRecord = `kind=? AND id=?`
	itsLinks  = ` WHERE from_kind=? AND from_id=? OR to_kind=? AND to_id=?`
)

// readAll reads everything that a window does not leave out.
func (t tables) readAll(ctx context.Context, now int64, keep wants) (reading, error) {
	left, err := t.leftOut(ctx, keep)
	if err != nil {
		return reading{nothing: true}, err
	}
	all := reading{epoch: now, cold: left.index()}
	var bad error // one record that can not be read does not take the others away
	take := func(row storedRow, err error) error {
		if err != nil {
			bad = cmp.Or(bad, err)
			return nil
		}
		all.addRow(row)
		return nil
	}
	which, args := left.where()
	err = t.eachRecord(ctx, which, args, take)
	for _, ref := range left.singleRows() {
		if err == nil {
			err = t.eachRecord(ctx, oneRecord, []any{ref.Kind, ref.ID}, take)
		}
	}
	if err = cmp.Or(err, bad); err != nil {
		return all, err
	}
	where, args := left.relations()
	err = t.eachLink(ctx, where, args, all.addLink)
	for _, ref := range left.singleLinked() {
		if err == nil {
			err = t.eachLink(ctx, itsLinks, []any{ref.Kind, ref.ID, ref.Kind, ref.ID}, all.addLink)
		}
	}
	if err != nil {
		all.dropLinks()
		return all, err
	}
	if len(left.singleLinked()) > 0 {
		all.sortLinks()
	}
	return all, nil
}

// readDemands reads what somebody asked a snapshot for. A record that can not be read stays cold.
func (s *Store) readDemands(ctx context.Context, asked []demand) (*warmed, error) {
	var epoch int64
	db, done, err := s.beginReadAt(ctx, func(at int64) { epoch = at })
	if err != nil {
		return nil, err
	}
	defer done()
	out := newWarmed(asked, epoch)
	for _, d := range asked {
		if err := db.readDemand(ctx, d, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (t tables) readDemand(ctx context.Context, d demand, into *warmed) error {
	ref := d.on()
	which, where, args := oneRecord, itsLinks, []any{ref.Kind, ref.ID}
	if d.wholeNoun() {
		which, where, args = `kind=?`, ` WHERE from_kind=? OR to_kind=?`, []any{ref.Kind}
		if !d.withArchived() {
			which += ` AND ` + activeSQL
		}
	} else {
		into.knows(ref)
	}
	err := t.eachRecord(ctx, which, args, func(row storedRow, err error) error {
		if err == nil {
			into.addRow(row)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return t.eachLink(ctx, where, slices.Concat(args, args), into.addLink)
}
