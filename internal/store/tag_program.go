package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// taggedWrite is a write to one record together with what its tags do to it.
type taggedWrite struct {
	schema domain.NounSchema
	book   domain.TagBook
	given  map[string]any // as the caller wrote it
	props  map[string]any // as it is saved
	inline []string       // tags of the texts
	fresh  []string       // tags that the record did not have and that act on it now
	spoken []string       // tags that a text has outside of quotes
	picked []string       // tags that the caller gave it
	core   map[string]any // id, kind and dates that the tags give a new record
}

func (w *taggedWrite) write() map[string]any { return w.props }
func (w *taggedWrite) names() []string       { return w.inline }

// makers are the programs of the fresh tags that make a record of another noun.
func (w *taggedWrite) makers() []domain.TagProgram {
	var out []domain.TagProgram
	for _, tag := range w.fresh {
		if p, ok := w.book.For(tag, w.schema.Kind); ok && p.Makes() != "" && p.Makes() != w.schema.Kind {
			out = append(out, p)
		}
	}
	return out
}

func (w *taggedWrite) noun() domain.NounSchema       { return w.schema }
func (w *taggedWrite) setSchema(s domain.NounSchema) { w.schema = s }
func (w *taggedWrite) hasFresh() bool                { return len(w.fresh) > 0 }
func (w *taggedWrite) clearFresh()                   { w.fresh = nil }

func (w *taggedWrite) applyBook(book domain.TagBook, props map[string]any, inlineAuto, programs bool, picked []string) {
	w.book = book
	if inlineAuto {
		read := w.book.ReadTags(w.schema, props, programs)
		w.props, w.inline, w.fresh = read.Props(), read.Names(), read.Acting()
		w.spoken = slices.Clone(w.fresh)
	}
	w.picked = picked
	for _, tag := range picked {
		if !domain.HasTagName(w.fresh, tag) {
			w.fresh = append(w.fresh, tag)
		}
	}
}

// keepMentions writes down which tags are only quoted. A tag that is written without quotes, or
// that somebody gives the record, is no mere mention any more. A write of the whole record brings
// its old list along, so that list only counts as far as the texts and tags of the write agree.
func (w *taggedWrite) keepMentions(before domain.Record) {
	was := before.MentionedTags()
	base := was
	if _, said := w.given[domain.MentionedTags]; said {
		base = domain.Record{Props: w.given}.MentionedTags()
	}
	now := slices.DeleteFunc(slices.Clone(base), func(tag string) bool {
		givenAnew := domain.HasTagName(w.picked, tag) && domain.HasTagName(was, tag) && !before.HasTag(tag)
		return domain.HasTagName(w.spoken, tag) || givenAnew
	})
	_, retagged := w.given["tags"]
	for _, tag := range w.inline {
		held := before.HasTag(tag) && !retagged
		if !held && !domain.HasTagName(w.spoken, tag) && !domain.HasTagName(w.picked, tag) && !domain.HasTagName(now, tag) {
			now = append(now, tag)
		}
	}
	w.fresh = slices.DeleteFunc(w.fresh, func(tag string) bool { return domain.HasTagName(now, tag) })
	switch {
	case slices.Equal(base, now):
	case len(now) == 0:
		w.props[domain.MentionedTags] = nil
	default:
		w.props[domain.MentionedTags] = now
	}
}

// actsAlready is true for a tag that did its work when it came. One that was only quoted until
// now did nothing yet.
func (w *taggedWrite) actsAlready(before domain.Record, tag string) bool {
	return before.HasTag(tag) && !domain.HasTagName(before.MentionedTags(), tag)
}

func (w *taggedWrite) cloneAndFillPatch(before domain.Record) {
	w.props = maps.Clone(w.props)
	w.fillPatch(before)
}

// fillNew puts the tags of the texts and the values of all tags on a new record.
func (w *taggedWrite) fillNew(props map[string]any) {
	w.props = props
	w.keepMentions(domain.Record{})
	if props[domain.MentionedTags] == nil {
		delete(props, domain.MentionedTags)
	}
	applyInlineAutoTagsToProps(props, slices.Concat(w.inline, w.book.MoreTags(w.schema, w.fresh)))
	filled := map[string]any{}
	w.book.Fill(w.schema, w.fresh, w.given, filled)
	w.core = map[string]any{}
	for key, value := range filled {
		if domain.IsCoreProperty(key) {
			w.core[key] = value
		} else {
			props[key] = value
		}
	}
}

// fillCore gives a new record the id, noun and dates that its tags say. An id that the caller
// chose stays.
func (w *taggedWrite) fillCore(rec *domain.Record) error {
	for _, key := range slices.Sorted(maps.Keys(w.core)) {
		if key == "id" && strings.TrimSpace(rec.ID) != "" {
			continue
		}
		if err := optimistic.SetCore(rec, key, w.core[key]); err != nil {
			return fmt.Errorf("a tag fills in %w", err)
		}
	}
	return nil
}

