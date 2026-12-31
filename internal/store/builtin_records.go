package store

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/defs"
	"ofam.dev/mabuchii/internal/domain"
)

// Exported built-in setting and theme identifiers backed by builtin_records/*.json.
const (
	FilesTrackMarksSetting        = "files.track_marks"
	SettingChecklistsSplit        = "ui.checklists_split"
	SettingPromptLaunchPicker     = "ui.prompt_launch_picker"
	SettingFeedPromptLaunchPicker = "ui.feed_prompt_launch_picker"
	ActionsShowRelatedSetting     = "ui.actions_show_related"
	GitTrackSetting               = "git.track_repos"
	GitIgnoreSetting              = "git.ignore_paths"
	GitProjectSetting             = "git.create_projects"
	QueueTheme                    = "waiting-messages"
	SettingPaneNoiseFreeDefault   = "ui.pane_noise_free_default"
	SettingPaneNoiseFreePrompts   = "ui.pane_noise_free_prompts"
	SettingPaneNoiseFreeResponses = "ui.pane_noise_free_responses"
	SettingPaneNoiseFreeArtifacts = "ui.pane_noise_free_artifacts"
	SettingPaneNoiseFreeTools     = "ui.pane_noise_free_tools"
	SettingPaneNoiseFreeThinking  = "ui.pane_noise_free_thinking"
	SettingPaneNoiseFreeInputRows = "ui.pane_noise_free_input_rows"
	DataQueryBarSetting           = "ui.data_query_bar"
	TableAutoExpandColSetting     = "ui.table_auto_expand_col"
	ConfigCellFocusSetting        = "ui.config_cell_focus"
	PageMinorModesSetting         = "ui.page_minor_modes"
)

// Nouns, settings, modes, themes, and extra fields that come with Mabuchii, as data.
// Every embedded JSON file is decoded strictly via defs.DecodeStrict (DisallowUnknownFields).
//
//go:embed builtin_records/*.json
var builtinRecordFiles embed.FS

type builtinRecords struct {
	Settings       map[string]map[string]any                 `json:"settings"`
	Nouns          []domain.NounSchema                       `json:"nouns"`
	Fields         map[string][]map[string]any               `json:"fields"`
	Modes          map[string]map[string]any                 `json:"modes"`
	Themes         map[string]map[string]any                 `json:"themes"`
	EnsureRecords  map[string]map[string]map[string]any      `json:"ensureRecords"`
	Records        map[string]map[string]map[string]any      `json:"records"`
	StarterRecords map[string]map[string]map[string]any      `json:"starterRecords"`
	Types          map[string]map[string]domain.PropertyType `json:"types"`
}

func newBuiltinRecords() builtinRecords {
	return builtinRecords{
		Settings:       map[string]map[string]any{},
		Fields:         map[string][]map[string]any{},
		Modes:          map[string]map[string]any{},
		Themes:         map[string]map[string]any{},
		EnsureRecords:  map[string]map[string]map[string]any{},
		Records:        map[string]map[string]map[string]any{},
		StarterRecords: map[string]map[string]map[string]any{},
		Types:          map[string]map[string]domain.PropertyType{},
	}
}

type builtinRecordsCache struct {
	byFile map[string]builtinRecords
	all    builtinRecords
}

var cachedBuiltins = sync.OnceValue(func() builtinRecordsCache {
	const folder = "builtin_records"
	entries, err := builtinRecordFiles.ReadDir(folder)
	if err != nil {
		panic(err)
	}
	byFile := make(map[string]builtinRecords, len(entries))
	all := newBuiltinRecords()
	for _, e := range entries {
		name := e.Name()
		raw, err := builtinRecordFiles.ReadFile(folder + "/" + name)
		if err != nil {
			panic(err)
		}
		one, probs := defs.DecodeStrict[builtinRecords](name, raw)
		if len(probs) > 0 {
			panic(fmt.Sprintf("%s: %s", name, probs[0].Message))
		}
		byFile[name] = one
		maps.Copy(all.Settings, one.Settings)
		all.Nouns = append(all.Nouns, one.Nouns...)
		for kind, fields := range one.Fields {
			all.Fields[kind] = append(all.Fields[kind], fields...)
		}
		maps.Copy(all.Modes, one.Modes)
		maps.Copy(all.Themes, one.Themes)
		mergeInto(all.EnsureRecords, one.EnsureRecords)
		mergeInto(all.Records, one.Records)
		mergeInto(all.StarterRecords, one.StarterRecords)
		mergeInto(all.Types, one.Types)
	}
	return builtinRecordsCache{byFile: byFile, all: all}
})

func cloneJSONValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneJSONValue(item)
		}
		return out
	default:
		return v
	}
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneJSONValue(v)
	}
	return out
}

func cloneRecordMaps(src map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(src))
	for id, props := range src {
		out[id] = cloneAnyMap(props)
	}
	return out
}

func cloneKindRecordMaps(src map[string]map[string]map[string]any) map[string]map[string]map[string]any {
	out := make(map[string]map[string]map[string]any, len(src))
	for kind, recs := range src {
		out[kind] = cloneRecordMaps(recs)
	}
	return out
}

func cloneFieldMaps(src map[string][]map[string]any) map[string][]map[string]any {
	out := make(map[string][]map[string]any, len(src))
	for kind, items := range src {
		copied := make([]map[string]any, len(items))
		for i, item := range items {
			copied[i] = cloneAnyMap(item)
		}
		out[kind] = copied
	}
	return out
}

func cloneNounSchemas(src []domain.NounSchema) []domain.NounSchema {
	out := make([]domain.NounSchema, len(src))
	for i, n := range src {
		out[i] = cloneNounSchema(n)
	}
	return out
}

func cloneTypeMaps(src map[string]map[string]domain.PropertyType) map[string]map[string]domain.PropertyType {
	out := make(map[string]map[string]domain.PropertyType, len(src))
	for kind, types := range src {
		out[kind] = maps.Clone(types)
	}
	return out
}

func cloneBuiltinRecords(src builtinRecords) builtinRecords {
	return builtinRecords{
		Settings:       cloneRecordMaps(src.Settings),
		Nouns:          cloneNounSchemas(src.Nouns),
		Fields:         cloneFieldMaps(src.Fields),
		Modes:          cloneRecordMaps(src.Modes),
		Themes:         cloneRecordMaps(src.Themes),
		EnsureRecords:  cloneKindRecordMaps(src.EnsureRecords),
		Records:        cloneKindRecordMaps(src.Records),
		StarterRecords: cloneKindRecordMaps(src.StarterRecords),
		Types:          cloneTypeMaps(src.Types),
	}
}

func readBuiltinFile(name string) builtinRecords {
	one, ok := cachedBuiltins().byFile[name]
	if !ok {
		if _, err := builtinRecordFiles.ReadFile("builtin_records/" + name); err != nil {
			panic(err)
		}
	}
	return cloneBuiltinRecords(one)
}

// readBuiltinRecords returns fresh cloned values from every builtin_records/*.json file.
func readBuiltinRecords() builtinRecords {
	return cloneBuiltinRecords(cachedBuiltins().all)
}

func mergeInto[V any](all, more map[string]map[string]V) {
	for kind, values := range more {
		if all[kind] == nil {
			all[kind] = map[string]V{}
		}
		maps.Copy(all[kind], values)
	}
}

func nounsInFiles() []domain.NounSchema { return cloneNounSchemas(cachedBuiltins().all.Nouns) }
func settingsInFiles() map[string]map[string]any {
	return cloneRecordMaps(cachedBuiltins().all.Settings)
}
func fieldsInFiles() map[string][]map[string]any { return cloneFieldMaps(cachedBuiltins().all.Fields) }
func modesInFiles() map[string]map[string]any    { return cloneRecordMaps(cachedBuiltins().all.Modes) }
func themesInFiles() map[string]map[string]any   { return cloneRecordMaps(cachedBuiltins().all.Themes) }

func nounInFiles(kind string) domain.NounSchema {
	for _, n := range nounsInFiles() {
		if n.Kind == kind {
			return n
		}
	}
	panic("missing builtin noun " + kind)
}

func propSpecsFromFields(fields map[string][]map[string]any) map[string][]domain.PropertySpec {
	out := make(map[string][]domain.PropertySpec, len(fields))
	for kind, items := range fields {
		raw, err := json.Marshal(items)
		if err != nil {
			panic(err)
		}
		var specs []domain.PropertySpec
		if err := json.Unmarshal(raw, &specs); err != nil {
			panic(err)
		}
		out[kind] = specs
	}
	return out
}

