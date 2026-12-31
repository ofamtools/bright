package domain

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/catalog"
)

const (
	// ExtensionBinaryPrefix is the executable filename prefix scanned on PATH.
	ExtensionBinaryPrefix = "mabuchii-"

	// Extension status values for first-class `extension` records.
	ExtensionStatusReady    = "ready"
	ExtensionStatusDisabled = "disabled"
	ExtensionStatusError    = "error"
	ExtensionStatusMissing  = "missing"

	// Output modes for user-defined and extension-synced `cli_action` records.
	CLIActionOutputCapture     = "capture"
	CLIActionOutputInteractive = "interactive"
	CLIActionOutputSnippet     = "snippet"
)

// ExtensionActionSpec describes one action returned by `<mabuchii-*> catalog`.
type ExtensionActionSpec struct {
	ID          string              `json:"id"`
	Name        string              `json:"name,omitempty"`
	Noun        string              `json:"noun,omitempty"`
	Verb        string              `json:"verb,omitempty"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Command     string              `json:"command,omitempty"`
	OutputMode  string              `json:"outputMode,omitempty"`
	Params      []catalog.ParamSpec `json:"params,omitempty"`
	Destructive bool                `json:"destructive,omitempty"`
	Single      bool                `json:"single,omitempty"`
	Sends       bool                `json:"sends,omitempty"`
	Tags        []string            `json:"tags,omitempty"`
}

// ExtensionPageSpec describes one extension or PTY page declared by `<bin> catalog`.
type ExtensionPageSpec struct {
	ID       string   `json:"id"`
	Slug     string   `json:"slug,omitempty"`
	Title    string   `json:"title"`
	PageKind string   `json:"pageKind,omitempty"`
	Binary   string   `json:"binary,omitempty"`
	Args     []string `json:"args,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Command  string   `json:"command,omitempty"`
}

