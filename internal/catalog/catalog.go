package catalog

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// ParamSpec describes one typed parameter of an ActionSpec.
// Used identically by CLI flag parsing, MCP JSON Schema generation, and Help/Palette UI.
type ParamSpec struct {
	TargetKind     string   `json:"targetKind,omitempty"`
	TargetKindFrom string   `json:"targetKindFrom,omitempty"`
	Multiple       bool     `json:"multiple,omitempty"`
	AllowNew       bool     `json:"allowNew,omitempty"`
	Name           string   `json:"name"`
	Type           string   `json:"type"` // string, int, bool, json, ref
	Required       bool     `json:"required,omitempty"`
	Description    string   `json:"description,omitempty"`
	Enum           []string `json:"enum,omitempty"`
	Default        any      `json:"default,omitempty"`
	// Exact means that the CLI knows no other names for it, and Stdin that - reads its value
	// from standard input there.
	Exact bool `json:"exact,omitempty"`
	Stdin bool `json:"stdin,omitempty"`
	// KeepEmpty means that an empty text is an answer too, and goes to the action. For all others
	// it is the same as not given.
	KeepEmpty bool `json:"keepEmpty,omitempty"`
	// MayBeGone is for a link that the action can do without. When there is no such record, the
	// action gets an empty text, so that it takes no other one instead, and its message says so.
	MayBeGone bool `json:"mayBeGone,omitempty"`
}

// CompositionStep lets mid/high-level actions be defined purely as data compositions
// over atomic catalog actions.
type CompositionStep struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args,omitempty"`
}

