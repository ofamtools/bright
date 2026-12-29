package view

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
)

type parsedEntry struct {
	view View
	err  error
}

type chooseKey struct {
	kind, shape, use string
}

// Cache keeps parsed views, schemas and view choices for one store epoch so binding many
// records never parses the same view twice.
type Cache struct {
	epoch    int64
	loaded   bool
	stored   map[string]domain.Record
	parsed   map[string]parsedEntry
	builtins map[string]parsedEntry
	schemas  map[string]domain.NounSchema
	chosen   map[chooseKey]string
}

func (c *Cache) sync(epoch int64, src Source) {
	if c.loaded && c.epoch == epoch {
		return
	}
	c.epoch = epoch
	c.loaded = true
	c.stored = map[string]domain.Record{}
	for rec := range src.Records("view") {
		c.stored[rec.ID] = rec
	}
	c.parsed = map[string]parsedEntry{}
	c.schemas = map[string]domain.NounSchema{}
	for _, sc := range src.Schemas() {
		c.schemas[sc.Kind] = sc
	}
	c.chosen = map[chooseKey]string{}
}

func (c *Cache) schemaMap(src Source) map[string]domain.NounSchema {
	if c.loaded {
		return c.schemas
	}
	out := map[string]domain.NounSchema{}
	for _, sc := range src.Schemas() {
		out[sc.Kind] = sc
	}
	return out
}

func (c *Cache) parse(src Source, id string, builtinOnly bool) (View, error) {
	if builtinOnly {
		if c.builtins == nil {
			c.builtins = map[string]parsedEntry{}
		}
		if e, ok := c.builtins[id]; ok {
			return e.view, e.err
		}
		rec := builtin(id)
		if rec.ID == "" {
			err := fmt.Errorf("there is no view %q", id)
			c.builtins[id] = parsedEntry{err: err}
			return View{}, err
		}
		v, err := Parse(rec)
		c.builtins[id] = parsedEntry{view: v, err: err}
		return v, err
	}
	if e, ok := c.parsed[id]; ok {
		return e.view, e.err
	}
	rec, ok := c.stored[id]
	if !ok {
		rec = builtin(id)
		ok = rec.ID != ""
	}
	if !ok {
		err := fmt.Errorf("there is no view %q", id)
		c.parsed[id] = parsedEntry{err: err}
		return View{}, err
	}
	v, err := Parse(rec)
	c.parsed[id] = parsedEntry{view: v, err: err}
	return v, err
}

func (c *Cache) fallback(shape string) string {
	if shape != "" && shape != "show" {
		candidate := "record." + shape
		if _, ok := c.stored[candidate]; ok || builtin(candidate).ID != "" {
			return candidate
		}
	}
	return Generic
}

func (c *Cache) choose(kind, shape, use string) string {
	key := chooseKey{kind: kind, shape: shape, use: use}
	if id, ok := c.chosen[key]; ok {
		return id
	}
	id := use
	if id == "" {
		if sc, ok := c.schemas[kind]; ok && sc.Views[shape] != "" {
			id = sc.Views[shape]
		} else {
			id = c.fallback(shape)
		}
	}
	c.chosen[key] = id
	return id
}

func (c *Cache) bind(src Source, id string, rec domain.Record, shape string, facts domain.Facts, builtinOnly bool) (Bound, error) {
	v, err := c.parse(src, id, builtinOnly)
	if err != nil {
		return Bound{}, err
	}
	b := newCachedBinder(src, facts, rec, builtinOnly, c)
	bound, err := v.bind(b)
	if err != nil {
		return Bound{}, err
	}
	if shape == "dots" && !bound.listsDots() && !v.listsDots(b) {
		return Bound{}, fmt.Errorf("view %s: a dots view must list links with each", id)
	}
	return bound, nil
}

// For chooses and binds the view for rec in shape, parsing each view at most once per
// epoch. On error it falls back to the shape's generic view (or fallbackView if non-empty).
func (c *Cache) For(epoch int64, src Source, rec domain.Record, shape, use string, facts domain.Facts) Bound {
	return c.ForWithFallback(epoch, src, rec, shape, use, "", facts)
}

// Choose is the ID of the view that ForWithFallback draws the records of a noun with.
func (c *Cache) Choose(epoch int64, src Source, kind, shape, use, fallbackView string) string {
	c.sync(epoch, src)
	id := c.choose(kind, shape, use)
	if fallbackView != "" && use == "" && id == Generic && shape != "show" {
		return fallbackView
	}
	return id
}

// ForWithFallback is like For, but allows a caller to supply a shape-specific built-in
// fallback view ID (e.g. "task.lanes") when no `record.<shape>` view exists.
func (c *Cache) ForWithFallback(epoch int64, src Source, rec domain.Record, shape, use, fallbackView string, facts domain.Facts) Bound {
	id := c.Choose(epoch, src, rec.Kind, shape, use, fallbackView)
	if bound, err := c.bind(src, id, rec, shape, facts, false); err == nil {
		return bound
	} else {
		fb := fallbackView
		if fb == "" {
			fb = c.fallback(shape)
		}
		if id != fb {
			if bound, again := c.bind(src, fb, rec, shape, facts, false); again == nil {
				return bound.explain(err.Error())
			}
		}
		if bound, again := c.bind(src, fb, rec, shape, facts, true); again == nil {
			return bound.explain(err.Error())
		}
		bound, _ := c.bind(src, Generic, rec, shape, facts, true)
		return bound.explain(err.Error())
	}
}