// ExtensionBindingSpec describes one keybinding declared by `<bin> catalog`.
type ExtensionBindingSpec struct {
	ID     string         `json:"id,omitempty"`
	Key    string         `json:"key"`
	Mode   string         `json:"mode,omitempty"`
	Action string         `json:"action"`
	Label  string         `json:"label,omitempty"`
	When   string         `json:"when,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
}

// ExtensionSpec is the pure value object for a discovered or configured CLI extension.
type ExtensionSpec struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	Title            string                 `json:"title"`
	Binary           string                 `json:"binary"`
	Path             string                 `json:"path,omitempty"`
	Version          string                 `json:"version,omitempty"`
	Description      string                 `json:"description,omitempty"`
	Enabled          bool                   `json:"enabled"`
	Status           string                 `json:"status"`
	ActionCount      int                    `json:"actionCount"`
	Actions          []ExtensionActionSpec  `json:"actions,omitempty"`
	Pages            []ExtensionPageSpec    `json:"pages,omitempty"`
	Bindings         []ExtensionBindingSpec `json:"bindings,omitempty"`
	Nouns            []NounSchema           `json:"nouns,omitempty"`
	LastDiscoveredAt string                 `json:"lastDiscoveredAt,omitempty"`
	LastError        string                 `json:"lastError,omitempty"`
}

// CLIActionSpec is the pure value object parsed from a first-class `cli_action` record.
type CLIActionSpec struct {
	ID              string              `json:"id"`
	Title           string              `json:"title"`
	ActionID        string              `json:"actionId"`
	Command         string              `json:"command"`
	Description     string              `json:"description,omitempty"`
	ExtensionID     string              `json:"extensionId,omitempty"`
	ExtensionAction string              `json:"extensionAction,omitempty"`
	Cwd             string              `json:"cwd,omitempty"`
	OutputMode      string              `json:"outputMode"`
	Enabled         bool                `json:"enabled"`
	TimeoutSeconds  int                 `json:"timeoutSeconds,omitempty"`
	Params          []catalog.ParamSpec `json:"params,omitempty"`
	Single          bool                `json:"single,omitempty"`
	Sends           bool                `json:"sends,omitempty"`
	Tags            []string            `json:"tags,omitempty"`
}

// NormalizeCLIActionOutputMode normalizes a cli_action output mode, defaulting to capture.
func NormalizeCLIActionOutputMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CLIActionOutputInteractive:
		return CLIActionOutputInteractive
	case CLIActionOutputSnippet:
		return CLIActionOutputSnippet
	default:
		return CLIActionOutputCapture
	}
}

// ValidateCLIActionOutputMode validates an explicit or empty cli_action outputMode.
func ValidateCLIActionOutputMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return CLIActionOutputCapture, nil
	}
	switch mode {
	case CLIActionOutputCapture, CLIActionOutputInteractive, CLIActionOutputSnippet:
		return mode, nil
	default:
		return "", fmt.Errorf("unsupported outputMode %q (expected %s, %s, or %s)",
			raw, CLIActionOutputCapture, CLIActionOutputInteractive, CLIActionOutputSnippet)
	}
}

// ExtensionNameFromBinary derives a normalized extension name from a binary name or path
// (for example, "/usr/local/bin/mabuchii-git" -> "git").
func ExtensionNameFromBinary(binary string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(binary)))
	base = strings.TrimSuffix(base, ".exe")
	lower := strings.ToLower(base)
	lower = strings.TrimPrefix(lower, ExtensionBinaryPrefix)
	return sanitizeExtensionSlug(lower)
}

// ExtensionRecordID returns the deterministic `extension` record ID for a name or binary.
func ExtensionRecordID(nameOrBinary string) string {
	trimmed := strings.TrimSpace(nameOrBinary)
	if strings.HasPrefix(strings.ToLower(trimmed), "ext-") {
		return "ext-" + sanitizeExtensionSlug(strings.TrimPrefix(strings.ToLower(trimmed), "ext-"))
	}
	slug := ExtensionNameFromBinary(trimmed)
	if slug == "" {
		slug = "extension"
	}
	return "ext-" + slug
}

// CLIActionRecordID returns the deterministic `cli_action` record ID for an actionId.
func CLIActionRecordID(actionID string) string {
	slug := sanitizeExtensionSlug(strings.ReplaceAll(strings.TrimSpace(actionID), ".", "-"))
	if slug == "" {
		slug = "action"
	}
	return "cli-" + slug
}

func sanitizeExtensionSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.' || r == '/':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// ParseExtensionCatalogJSON parses the JSON stdout returned by `<mabuchii-*> catalog`
// into a normalized ExtensionSpec. Accepts either a catalog object
// (`{name, title, version, description, actions: [...]}`) or a bare JSON array of actions.
func ParseExtensionCatalogJSON(binary, binPath string, raw []byte) (ExtensionSpec, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return ExtensionSpec{}, errors.New("empty extension catalog JSON")
	}

	type catalogEnvelope struct {
		Name        string                 `json:"name"`
		Title       string                 `json:"title"`
		Version     string                 `json:"version"`
		Description string                 `json:"description"`
		Actions     []ExtensionActionSpec  `json:"actions"`
		Pages       []ExtensionPageSpec    `json:"pages"`
		Bindings    []ExtensionBindingSpec `json:"bindings"`
		Nouns       []NounSchema           `json:"nouns"`
	}

	var env catalogEnvelope
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &env.Actions); err != nil {
			return ExtensionSpec{}, fmt.Errorf("parse extension catalog array: %w", err)
		}
	} else {
		if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
			return ExtensionSpec{}, fmt.Errorf("parse extension catalog JSON: %w", err)
		}
	}

	binName := strings.TrimSpace(filepath.Base(strings.TrimSpace(binary)))
	if binName == "" || binName == "." {
		binName = strings.TrimSpace(filepath.Base(strings.TrimSpace(binPath)))
	}
	extName := sanitizeExtensionSlug(env.Name)
	if extName == "" {
		extName = ExtensionNameFromBinary(binName)
	}
	if extName == "" {
		return ExtensionSpec{}, errors.New("extension name or binary is required")
	}
	if binName == "" || binName == "." {
		binName = ExtensionBinaryPrefix + extName
	}

	title := strings.TrimSpace(env.Title)
	if title == "" {
		title = humanizeExtensionTitle(extName)
	}

	actions := make([]ExtensionActionSpec, 0, len(env.Actions))
	seen := make(map[string]bool, len(env.Actions))
	for _, rawAct := range env.Actions {
		act, ok := normalizeExtensionAction(extName, rawAct)
		if !ok || seen[act.ID] {
			continue
		}
		seen[act.ID] = true
		actions = append(actions, act)
	}

	var pages []ExtensionPageSpec
	for _, pg := range env.Pages {
		pg.ID = cmp.Or(strings.TrimSpace(pg.ID), strings.TrimSpace(pg.Slug), "ext-"+extName+"-page")
		pg.Slug, pg.Title = cmp.Or(strings.TrimSpace(pg.Slug), pg.ID), cmp.Or(strings.TrimSpace(pg.Title), title)
		pg.PageKind, pg.Binary = cmp.Or(strings.TrimSpace(pg.PageKind), "extension"), cmp.Or(strings.TrimSpace(pg.Binary), strings.TrimSpace(binPath), binName)
		pages = append(pages, pg)
	}
	var bindings []ExtensionBindingSpec
	for _, b := range env.Bindings {
		if strings.TrimSpace(b.Key) != "" && strings.TrimSpace(b.Action) != "" {
			b.Mode, b.ID = cmp.Or(strings.TrimSpace(b.Mode), "minor.tool."+extName), cmp.Or(strings.TrimSpace(b.ID), "ext."+extName+"."+sanitizeExtensionSlug(b.Action))
			bindings = append(bindings, b)
		}
	}
	var nouns []NounSchema
	for _, n := range env.Nouns {
		if strings.TrimSpace(n.Kind) != "" {
			n.Plural, n.MinorMode = cmp.Or(strings.TrimSpace(n.Plural), humanizeExtensionTitle(n.Kind)), cmp.Or(strings.TrimSpace(n.MinorMode), "minor."+n.Kind)
			nouns = append(nouns, n)
		}
	}

	return ExtensionSpec{
		ID:          ExtensionRecordID(extName),
		Name:        extName,
		Title:       title,
		Binary:      binName,
		Path:        strings.TrimSpace(binPath),
		Version:     strings.TrimSpace(env.Version),
		Description: strings.TrimSpace(env.Description),
		Enabled:     true,
		Status:      ExtensionStatusReady,
		ActionCount: len(actions),
		Actions:     actions,
		Pages:       pages,
		Bindings:    bindings,
		Nouns:       nouns,
	}, nil
}

func normalizeExtensionAction(extName string, act ExtensionActionSpec) (ExtensionActionSpec, bool) {
	id := strings.TrimSpace(act.ID)
	name := strings.TrimSpace(act.Name)
	noun := strings.TrimSpace(act.Noun)
	verb := strings.TrimSpace(act.Verb)

	if id == "" {
		switch {
		case noun != "" && verb != "":
			id = noun + "." + verb
		case name != "":
			if strings.Contains(name, ".") {
				id = name
			} else {
				id = extName + "." + name
			}
		case verb != "":
			id = extName + "." + verb
		default:
			return ExtensionActionSpec{}, false
		}
	} else if !strings.Contains(id, ".") {
		if name == "" {
			name = id
		}
		id = extName + "." + id
	}

	parts := strings.SplitN(id, ".", 2)
	if len(parts) == 2 {
		if noun == "" {
			noun = parts[0]
		}
		if verb == "" {
			verb = parts[1]
		}
	}
	if noun == "" {
		noun = extName
	}
	if verb == "" {
		verb = cmp.Or(name, id)
	}
	if name == "" {
		name = verb
	}

	title := strings.TrimSpace(act.Title)
	if title == "" {
		title = humanizeExtensionTitle(name)
	}

	return ExtensionActionSpec{
		ID:          id,
		Name:        name,
		Noun:        noun,
		Verb:        verb,
		Title:       title,
		Description: strings.TrimSpace(act.Description),
		Command:     strings.TrimSpace(act.Command),
		OutputMode:  NormalizeCLIActionOutputMode(act.OutputMode),
		Params:      withParamTypes(slices.Clone(act.Params)),
		Destructive: act.Destructive,
		Single:      act.Single,
		Sends:       act.Sends,
		Tags:        slices.Clone(act.Tags),
	}, true
}

func humanizeExtensionTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	})
	for i, part := range parts {
		if len(part) == 0 {
			continue
		}
		rs := []rune(strings.ToLower(part))
		rs[0] = unicode.ToUpper(rs[0])
		parts[i] = string(rs)
	}
	return strings.Join(parts, " ")
}

// extensionRecordEnabled is the enabled property of an extension or cli_action record: on
// unless it says otherwise, and never on for an archived one.
func extensionRecordEnabled(rec Record) bool {
	raw := rec.Props["enabled"]
	return (raw == nil || Truthy(raw)) && !rec.BoolProp("archived")
}

// extensionStatusOr is raw, or the status that follows from enabled when raw is blank.
func extensionStatusOr(raw string, enabled bool) string {
	if status := strings.TrimSpace(raw); status != "" {
		return status
	}
	if enabled {
		return ExtensionStatusReady
	}
	return ExtensionStatusDisabled
}

// ParseExtension converts a first-class kind="extension" record into an ExtensionSpec.
func ParseExtension(rec Record) ExtensionSpec {
	enabled := extensionRecordEnabled(rec)
	binary := strings.TrimSpace(rec.StringProp("binary"))
	name := strings.TrimSpace(rec.StringProp("name"))
	if name == "" {
		name = ExtensionNameFromBinary(cmp.Or(binary, rec.ID))
	}
	actions := parseJSONSliceProp[ExtensionActionSpec](rec.Props["actions"])
	return ExtensionSpec{
		ID:               cmp.Or(rec.ID, ExtensionRecordID(cmp.Or(name, binary))),
		Name:             name,
		Title:            cmp.Or(strings.TrimSpace(rec.StringProp("title")), humanizeExtensionTitle(name), rec.ID),
		Binary:           binary,
		Path:             strings.TrimSpace(rec.StringProp("path")),
		Version:          strings.TrimSpace(rec.StringProp("version")),
		Description:      strings.TrimSpace(rec.StringProp("description")),
		Enabled:          enabled,
		Status:           extensionStatusOr(rec.StringProp("status"), enabled),
		ActionCount:      cmp.Or(rec.IntProp("actionCount"), len(actions)),
		Actions:          actions,
		Pages:            parseJSONSliceProp[ExtensionPageSpec](rec.Props["pages"]),
		Bindings:         parseJSONSliceProp[ExtensionBindingSpec](rec.Props["bindings"]),
		Nouns:            parseJSONSliceProp[NounSchema](rec.Props["nouns"]),
		LastDiscoveredAt: strings.TrimSpace(rec.StringProp("lastDiscoveredAt")),
		LastError:        strings.TrimSpace(rec.StringProp("lastError")),
	}
}

// ToProps converts an ExtensionSpec into record properties for SQLite persistence.
func (s ExtensionSpec) ToProps() map[string]any {
	props := map[string]any{
		"title":       cmp.Or(strings.TrimSpace(s.Title), humanizeExtensionTitle(s.Name), s.Binary),
		"name":        s.Name,
		"binary":      s.Binary,
		"path":        s.Path,
		"version":     s.Version,
		"description": s.Description,
		"enabled":     s.Enabled,
		"status":      extensionStatusOr(s.Status, s.Enabled),
		"actionCount": cmp.Or(s.ActionCount, len(s.Actions)),
		"actions":     s.Actions,
		"lastError":   s.LastError,
	}
	if len(s.Pages) > 0 {
		props["pages"] = s.Pages
	}
	if len(s.Bindings) > 0 {
		props["bindings"] = s.Bindings
	}
	if len(s.Nouns) > 0 {
		props["nouns"] = s.Nouns
	}
	if s.LastDiscoveredAt != "" {
		props["lastDiscoveredAt"] = s.LastDiscoveredAt
	}
	return props
}

// ToCLIActionSpec projects one ExtensionActionSpec into a first-class CLIActionSpec
// linked back to its parent extension.
func (a ExtensionActionSpec) ToCLIActionSpec(ext ExtensionSpec) CLIActionSpec {
	cmd := strings.TrimSpace(a.Command)
	if cmd == "" {
		bin := cmp.Or(strings.TrimSpace(ext.Path), strings.TrimSpace(ext.Binary))
		verb := cmp.Or(strings.TrimSpace(a.Verb), strings.TrimSpace(a.Name), strings.TrimSpace(a.ID))
		if bin != "" && verb != "" {
			cmd = fmt.Sprintf("%s %s $args", bin, verb)
		}
	}
	return CLIActionSpec{
		ID:              CLIActionRecordID(a.ID),
		Title:           cmp.Or(strings.TrimSpace(a.Title), a.ID),
		ActionID:        a.ID,
		Command:         cmd,
		Description:     a.Description,
		ExtensionID:     ext.ID,
		ExtensionAction: cmp.Or(strings.TrimSpace(a.Verb), strings.TrimSpace(a.Name), a.ID),
		OutputMode:      NormalizeCLIActionOutputMode(a.OutputMode),
		Enabled:         ext.Enabled,
		Params:          slices.Clone(a.Params),
		Single:          a.Single,
		Sends:           a.Sends,
		Tags:            slices.Clone(a.Tags),
	}
}

// ParseCLIAction parses a first-class kind="cli_action" record into a normalized CLIActionSpec.
func ParseCLIAction(rec Record) CLIActionSpec {
	enabled := extensionRecordEnabled(rec)
	actionID := strings.TrimSpace(rec.StringProp("actionId"))
	if actionID == "" {
		actionID = strings.TrimSpace(rec.ID)
	}
	return CLIActionSpec{
		ID:              rec.ID,
		Title:           cmp.Or(strings.TrimSpace(rec.StringProp("title")), actionID, rec.ID),
		ActionID:        actionID,
		Command:         strings.TrimSpace(rec.StringProp("command")),
		Description:     strings.TrimSpace(rec.StringProp("description")),
		ExtensionID:     strings.TrimSpace(rec.StringProp("extensionId")),
		ExtensionAction: strings.TrimSpace(rec.StringProp("extensionAction")),
		Cwd:             strings.TrimSpace(rec.StringProp("cwd")),
		OutputMode:      NormalizeCLIActionOutputMode(rec.StringProp("outputMode")),
		Enabled:         enabled,
		TimeoutSeconds:  rec.IntProp("timeoutSeconds"),
		Params:          ParseCLIActionParams(rec.Props["params"]),
		Single:          rec.BoolProp("single"),
		Sends:           rec.BoolProp("sends"),
		Tags:            Strings(rec.Props["tags"]),
	}
}

// ToProps converts a CLIActionSpec into store record properties.
func (c CLIActionSpec) ToProps() map[string]any {
	props := map[string]any{
		"title":       cmp.Or(strings.TrimSpace(c.Title), c.ActionID, c.ID),
		"actionId":    c.ActionID,
		"command":     c.Command,
		"description": c.Description,
		"enabled":     c.Enabled,
		"outputMode":  NormalizeCLIActionOutputMode(c.OutputMode),
		"single":      c.Single,
		"sends":       c.Sends,
	}
	if c.ExtensionID != "" {
		props["extensionId"] = c.ExtensionID
	}
	if c.ExtensionAction != "" {
		props["extensionAction"] = c.ExtensionAction
	}
	if c.Cwd != "" {
		props["cwd"] = c.Cwd
	}
	if c.TimeoutSeconds > 0 {
		props["timeoutSeconds"] = c.TimeoutSeconds
	}
	if len(c.Params) > 0 {
		props["params"] = c.Params
	}
	if len(c.Tags) > 0 {
		props["tags"] = c.Tags
	}
	return props
}

// ToActionSpec projects a CLIActionSpec into a catalog.ActionSpec usable across
// CLI, MCP, Command Palette, and the typed form builder.
func (c CLIActionSpec) ToActionSpec() catalog.ActionSpec {
	id := cmp.Or(strings.TrimSpace(c.ActionID), strings.TrimSpace(c.ID))
	noun, verb := "cli_action", id
	if parts := strings.SplitN(id, ".", 2); len(parts) == 2 {
		noun, verb = parts[0], parts[1]
	}
	return catalog.ActionSpec{
		ID:          id,
		Noun:        noun,
		Verb:        verb,
		Title:       cmp.Or(strings.TrimSpace(c.Title), id),
		Description: cmp.Or(strings.TrimSpace(c.Description), "CLI action: "+c.Command),
		Tier:        "mid",
		Mode:        "normal",
		ShortLabel:  cmp.Or(strings.TrimSpace(c.Title), id),
		Params:      slices.Clone(c.Params),
		Single:      c.Single,
		Sends:       c.Sends,
	}
}

// ParseCLIActionParams decodes a `params` property (JSON string, []ParamSpec,
// []any, or shorthand map[name]type) into typed catalog.ParamSpecs.
func ParseCLIActionParams(raw any) []catalog.ParamSpec {
	if s, ok := raw.(string); ok {
		var decoded any
		if err := json.Unmarshal([]byte(s), &decoded); err != nil {
			return nil
		}
		raw = decoded
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return withParamTypes(parseJSONSliceProp[catalog.ParamSpec](raw))
	}
	out := make([]catalog.ParamSpec, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		typ, _ := m[k].(string)
		out = append(out, catalog.ParamSpec{Name: k, Type: strings.TrimSpace(typ)})
	}
	return withParamTypes(out)
}

// withParamTypes makes every param without a type a string, in place.
func withParamTypes(params []catalog.ParamSpec) []catalog.ParamSpec {
	for i := range params {
		if strings.TrimSpace(params[i].Type) == "" {
			params[i].Type = "string"
		}
	}
	return params
}

// parseJSONSliceProp decodes a list property: a []T, a JSON string, or loose JSON values.
func parseJSONSliceProp[T any](raw any) []T {
	if typed, ok := raw.([]T); ok {
		return slices.Clone(typed)
	}
	var b []byte
	if s, ok := raw.(string); ok {
		b = []byte(s)
	} else {
		b, _ = json.Marshal(raw) // on an error b is empty, which does not decode either
	}
	var out []T
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// ShellQuote wraps s as a single literal word for POSIX sh.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ExpandCLIActionCommand applies param defaults, validates required/enum constraints,
// and performs quote-aware, single-pass POSIX shell-quoted substitution of `${arg}`,
// `{{arg}}`, and `$arg` placeholders in template. Longest variable names are matched
// first so `$envName` is never clobbered by `$env`, unknown shell variables such as
// `$HOME` are left untouched, and substituted values cannot break out of shell quoting.
func ExpandCLIActionCommand(template string, params []catalog.ParamSpec, args map[string]any) (string, error) {
	template = strings.TrimSpace(template)
	if template == "" {
		return "", errors.New("cli_action command is required")
	}

	merged := make(map[string]any, len(params)+len(args))
	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		if p.Default != nil {
			merged[name] = p.Default
		}
	}
	for k, v := range args {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		merged[k] = v
	}

	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		val, present := merged[name]
		if !present || val == nil {
			if p.Required {
				return "", fmt.Errorf("missing required parameter %q", name)
			}
			continue
		}
		strVal := FormatValue(val)
		if p.Required && strings.TrimSpace(strVal) == "" {
			return "", fmt.Errorf("missing required parameter %q", name)
		}
		if len(p.Enum) > 0 && strings.TrimSpace(strVal) != "" && !slices.Contains(p.Enum, strVal) {
			return "", fmt.Errorf("invalid value %q for parameter %q (expected one of: %s)",
				strVal, name, strings.Join(p.Enum, ", "))
		}
	}

	// Build replacement keys sorted by descending length so longer variable names
	// (e.g. $branch_name) always match before shorter prefixes ($branch).
	keys := make([]string, 0, len(merged)+1)
	vals := make(map[string]string, len(merged)+1)
	for k, v := range merged {
		if strings.TrimSpace(k) == "" {
			continue
		}
		strVal := FormatValue(v)
		if strings.ContainsRune(strVal, '\x00') {
			return "", fmt.Errorf("parameter %q contains NUL byte", k)
		}
		keys = append(keys, k)
		vals[k] = strVal
	}
	if _, hasArgs := merged["args"]; !hasArgs &&
		(strings.Contains(template, "$args") || strings.Contains(template, "${args}") || strings.Contains(template, "{{args}}")) {
		b, _ := json.Marshal(merged)
		vals["args"] = string(b)
		keys = append(keys, "args")
	}

	if len(keys) == 0 {
		return template, nil
	}

	slices.SortFunc(keys, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})

	return expandCLIActionTemplate(template, keys, vals), nil
}

func expandCLIActionTemplate(template string, keys []string, vals map[string]string) string {
	const (
		quoteNone = iota
		quoteSingle
		quoteDouble
	)
	var out, dqBuf strings.Builder
	out.Grow(len(template) + 32)
	state := quoteNone
	dqHadPlaceholder := false

	for i := 0; i < len(template); {
		switch state {
		case quoteNone:
			ch := template[i]
			if ch == '\\' && i+1 < len(template) {
				out.WriteString(template[i : i+2])
				i += 2
				continue
			}
			if ch == '\'' {
				out.WriteByte('\'')
				state = quoteSingle
				i++
				continue
			}
			if ch == '"' {
				dqBuf.Reset()
				dqHadPlaceholder = false
				state = quoteDouble
				i++
				continue
			}
			if val, n, ok := matchCLIActionPlaceholder(template, i, keys, vals); ok {
				out.WriteString(ShellQuote(val))
				i += n
				continue
			}
			out.WriteByte(ch)
			i++

		case quoteSingle:
			if template[i] == '\'' {
				out.WriteByte('\'')
				state = quoteNone
				i++
				continue
			}
			if val, n, ok := matchCLIActionPlaceholder(template, i, keys, vals); ok {
				out.WriteString(strings.ReplaceAll(val, "'", `'\''`))
				i += n
				continue
			}
			out.WriteByte(template[i])
			i++

		case quoteDouble:
			ch := template[i]
			if ch == '\\' && i+1 < len(template) && isDoubleQuoteEscapable(template[i+1]) {
				dqBuf.WriteString(template[i : i+2])
				i += 2
				continue
			}
			if ch == '"' {
				if !dqHadPlaceholder || dqBuf.Len() > 0 {
					out.WriteByte('"')
					out.WriteString(dqBuf.String())
					out.WriteByte('"')
				}
				dqBuf.Reset()
				dqHadPlaceholder = false
				state = quoteNone
				i++
				continue
			}
			if val, n, ok := matchCLIActionPlaceholder(template, i, keys, vals); ok {
				if dqBuf.Len() > 0 {
					out.WriteByte('"')
					out.WriteString(dqBuf.String())
					out.WriteByte('"')
					dqBuf.Reset()
				}
				out.WriteString(ShellQuote(val))
				dqHadPlaceholder = true
				i += n
				continue
			}
			dqBuf.WriteByte(ch)
			i++
		}
	}
	if state == quoteDouble && (!dqHadPlaceholder || dqBuf.Len() > 0) {
		out.WriteByte('"')
		out.WriteString(dqBuf.String())
	}
	return out.String()
}

func matchCLIActionPlaceholder(template string, pos int, keys []string, vals map[string]string) (string, int, bool) {
	rest := template[pos:]
	if rest[0] == '$' {
		if len(rest) > 2 && rest[1] == '{' {
			if closeIdx := strings.IndexByte(rest[2:], '}'); closeIdx > 0 {
				name := rest[2 : 2+closeIdx]
				if val, ok := vals[name]; ok {
					return val, 2 + closeIdx + 1, true
				}
			}
			return "", 0, false
		}
		for _, k := range keys {
			if !strings.HasPrefix(rest[1:], k) {
				continue
			}
			end := 1 + len(k)
			if end < len(rest) && isShellIdentByte(rest[end]) {
				continue
			}
			return vals[k], end, true
		}
		return "", 0, false
	}
	if strings.HasPrefix(rest, "{{") {
		if closeIdx := strings.Index(rest[2:], "}}"); closeIdx > 0 {
			name := rest[2 : 2+closeIdx]
			if val, ok := vals[name]; ok {
				return val, 2 + closeIdx + 2, true
			}
		}
	}
	return "", 0, false
}

func isShellIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isDoubleQuoteEscapable(b byte) bool {
	return b == '"' || b == '$' || b == '`' || b == '\\' || b == '\n'
}