// ActionSpec is the single data-driven definition of an action across all 5 surfaces:
// keybindings, command palette, contextual help/settings, CLI subcommands, and MCP tools.
type ActionSpec struct {
	ID          string            `json:"id"`
	Noun        string            `json:"noun"`
	Verb        string            `json:"verb"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Tier        string            `json:"tier"` // atomic, mid, high
	Mode        string            `json:"mode"` // normal, terminal, minor.<kind>, global
	DefaultKey  string            `json:"defaultKey,omitempty"`
	ShortLabel  string            `json:"shortLabel,omitempty"`
	When        string            `json:"when,omitempty"`
	Params      []ParamSpec       `json:"params,omitempty"`
	Composes    []CompositionStep `json:"composes,omitempty"`
	Destructive bool              `json:"destructive,omitempty"`
	// Single means that it runs on one record at a time, not on a selection.
	Single bool `json:"single,omitempty"`
	// ConfirmTarget requests explicit confirmation for this named target, independent
	// of the focused record and the user's default for destructive actions.
	ConfirmTarget string `json:"confirmTarget,omitempty"`
	// Sends means that it gives work or words to somebody: for several records it asks first.
	Sends bool `json:"sends,omitempty"`
	// AlwaysAsks marks an action that asks its own question each time, whatever the settings say.
	AlwaysAsks bool `json:"alwaysAsks,omitempty"`
	// Slow means that it waits for another machine or program, or writes many records: a window runs
	// it in the background, unless it can show beforehand what comes of it.
	Slow bool `json:"slow,omitempty"`
	// NotBuilt means that it has its name and its place, and only answers that it is not built yet.
	NotBuilt bool `json:"notBuilt,omitempty"`
	// Launch marks actions that start an agent or pane ("agent" or "pane"), driving both
	// standard launch parameters (profileId, harness, model, projectId, withoutProject, cwd)
	// and the unified TUI Launch Picker gate.
	Launch string `json:"launch,omitempty"`
	// Surface says where it runs: in the backend, unless it says otherwise.
	Surface Surface `json:"surface,omitempty"`
	// Effect declares the action's capability class ("read", "write", "exec", "ui").
	Effect ActionEffect `json:"effect,omitempty"`
}

// Catalog holds the live registry of all ActionSpecs. Strictly encapsulated.
type Catalog struct {
	mu       sync.RWMutex
	actions  map[string]ActionSpec
	order    []string
	bindings []DefaultBinding
}

// New creates an empty Catalog.
func New() *Catalog {
	return &Catalog{
		actions: make(map[string]ActionSpec),
	}
}

// NewDefault creates a Catalog populated with all built-in atomic, mid, and high-level actions.
func NewDefault() *Catalog {
	c := New()
	for _, spec := range BuiltinActions() {
		_ = c.Register(spec)
	}
	addPromptLaunchParams(c)
	for _, b := range BuiltinBindings() {
		if err := c.RegisterBinding(b); err != nil {
			panic(err)
		}
	}
	return c
}

// Register adds or updates an ActionSpec in the catalog.
func (c *Catalog) Register(spec ActionSpec) error {
	if strings.TrimSpace(spec.ID) == "" {
		return fmt.Errorf("action id is required")
	}
	if !spec.Surface.valid() {
		return fmt.Errorf("action %s: unknown surface %d", spec.ID, uint8(spec.Surface))
	}
	if !spec.Effect.Valid() {
		return fmt.Errorf("action %s: unknown effect %q", spec.ID, spec.Effect)
	}
	if spec.Noun == "" || spec.Verb == "" {
		parts := strings.SplitN(spec.ID, ".", 2)
		if len(parts) == 2 {
			if spec.Noun == "" {
				spec.Noun = parts[0]
			}
			if spec.Verb == "" {
				spec.Verb = parts[1]
			}
		}
	}
	if spec.Tier == "" {
		spec.Tier = "atomic"
	}
	if spec.Mode == "" {
		spec.Mode = "normal"
	}
	if spec.ShortLabel == "" {
		spec.ShortLabel = spec.Title
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.actions[spec.ID]; !exists {
		c.order = append(c.order, spec.ID)
	}
	c.actions[spec.ID] = spec
	return nil
}

// Get returns a single ActionSpec by ID. The old ID of a renamed action gives it too.
func (c *Catalog) Get(id string) (ActionSpec, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	spec, ok := c.actions[id]
	if !ok {
		spec, ok = c.actions[renamedTo(id)]
	}
	return spec, ok
}

// FindByNounVerb looks up an action by its CLI noun + verb pair.
func (c *Catalog) FindByNounVerb(noun, verb string) (ActionSpec, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if spec, ok := c.actions[noun+"."+verb]; ok {
		return spec, true
	}
	for _, id := range c.order {
		spec := c.actions[id]
		if spec.Noun == noun && spec.Verb == verb {
			return spec, true
		}
	}
	spec, ok := c.actions[renamedTo(noun+"."+verb)]
	return spec, ok
}

// All returns every registered ActionSpec in deterministic order.
func (c *Catalog) All() []ActionSpec {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]ActionSpec, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.actions[id])
	}
	return out
}

// ForMode returns all actions scoped to a specific mode (e.g., "minor.pr").
func (c *Catalog) ForMode(mode string) []ActionSpec {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []ActionSpec
	for _, id := range c.order {
		spec := c.actions[id]
		if spec.Mode == mode {
			out = append(out, spec)
		}
	}
	return out
}

// Search performs fast fuzzy/substring matching across ID, Title, Description, Noun, and Mode.
func (c *Catalog) Search(query string) []ActionSpec {
	c.mu.RLock()
	defer c.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]ActionSpec, 0, len(c.order))
		for _, id := range c.order {
			out = append(out, c.actions[id])
		}
		return out
	}

	type scored struct {
		spec  ActionSpec
		score int
	}
	var hits []scored
	for _, id := range c.order {
		spec := c.actions[id]
		hay := strings.ToLower(spec.ID + " " + spec.Title + " " + spec.Description + " " + spec.Mode)
		if strings.Contains(strings.ToLower(spec.ID), q) {
			hits = append(hits, scored{spec: spec, score: 100})
		} else if strings.Contains(strings.ToLower(spec.Title), q) {
			hits = append(hits, scored{spec: spec, score: 80})
		} else if strings.Contains(hay, q) {
			hits = append(hits, scored{spec: spec, score: 50})
		} else if fuzzyMatch(hay, q) {
			hits = append(hits, scored{spec: spec, score: 20})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]ActionSpec, len(hits))
	for i, h := range hits {
		out[i] = h.spec
	}
	return out
}

// Nouns returns all distinct nouns registered in the catalog.
func (c *Catalog) Nouns() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	seen := map[string]struct{}{}
	for _, spec := range c.actions {
		if spec.Noun != "" {
			seen[spec.Noun] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func fuzzyMatch(haystack, needle string) bool {
	hi := 0
	for _, nr := range needle {
		found := false
		for hi < len(haystack) {
			if rune(haystack[hi]) == nr {
				hi++
				found = true
				break
			}
			hi++
		}
		if !found {
			return false
		}
	}
	return true
}

// ExecActionIDs returns every registered action ID (plus renamed aliases) whose
// EffectiveEffect is EffectExec, in deterministic order.
func (c *Catalog) ExecActionIDs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	seen := make(map[string]struct{})
	for _, id := range c.order {
		if c.actions[id].IsExec() {
			out = append(out, id)
			seen[id] = struct{}{}
		}
	}
	for _, r := range RenamedActions() {
		if spec, ok := c.actions[r.Now]; ok && spec.IsExec() {
			if _, dup := seen[r.Was]; !dup {
				out = append(out, r.Was)
				seen[r.Was] = struct{}{}
			}
		}
	}
	return out
}

// KeepsEmpty reports whether an empty text for this parameter goes to the action.
func (a ActionSpec) KeepsEmpty(param string) bool {
	return slices.ContainsFunc(a.Params, func(p ParamSpec) bool { return p.KeepEmpty && p.Name == param })
}