var builtinNounDefaults = sync.OnceValue(func() map[string]domain.NounSchema {
	all := readBuiltinRecords()
	out := make(map[string]domain.NounSchema, len(all.Nouns)+len(sideNouns)+2)
	add := func(n domain.NounSchema) {
		if n.Kind == "" {
			return
		}
		if _, exists := out[n.Kind]; exists {
			return
		}
		if n.ShowView != "" {
			if n.Views == nil {
				n.Views = map[string]string{}
			}
			if strings.TrimSpace(n.Views["show"]) == "" {
				n.Views["show"] = n.ShowView
			}
		} else if n.Views != nil && strings.TrimSpace(n.Views["show"]) != "" {
			n.ShowView = strings.TrimSpace(n.Views["show"])
		}
		n.LabelProp = n.EffectiveLabelProp()
		out[n.Kind] = n
	}
	for _, n := range all.Nouns {
		add(n)
	}
	add(checkInNoun())
	add(dataVersionNoun())
	for _, v := range sideNouns {
		add(v.schema())
	}
	for kind, extra := range propSpecsFromFields(all.Fields) {
		n, ok := out[kind]
		if !ok {
			continue
		}
		for _, spec := range extra {
			if _, has := n.PropertySpec(spec.Name); !has {
				n.Properties = append(n.Properties, spec)
			}
		}
		out[kind] = n
	}
	return out
})

func clonePropertySpec(p domain.PropertySpec) domain.PropertySpec {
	p.Options = slices.Clone(p.Options)
	p.Suggestions = slices.Clone(p.Suggestions)
	p.Default = cloneJSONValue(p.Default)
	if len(p.FieldVisibility) > 0 {
		vis := make([]map[string]any, len(p.FieldVisibility))
		for i, m := range p.FieldVisibility {
			vis[i] = cloneAnyMap(m)
		}
		p.FieldVisibility = vis
	}
	return p
}

func cloneNounSchema(n domain.NounSchema) domain.NounSchema {
	n.Also = slices.Clone(n.Also)
	n.Columns = slices.Clone(n.Columns)
	n.Views = maps.Clone(n.Views)
	if len(n.Properties) > 0 {
		props := make([]domain.PropertySpec, len(n.Properties))
		for i, p := range n.Properties {
			props[i] = clonePropertySpec(p)
		}
		n.Properties = props
	}
	return n
}

func mergePropertySpec(cur, base domain.PropertySpec) domain.PropertySpec {
	cur.Type = cmp.Or(cur.Type, base.Type)
	cur.Label = cmp.Or(cur.Label, base.Label)
	cur.Description = cmp.Or(cur.Description, base.Description)
	cur.TargetKind = cmp.Or(cur.TargetKind, base.TargetKind)
	cur.History = cmp.Or(cur.History, base.History)
	cur.ListOf = cmp.Or(cur.ListOf, base.ListOf)
	cur.ValueOf = cmp.Or(cur.ValueOf, base.ValueOf)
	cur.Unit = cmp.Or(cur.Unit, base.Unit)
	if len(cur.Options) == 0 && len(base.Options) > 0 {
		cur.Options = slices.Clone(base.Options)
	}
	if len(cur.Suggestions) == 0 && len(base.Suggestions) > 0 {
		cur.Suggestions = slices.Clone(base.Suggestions)
	}
	if cur.Default == nil && base.Default != nil {
		cur.Default = base.Default
	}
	if cur.Min == nil && base.Min != nil {
		cur.Min = base.Min
	}
	if cur.Max == nil && base.Max != nil {
		cur.Max = base.Max
	}
	if cur.InlineTags == nil && base.InlineTags != nil {
		cur.InlineTags = base.InlineTags
	}
	if len(cur.FieldVisibility) == 0 && len(base.FieldVisibility) > 0 {
		cur.FieldVisibility = clonePropertySpec(base).FieldVisibility
	}
	return cur
}

// BuiltinNounSchema returns a fresh copy of the built-in NounSchema default for kind.
func BuiltinNounSchema(kind string) (domain.NounSchema, bool) {
	n, ok := builtinNounDefaults()[strings.TrimSpace(kind)]
	if !ok {
		return domain.NounSchema{}, false
	}
	return cloneNounSchema(n), true
}

