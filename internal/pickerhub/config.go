// Package pickerhub is what the pickers of Mabuchii do: how each one starts, and the way from a
// noun to its records, actions, keys, pages and properties, and from a record to all that can
// be done with it. The window draws the lists and carries out what is chosen.
package pickerhub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// How a picker starts: typing in its filter, moving in normal mode, or by the number of rows.
const StartAuto, StartNormal, StartFilter = "auto", "normal", "filter"

const defaultID, dataPage, byNoun, toggleNounView, cycleStartMode, pickPicker = "picker.default", "data", "by_noun", "picker.toggle_noun_view", "picker.cycle_start_mode", "picker.pick"

func pickerRef(id string) domain.Ref { return domain.Ref{Kind: "picker", ID: id} }

// said is what a picker record says about one property; a picker may have no record.
func said(rec *domain.Record, prop string) string {
	if rec == nil {
		return ""
	}
	return rec.StringProp(prop)
}

// StartMode is the starting mode of a picker, from its own record or from the default one.
func StartMode(rec, defaultRec *domain.Record) string {
	return cmp.Or(said(rec, "startMode"), said(defaultRec, "startMode"), StartAuto)
}

// ResolveStartsInFilter says if a picker with itemCount rows starts in its filter. globalMin is
// the setting ui.picker_auto_filter_min; 0 there means always, unless a record has a number.
func ResolveStartsInFilter(rec, defaultRec *domain.Record, globalMin, itemCount int) bool {
	own, _ := strconv.Atoi(said(rec, "autoFilterMin"))
	shared, _ := strconv.Atoi(said(defaultRec, "autoFilterMin"))
	mode, least := StartMode(rec, defaultRec), cmp.Or(max(own, 0), max(shared, 0), globalMin)
	return mode == StartFilter || mode != StartNormal && (least <= 0 || itemCount >= least)
}

// Config is what the picker records say about one picker. Both records may be missing.
type Config struct{ own, fallback domain.Record }

func ConfigOf(read func(domain.Ref) (domain.Record, bool), id string) Config {
	own, _ := read(pickerRef(id))
	fallback, _ := read(pickerRef(defaultID))
	return Config{own, fallback}
}

func (c Config) StartMode() string { return StartMode(&c.own, &c.fallback) }
func (c Config) ByNoun() bool      { return c.own.StringProp("defaultView") == byNoun }

// Starts says if the picker starts in its filter. asked is what the caller wants with auto: a
// list that opens over another one can keep its normal mode.
func (c Config) Starts(asked bool, globalMin, itemCount int) bool {
	return (asked || c.StartMode() != StartAuto) && ResolveStartsInFilter(&c.own, &c.fallback, globalMin, itemCount)
}

// IDFor names a picker without a record by the part of its title that stays the same.
func IDFor(title string) string {
	title = title[:strings.IndexAny(title+":", "·(:—")]
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return "picker." + cmp.Or(strings.Join(words, "_"), "untitled")
}

// Change saves the next starting mode or view of a picker, or the mode in args. A picker that has
// no record yet gets one, with title.
func Change(ctx context.Context, st *store.Store, actionID, title string, args map[string]any) (domain.Record, string, error) {
	id, next := cmp.Or(domain.FormatValue(args["id"]), defaultID), domain.FormatValue(args["mode"])
	if actionID == toggleNounView {
		id = "picker." + cmp.Or(domain.FormatValue(args["scope"]), "palette")
	}
	rec, err := st.Get(ctx, pickerRef(id))
	props := map[string]any{}
	if errors.Is(err, store.ErrNotFound) {
		props["title"], props["pickerKind"] = cmp.Or(title, domain.HumanName(strings.TrimPrefix(id, "picker."))), "custom"
	} else if err != nil {
		return rec, "", err
	}
	def, _ := st.Get(ctx, pickerRef(defaultID)) // without one it is auto
	prop, now, choices := "startMode", StartMode(&rec, &def), []string{StartAuto, StartNormal, StartFilter}
	if actionID == toggleNounView {
		prop, now, choices = "defaultView", rec.StringProp("defaultView"), []string{"flat", byNoun}
	}
	next = cmp.Or(next, choices[(max(slices.Index(choices, now), 0)+1)%len(choices)])
	if !slices.Contains(choices, next) {
		return rec, "", fmt.Errorf("%s is one of %s, not %q", prop, strings.Join(choices, ", "), next)
	}
	props[prop] = next
	rec, err = st.Upsert(ctx, "picker", id, props)
	return rec, fmt.Sprintf("Picker %q %s -> %s (saved)", rec.Title(), prop, next), err
}
