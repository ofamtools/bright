package store

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"bright/internal/catalog"
	"bright/internal/domain"
)

// Builtins is what comes with this build: the records of a new, empty database, and the
// actions. It never opens the user's database.
func Builtins(ctx context.Context) (domain.Builtins, error) {
	s, err := Open(":memory:")
	if err != nil {
		return domain.Builtins{}, err
	}
	defer s.Close()
	if err := SeedDefaults(ctx, s); err != nil {
		return domain.Builtins{}, err
	}
	var out domain.Builtins
	for kind, into := range map[string]*[]domain.Builtin{"binding": &out.Keys, "setting": &out.Settings, "noun": &out.Nouns} {
		recs, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
		if err != nil {
			return domain.Builtins{}, err
		}
		for _, rec := range recs {
			*into = append(*into, builtinOf(rec))
		}
		sortBuiltins(*into)
	}
	for _, a := range catalog.BuiltinActions() {
		out.Actions = append(out.Actions, domain.Builtin{ID: a.ID, Title: a.Title, Key: a.DefaultKey})
	}
	sortBuiltins(out.Actions)
	return out, nil
}

func builtinOf(rec domain.Record) domain.Builtin {
	switch rec.Kind {
	case "binding":
		return domain.Builtin{
			ID: rec.ID, Title: rec.StringProp("label"), Action: rec.StringProp("action"),
			Key: rec.StringProp("key"), Mode: rec.StringProp("mode"), When: rec.StringProp("when"),
		}
	case "setting":
		return domain.Builtin{ID: rec.ID, Title: rec.StringProp("title"), Value: rec.Props["value"]}
	}
	return domain.Builtin{ID: rec.ID, Title: cmp.Or(rec.StringProp("plural"), rec.ID)}
}

func sortBuiltins(all []domain.Builtin) {
	slices.SortFunc(all, func(a, b domain.Builtin) int { return cmp.Compare(a.ID, b.ID) })
}

var defaults = sync.OnceValue(func() map[domain.Ref]domain.Builtin {
	out := map[domain.Ref]domain.Builtin{}
	for id, props := range allSettings() {
		rec := domain.Record{Kind: "setting", ID: id, Props: props}
		out[rec.Ref()] = builtinOf(rec)
	}
	for _, n := range slices.Concat(nounsInFiles(), defaultNouns(), compositionNouns(), checklistNouns(), queueNouns(), []domain.NounSchema{
		messageNoun(), commentNoun(), changeNoun(), topicNoun(), systemSourceNoun(), decisionNoun(), dataVersionNoun(), checkInNoun(), fileNoun(), codeFileNoun(), queryNoun(),
	}) {
		ref := domain.Ref{Kind: "noun", ID: n.Kind}
		out[ref] = domain.Builtin{ID: n.Kind, Title: cmp.Or(n.Plural, n.Kind)}
	}
	for _, a := range catalog.BuiltinActions() {
		if a.DefaultKey != "" {
			id := "spec." + a.ID
			out[domain.Ref{Kind: "binding", ID: id}] = domain.Builtin{ID: id, Title: a.ShortLabel, Action: a.ID, Key: a.DefaultKey, Mode: cmp.Or(a.Mode, "normal"), When: a.When}
		}
	}
	for _, b := range catalog.BuiltinBindings() {
		out[domain.Ref{Kind: "binding", ID: b.ID}] = domain.Builtin{ID: b.ID, Title: b.Label, Action: b.Action, Key: b.Key, Mode: b.Mode, When: b.When}
	}
	return out
})

// Default is a setting, binding or noun as it comes with this build.
func Default(ref domain.Ref) (domain.Builtin, bool) {
	b, ok := defaults()[ref]
	return b, ok
}
