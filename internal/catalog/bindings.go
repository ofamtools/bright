package catalog

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
)

// DefaultBinding describes a binding shared by the catalog, resolver and store.
type DefaultBinding struct {
	ID       string         `json:"id"`
	Key      string         `json:"key"`
	Mode     string         `json:"mode"`
	Action   string         `json:"action"`
	Label    string         `json:"label"`
	When     string         `json:"when,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Priority int            `json:"priority,omitempty"`
}

// RegisterBinding adds or replaces a binding by its stable record ID.
func (c *Catalog) RegisterBinding(b DefaultBinding) error {
	if b.ID == "" || b.Key == "" || b.Action == "" {
		return fmt.Errorf("binding id, key and action are required")
	}
	b.Args = maps.Clone(b.Args)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, old := range c.bindings {
		if b.ID == old.ID {
			c.bindings[i] = b
			return nil
		}
	}
	c.bindings = append(c.bindings, b)
	return nil
}

// DefaultBindings returns an independent snapshot of the registered defaults.
func (c *Catalog) DefaultBindings() []DefaultBinding {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]DefaultBinding, len(c.bindings))
	for i, b := range c.bindings {
		b.Args = maps.Clone(b.Args)
		out[i] = b
	}
	return out
}

// Binding is the default key of an action, as the binding that is saved for it.
func (s ActionSpec) Binding() (DefaultBinding, bool) {
	if strings.TrimSpace(s.DefaultKey) == "" {
		return DefaultBinding{}, false
	}
	b := DefaultBinding{ID: "spec." + s.ID, Key: s.DefaultKey, Mode: cmp.Or(s.Mode, "normal"), Action: s.ID, Label: cmp.Or(s.ShortLabel, s.Title), When: s.When, Priority: 10}
	if strings.HasPrefix(b.Mode, "minor.trait.") {
		b.Priority = 40
	} else if strings.HasPrefix(b.Mode, "minor.page.") {
		b.Priority = 50
	} else if strings.HasPrefix(b.Mode, "minor.") {
		b.Priority = 60
	}
	return b, true
}

// Props are the properties of the saved binding. Without args it takes away those that were there.
func (b DefaultBinding) Props() map[string]any {
	props := map[string]any{
		"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When, "label": b.Label,
		"args": nil, "priority": b.Priority, "enabled": true, "builtin": true,
	}
	if len(b.Args) > 0 {
		props["args"] = maps.Clone(b.Args)
	}
	return props
}

// DefaultBinding is the binding with this record ID as it comes with the catalog.
func (c *Catalog) DefaultBinding(id string) (DefaultBinding, bool) {
	if c == nil {
		return DefaultBinding{}, false
	}
	for _, b := range c.DefaultBindings() {
		if b.ID == id {
			return b, true
		}
	}
	spec, ok := c.Get(strings.TrimPrefix(id, "spec."))
	if !ok || !strings.HasPrefix(id, "spec.") {
		return DefaultBinding{}, false
	}
	return spec.Binding()
}

//go:embed bindings.json
var defaultBindingsJSON []byte

var cachedBuiltinBindings = sync.OnceValue(func() []DefaultBinding {
	rows, probs := defs.DecodeStrict[[]DefaultBinding]("bindings.json", defaultBindingsJSON)
	if len(probs) > 0 {
		panic(probs[0].Message)
	}
	return rows
})

// BuiltinBindings returns fresh copies of the default binding records shared with SQLite.
func BuiltinBindings() []DefaultBinding {
	src := cachedBuiltinBindings()
	out := make([]DefaultBinding, len(src))
	for i, b := range src {
		b.Args = maps.Clone(b.Args)
		out[i] = b
	}
	return out
}