// MergeBuiltinNounSchema layers built-in defaults from builtin_records/ under a persisted
// `noun` record so older databases seamlessly inherit newly added built-in properties and
// defaults while preserving every persisted user override.
func MergeBuiltinNounSchema(noun domain.Record) domain.NounSchema {
	ns := noun.NounSchema()
	base, ok := BuiltinNounSchema(noun.ID)
	if !ok {
		return ns
	}
	if strings.TrimSpace(noun.StringProp("plural")) == "" && base.Plural != "" {
		ns.Plural = base.Plural
	}
	if strings.TrimSpace(noun.StringProp("icon")) == "" && base.Icon != "" {
		ns.Icon = base.Icon
	}
	if strings.TrimSpace(noun.StringProp("color")) == "" && base.Color != "" {
		ns.Color = base.Color
	}
	if strings.TrimSpace(noun.StringProp("description")) == "" && base.Description != "" {
		ns.Description = base.Description
	}
	if strings.TrimSpace(noun.StringProp("labelProp")) == "" && base.LabelProp != "" {
		ns.LabelProp = base.LabelProp
	}
	if strings.TrimSpace(noun.StringProp("copyProp")) == "" && base.CopyProp != "" {
		ns.CopyProp = base.CopyProp
	}
	if strings.TrimSpace(noun.StringProp("minorMode")) == "" && base.MinorMode != "" {
		ns.MinorMode = base.MinorMode
	}
	if strings.TrimSpace(noun.StringProp("parentProp")) == "" && base.ParentProp != "" {
		ns.ParentProp = base.ParentProp
	}
	if strings.TrimSpace(noun.StringProp(domain.OpensOnProp)) == "" && base.OpensOn != "" {
		ns.OpensOn = base.OpensOn
	}
	if strings.TrimSpace(noun.StringProp(domain.ShowInDotBarProp)) == "" && base.ShowInDotBar != "" {
		ns.ShowInDotBar = base.ShowInDotBar
	}
	if raw, exists := noun.Props["also"]; (!exists || raw == nil) && len(base.Also) > 0 {
		ns.Also = slices.Clone(base.Also)
	}
	if raw, exists := noun.Props["columns"]; (!exists || raw == nil) && len(ns.Columns) == 0 && len(base.Columns) > 0 {
		ns.Columns = slices.Clone(base.Columns)
	}
	if ns.ShowView == "" && base.ShowView != "" {
		ns.ShowView = base.ShowView
	}
	if len(base.Views) > 0 {
		if ns.Views == nil {
			ns.Views = map[string]string{}
		}
		for k, v := range base.Views {
			if strings.TrimSpace(ns.Views[k]) == "" && strings.TrimSpace(v) != "" {
				ns.Views[k] = v
			}
		}
	}
	if ns.Views != nil && strings.TrimSpace(ns.Views["show"]) != "" {
		if ns.ShowView == "" {
			ns.ShowView = strings.TrimSpace(ns.Views["show"])
		}
	} else if ns.ShowView != "" {
		if ns.Views == nil {
			ns.Views = map[string]string{}
		}
		ns.Views["show"] = ns.ShowView
	}
	baseByName := make(map[string]domain.PropertySpec, len(base.Properties))
	for _, bp := range base.Properties {
		baseByName[bp.Name] = bp
	}
	seen := make(map[string]bool, len(ns.Properties)+len(base.Properties))
	mergedProps := make([]domain.PropertySpec, 0, len(ns.Properties)+len(base.Properties))
	for _, p := range ns.Properties {
		if bp, found := baseByName[p.Name]; found {
			p = mergePropertySpec(p, bp)
		}
		seen[p.Name] = true
		mergedProps = append(mergedProps, p)
	}
	for _, bp := range base.Properties {
		if !seen[bp.Name] {
			seen[bp.Name] = true
			mergedProps = append(mergedProps, clonePropertySpec(bp))
		}
	}
	ns.Properties = mergedProps
	ns.LabelProp = ns.EffectiveLabelProp()
	return ns
}

// BuiltinSystemSource is a source as Mabuchii brings it, whatever the record says now.
func BuiltinSystemSource(id string) (domain.SystemSource, bool) {
	props, ok := cachedBuiltins().byFile["system.json"].EnsureRecords[domain.SystemSourceKind][id]
	return domain.ParseSystemSource(domain.Record{Kind: domain.SystemSourceKind, ID: id, Props: cloneAnyMap(props)}), ok
}