// fillPatch adds the values of the fresh tags. What the patch itself sets stays.
func (w *taggedWrite) fillPatch(before domain.Record) {
	w.keepMentions(before)
	w.fresh = slices.DeleteFunc(w.fresh, func(tag string) bool { return w.actsAlready(before, tag) })
	w.inline = slices.Concat(w.inline, w.book.MoreTags(w.schema, w.fresh))
	filled := map[string]any{}
	w.book.Fill(w.schema, w.fresh, nil, filled)
	for key, value := range filled {
		if _, set := w.props[key]; !set {
			w.props[key] = value
		}
	}
}

// TagBook says what the tags do. It is empty while they are switched off.
func (s *Store) TagBook(ctx context.Context) domain.TagBook {
	if !s.SettingOn(ctx, domain.TagProgramsSetting) {
		return domain.TagBook{}
	}
	tags, err := s.List(ctx, domain.Query{Kind: "tag"})
	if err != nil {
		return domain.TagBook{}
	}
	return domain.NewTagBook(tags)
}

type skipTagProgramsKey struct{}

// WithoutTagPrograms returns a context that attaches tags purely as classification metadata
// without running tag programs (fillsIn, strip, or makeByTags).
func WithoutTagPrograms(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, skipTagProgramsKey{}, true)
}

func skipTagPrograms(ctx context.Context) bool {
	return ctx != nil && ctx.Value(skipTagProgramsKey{}) != nil
}

// readTags finds the tags of a write to a record of a noun, in its texts and among its tags.
// With no tag in it this reads nothing.
func (s *Store) readTags(ctx context.Context, kind string, props map[string]any) *taggedWrite {
	w := &taggedWrite{given: props, props: props}
	if skipTagPrograms(ctx) {
		return w
	}
	picked := domain.Record{Props: props}.Tags()
	if !domain.SupportsInlineAutoTags(kind) || len(picked) == 0 && !mentionsTag(props, slices.Sorted(maps.Keys(props))) {
		return w
	}
	schema := domain.NounSchema{Kind: kind}
	if noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = s.NounSchema(ctx, noun)
	}
	w.setSchema(schema)
	if len(picked) == 0 && !mentionsTag(props, domain.InlineTagFields(schema, props)) {
		return w // only in what a program wrote, which is saved again and again
	}
	w.applyBook(s.TagBook(ctx), props, s.SettingOn(ctx, "ui.inline_autotag"), s.SettingOn(ctx, domain.TagProgramsSetting), picked)
	return w
}

func (s *Store) readTagsOfPatch(ctx context.Context, ref domain.Ref, patch map[string]any) *taggedWrite {
	kind := ref.Kind
	if to, ok := patch["kind"].(string); ok && strings.TrimSpace(to) != "" {
		kind = strings.TrimSpace(to)
	}
	w := s.readTags(ctx, kind, patch)
	if !w.hasFresh() && len(w.names()) == 0 {
		return w
	}
	before, err := s.Get(ctx, ref)
	if err != nil {
		w.clearFresh() // the write itself says what is wrong
		return w
	}
	w.cloneAndFillPatch(before)
	return w
}

func mentionsTag(props map[string]any, keys []string) bool {
	for _, key := range keys {
		if text, ok := props[key].(string); ok && strings.Contains(text, "#") {
			return true
		}
	}
	return false
}

type madeByTagKey struct{}

// makeByTags makes the records that the fresh tags of a saved record ask for, such as a question
// for #ask. Each tag does so once for a record, and what a tag made makes nothing more. The
// record itself is saved by now, so a failure here does not take it back.
func (s *Store) makeByTags(ctx context.Context, w *taggedWrite, from domain.Record) {
	if ctx.Value(madeByTagKey{}) != nil || skipTagPrograms(ctx) {
		return
	}
	for _, p := range w.makers() {
		noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: p.Makes()})
		if err != nil {
			continue
		}
		props, ok := p.MadeByTag(from, w.noun(), s.NounSchema(ctx, noun))
		if !ok {
			continue
		}
		sum := sha256.Sum256([]byte(p.Name() + "\n" + from.Ref().String()))
		id := noun.ID[:min(len(noun.ID), 4)] + "-tag-" + hex.EncodeToString(sum[:6])
		made, err := s.Create(context.WithValue(Automatic(ctx), madeByTagKey{}, true), noun.ID, id, props)
		if err != nil {
			continue // most often it is there already
		}
		_, _ = s.Relate(Automatic(ctx), from.Ref(), domain.MadeByTagEdge, made.Ref(), map[string]any{"tag": p.Name()})
	}
}
