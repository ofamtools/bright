package store

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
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

func readBuiltinFile(name string) builtinRecords {
	raw, err := builtinRecordFiles.ReadFile("builtin_records/" + name)
	if err != nil {
		panic(err)
	}
	one, probs := defs.DecodeStrict[builtinRecords](name, raw)
	if len(probs) > 0 {
		panic(fmt.Sprintf("%s: %s", name, probs[0].Message))
	}
	return one
}

// readBuiltinRecords returns fresh decoded values from every builtin_records/*.json file.
func readBuiltinRecords() builtinRecords {
	all := newBuiltinRecords()
	const folder = "builtin_records"
	entries, err := builtinRecordFiles.ReadDir(folder)
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		one := readBuiltinFile(e.Name())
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
	return all
}

func mergeInto[V any](all, more map[string]map[string]V) {
	for kind, values := range more {
		if all[kind] == nil {
			all[kind] = map[string]V{}
		}
		maps.Copy(all[kind], values)
	}
}

func nounsInFiles() []domain.NounSchema          { return readBuiltinRecords().Nouns }
func settingsInFiles() map[string]map[string]any { return readBuiltinRecords().Settings }
func fieldsInFiles() map[string][]map[string]any { return readBuiltinRecords().Fields }
func modesInFiles() map[string]map[string]any    { return readBuiltinRecords().Modes }
func themesInFiles() map[string]map[string]any   { return readBuiltinRecords().Themes }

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

// BuiltinSystemSource is a source as Mabuchii brings it, whatever the record says now.
func BuiltinSystemSource(id string) (domain.SystemSource, bool) {
	props, ok := readBuiltinFile("system.json").EnsureRecords[domain.SystemSourceKind][id]
	return domain.ParseSystemSource(domain.Record{Kind: domain.SystemSourceKind, ID: id, Props: props}), ok
}

// ensureRecordsInFiles ensures declarative default records that ship with Mabuchii exist.
func ensureRecordsInFiles(ctx context.Context, s *Store) error {
	now := time.Now()
	for kind, recs := range readBuiltinRecords().EnsureRecords {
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
	for kind, recs := range readBuiltinRecords().StarterRecords {
		for id, props := range recs {
			added, err := ensureCounted(ctx, s, kind, id, props)
			if err != nil {
				return created, err
			}
			if added {
				created++
			}
		}
	}
	return created, nil
}

// seedRecordsInFiles makes the one-time records of the files, each once in the life of a database.
func seedRecordsInFiles(ctx context.Context, s *Store) error {
	for kind, recs := range readBuiltinRecords().Records {
		for id, props := range recs {
			if err := fillTimes(props, time.Now()); err != nil {
				return fmt.Errorf("%s:%s: %w", kind, id, err)
			}
			_, err := ApplySeedBatchOnce(ctx, s, kind+"-"+id, fmt.Sprint(props["title"]), "1", func() (int, error) {
				added, err := ensureCounted(ctx, s, kind, id, props)
				if added {
					return 1, err
				}
				return 0, err
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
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