// ensureRecordsInFiles ensures declarative default records that ship with Mabuchii exist.
func ensureRecordsInFiles(ctx context.Context, s *Store) error {
	now := time.Now()
	for kind, recs := range cloneKindRecordMaps(cachedBuiltins().all.EnsureRecords) {
		items := make([]seedItem, 0, len(recs))
		for id, props := range recs {
			if err := fillTimes(props, now); err != nil {
				return fmt.Errorf("%s:%s: %w", kind, id, err)
			}
			items = append(items, seedItem{id: id, props: props})
		}
		if err := s.ensureBulk(ctx, kind, items); err != nil {
			return err
		}
	}
	return nil
}

// seedStarterRecordsInFiles creates one-time starter records tracked under starter-defaults-v1.
func seedStarterRecordsInFiles(ctx context.Context, s *Store) (int, error) {
	created := 0
	for kind, recs := range cloneKindRecordMaps(cachedBuiltins().all.StarterRecords) {
		items := make([]seedItem, 0, len(recs))
		for id, props := range recs {
			items = append(items, seedItem{id: id, props: props})
		}
		n, err := s.ensureBulkCounted(ctx, kind, items)
		created += n
		if err != nil {
			return created, err
		}
	}
	return created, nil
}

// seedRecordsInFiles makes the one-time records of the files, each once in the life of a database.
func seedRecordsInFiles(ctx context.Context, s *Store) error {
	existingSeeds, err := s.existingIDs(ctx, "seed")
	if err != nil {
		return err
	}
	now := time.Now()
	appliedAt := now.UTC().Format(time.RFC3339)
	markers := make([]seedItem, 0)
	for kind, recs := range cloneKindRecordMaps(cachedBuiltins().all.Records) {
		pending := make([]seedItem, 0)
		for id, props := range recs {
			markerID := kind + "-" + id
			if existingSeeds[markerID] {
				continue
			}
			if err := fillTimes(props, now); err != nil {
				return fmt.Errorf("%s:%s: %w", kind, id, err)
			}
			pending = append(pending, seedItem{id: id, props: props})
		}
		if len(pending) == 0 {
			continue
		}
		existingKind, err := s.existingIDs(ctx, kind)
		if err != nil {
			return err
		}
		toCreate := make([]seedItem, 0, len(pending))
		for _, item := range pending {
			appliedCount := 0
			if !existingKind[item.id] {
				appliedCount = 1
				toCreate = append(toCreate, item)
			}
			markerID := kind + "-" + item.id
			title := strings.TrimSpace(cmp.Or(domain.FormatValue(item.props["title"]), domain.FormatValue(item.props["name"])))
			if title == "" {
				title = markerID
			}
			markers = append(markers, seedItem{
				id: markerID,
				props: map[string]any{
					"title":        title,
					"version":      "1",
					"appliedAt":    appliedAt,
					"appliedCount": appliedCount,
				},
			})
		}
		if err := s.ensureBulk(ctx, kind, toCreate); err != nil {
			return err
		}
	}
	return s.ensureBulk(ctx, "seed", markers)
}

func fillTimes(props map[string]any, now time.Time) error {
	for name, value := range props {
		text, _ := value.(string)
		wait, found := strings.CutPrefix(text, "{{in ")
		if !found {
			continue
		}
		d, err := time.ParseDuration(strings.TrimSuffix(wait, "}}"))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		props[name] = now.UTC().Add(d).Format(time.RFC3339)
	}
	return nil
}

// validateBuiltinNounsWithDefs loads all builtin nouns into defs.Registry
// to validate strict schema & property consistency through the 8-method Definitions facade.
func validateBuiltinNounsWithDefs(ctx context.Context) (*defs.Registry, []defs.Problem) {
	reg := defs.New()
	allNouns := slices.Concat(nounsInFiles(), []domain.NounSchema{checkInNoun(), dataVersionNoun()})
	layer := defs.Layer{Origin: defs.OriginBuiltin, File: "builtin_records"}
	for _, n := range allNouns {
		nd := defs.NounDef{Kind: n.Kind, Title: n.Plural, Icon: n.Icon, Tone: n.Color}
		for _, p := range n.Properties {
			dp := defs.Property{Name: p.Name, Title: p.Label, Help: p.Description, Type: string(p.Type)}
			if p.TargetKind != "" {
				dp.RefKinds = []string{p.TargetKind}
			}
			for _, opt := range p.Options {
				dp.Options = append(dp.Options, defs.Option{ID: opt})
			}
			nd.Properties = append(nd.Properties, dp)
		}
		layer.Nouns = append(layer.Nouns, nd)
	}
	_, probs := reg.Load(ctx, layer)
	return reg, probs
}
