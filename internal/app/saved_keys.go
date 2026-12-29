package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// savedKeys is what this window knows of the daemon that saved the keys. Only the loop of the
// window uses it.
type savedKeys struct {
	by      string // its version
	changes int    // so many changes were saved when that was read
	told    string // the keys that differ, as the user was told
	fixed   bool   // g 1 to g 9 go to fixed pages, as they did before v0.3.119
}

// version is quick to read when the daemon has noted it. In older data it is read again only when
// a daemon has saved more changes: that is once for each release, and the keys are read very often.
func (k *savedKeys) version(changes int, noted bool, read func() (string, error)) string {
	if noted || k.by == "" || k.changes != changes {
		if by, err := read(); err == nil {
			k.by, k.changes = by, changes
		}
	}
	return k.by
}

func (k *savedKeys) setFixedPages(fixed bool) { k.fixed = fixed }
func (k *savedKeys) fixedPages() bool         { return k.fixed }

// news gives a text back that was not told yet.
func (k *savedKeys) news(text string) string {
	if text == k.told {
		return ""
	}
	k.told = text
	return text
}

// keysForThisVersion is what the keymap gets of the saved keys, when the daemon that saved them
// is of another version than this window. Then a key never means an action that this window does
// not have, and what is new in this window has its key as long as that is free.
func (a *App) keysForThisVersion(ctx context.Context, saved []domain.Record) []domain.Record {
	here := buildinfo.Current().Release()
	if here == "" {
		return saved
	}
	by := a.about.savedKeys().version(a.ui.countRecords("change"), a.ui.countRecords("data_version") > 0, func() (string, error) { return a.store.SavedBy(ctx) })
	older := by != "" && buildinfo.Newer(here, by)
	a.about.savedKeys().setFixedPages(older && slices.ContainsFunc(saved, func(rec domain.Record) bool {
		return rec.ID == "bind.page.g1" && bindingOf(rec).Action == "ui.page.goto"
	}))
	if by == "" || by == here {
		return saved
	}
	var said string
	if !older {
		saved, said = a.guide.withoutUnknownKeys(ctx, saved)
	} else {
		saved, said = a.guide.withNewKeys(ctx, saved, by)
	}
	if a.ui.problem() == "" { // else it is told when there is room
		if text := a.about.savedKeys().news(said); text != "" {
			a.ui.setStatus(text, false)
		}
	}
	return saved
}

func bindingOf(rec domain.Record) keymap.Binding {
	return keymap.Binding{ID: rec.ID, Key: rec.StringProp("key"), Mode: rec.StringProp("mode"), Action: strings.TrimSpace(rec.StringProp("action")), Label: rec.StringProp("label")}
}

func keyIsOn(rec domain.Record) bool {
	enabled, set := rec.Props["enabled"].(bool)
	b := bindingOf(rec)
	return (enabled || !set) && strings.TrimSpace(b.Key) != "" && b.Action != ""
}

// withoutUnknownKeys leaves out the keys of actions that only the newer version has. The key of
// this window comes instead, unless another saved key has it by now.
func (g *actionGuide) withoutUnknownKeys(ctx context.Context, saved []domain.Record) ([]domain.Record, string) {
	var known []domain.Record
	var gone []domain.Record
	for _, rec := range saved {
		if keyIsOn(rec) && !g.knowsAction(ctx, bindingOf(rec).Action) {
			gone = append(gone, rec)
		} else {
			known = append(known, rec)
		}
	}
	var keys []string
	out := known
	for _, rec := range gone {
		keys = append(keys, bindingOf(rec).Key)
		if def, ok := g.ownKey(rec.ID); ok && taken(def, known) {
			out = append(out, noKey(def.ID))
		}
	}
	if len(keys) == 0 {
		return saved, ""
	}
	return out, "Keys of a newer Mabuchii, here as this window knows them: " + few(keys)
}

// withNewKeys leaves out the own keys that are not saved yet and that are taken, or that the
// owner may have deleted: that is so when nobody knows that they came after the version by.
func (g *actionGuide) withNewKeys(ctx context.Context, saved []domain.Record, by string) ([]domain.Record, string) {
	has := map[string]bool{}
	for _, rec := range saved {
		has[rec.ID] = true
	}
	out := saved
	var left []string
	for _, def := range keymap.NewResolver(g.catalog, nil).AllBindings() {
		if has[def.ID] {
			continue
		}
		ref := domain.Ref{Kind: "binding", ID: def.ID}
		if _, err := g.store.Get(ctx, ref); !errors.Is(err, store.ErrNotFound) {
			continue // archived, for example
		}
		if came, ok := store.CameWith(ref); ok && buildinfo.Newer(came, by) && !taken(def, saved) {
			continue
		}
		out = append(slices.Clip(out), noKey(def.ID))
		left = append(left, fmt.Sprintf("%s (%s)", def.Key, def.Label))
	}
	if len(left) == 0 {
		return saved, ""
	}
	return out, "No key here until the daemon follows: " + few(left)
}

func (g *actionGuide) knowsAction(ctx context.Context, action string) bool {
	if _, ok := g.catalog.Get(action); ok || g.dispatcher == nil {
		return ok
	}
	if slices.ContainsFunc(g.catalog.DefaultBindings(), func(b keymap.Binding) bool { return b.Action == action }) {
		return true
	}
	_, ok := g.dispatcher.ResolveActionSpec(ctx, action)
	return ok
}

func (g *actionGuide) ownKey(id string) (keymap.Binding, bool) {
	all := keymap.NewResolver(g.catalog, nil).AllBindings()
	i := slices.IndexFunc(all, func(b keymap.Binding) bool { return b.ID == id })
	if i < 0 {
		return keymap.Binding{}, false
	}
	return all[i], true
}

// taken is whether a saved key stands in the way of def: the same key, or one that starts with
// the other, in a mode that can be on at the same time. The keys that Bright brings itself are
// made to go together, so only those count that are not as this version brings them.
func taken(def keymap.Binding, saved []domain.Record) bool {
	return slices.ContainsFunc(saved, func(rec domain.Record) bool {
		if !keyIsOn(rec) || rec.ID == def.ID {
			return false
		}
		b := bindingOf(rec)
		if own, ok := store.Default(rec.Ref()); ok && own.Key == b.Key && own.Mode == b.Mode && own.Action == b.Action {
			return false
		}
		everywhere := func(mode string) bool { return mode == "" || mode == "normal" || mode == "global" }
		if b.Mode != def.Mode && !everywhere(b.Mode) && !everywhere(def.Mode) {
			return false
		}
		x, y := strings.Fields(b.Key), strings.Fields(def.Key)
		n := min(len(x), len(y))
		return n > 0 && slices.Equal(x[:n], y[:n])
	})
}

// noKey has the keymap leave out a key that Bright brings.
func noKey(id string) domain.Record {
	return domain.Record{Kind: "binding", ID: id, Props: map[string]any{"enabled": false}}
}

func few(all []string) string {
	const shown = 4
	if len(all) <= shown {
		return strings.Join(all, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(all[:shown], ", "), len(all)-shown)
}

// pageNumbers is what g 1 to g 9 mean, so that the list shows the same. The keys that are saved
// by a daemon from before v0.3.119 go to fixed pages.
func (a *App) pageNumbers() string {
	if a.about.savedKeys().fixedPages() {
		return domain.NumberOfPage
	}
	return a.ui.settingValue(domain.PageNumbersSetting, domain.NumberOfPlace)
}
