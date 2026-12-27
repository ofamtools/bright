package harnesses

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"bright/internal/defs/fieldval"
)

//go:embed harnesses.json
var rawJSON []byte

// HookSpec describes where and how Bright installs hooks for a harness CLI.
type HookSpec struct {
	File    string   `json:"file"`
	Timeout int      `json:"timeout"`
	Events  []string `json:"events"`
	Named   bool     `json:"named,omitempty"`
}

// TranscriptSpec describes where a harness stores conversations and how session IDs are derived.
type TranscriptSpec struct {
	Files           string `json:"files"`
	SessionStrategy string `json:"sessionStrategy,omitempty"`
}

// Definition is the canonical embedded JSON specification for one CLI AI harness or shell.
// Shared across store seeding, mux spawning, setup hooks/skills, and transcript parsing.
type Definition struct {
	ID                string              `json:"id"`
	Title             string              `json:"title"`
	Binary            string              `json:"binary"`
	FallbackBinaries  []string            `json:"fallbackBinaries,omitempty"`
	Aliases           []string            `json:"aliases,omitempty"`
	Model             string              `json:"model,omitempty"`
	Effort            string              `json:"effort,omitempty"`
	Mode              string              `json:"mode,omitempty"`
	InteractiveArgs   string              `json:"interactiveArgs,omitempty"`
	BatchArgs         string              `json:"batchArgs,omitempty"`
	PromptFlag        string              `json:"promptFlag,omitempty"`
	ModelArgs         string              `json:"modelArgs,omitempty"`
	HelperModel       string              `json:"helperModel,omitempty"`
	AnswerArgs        string              `json:"answerArgs,omitempty"`
	Brand             string              `json:"brand,omitempty"`
	Online            string              `json:"online,omitempty"`
	ModelNames        string              `json:"modelNames,omitempty"`
	KeepsTypingAtWork bool                `json:"keepsTypingAtWork,omitempty"`
	Description       string              `json:"description,omitempty"`
	Runnable          bool                `json:"runnable,omitempty"`
	Hooks             *HookSpec           `json:"hooks,omitempty"`
	TranscriptFormat  *TranscriptSpec     `json:"transcriptFormat,omitempty"`
	SkillDirs         []string            `json:"skillDirs,omitempty"`
	InstructionFiles  []string            `json:"instructionFiles,omitempty"`
	ToolCategories    map[string][]string `json:"toolCategories,omitempty"`
}

type filePayload struct {
	Harnesses []Definition `json:"harnesses"`
}

var loaded = sync.OnceValue(func() []Definition {
	payload, probs := fieldval.DecodeStrict[filePayload]("harnesses.json", rawJSON)
	if len(probs) > 0 {
		panic(fmt.Sprintf("harnesses.json: %s", probs[0].Message))
	}
	return payload.Harnesses
})

func cloneDef(d Definition) Definition {
	d.FallbackBinaries = slices.Clone(d.FallbackBinaries)
	d.Aliases = slices.Clone(d.Aliases)
	d.SkillDirs = slices.Clone(d.SkillDirs)
	d.InstructionFiles = slices.Clone(d.InstructionFiles)
	if d.Hooks != nil {
		cp := *d.Hooks
		cp.Events = slices.Clone(cp.Events)
		d.Hooks = &cp
	}
	if d.TranscriptFormat != nil {
		cp := *d.TranscriptFormat
		d.TranscriptFormat = &cp
	}
	if d.ToolCategories != nil {
		tc := make(map[string][]string, len(d.ToolCategories))
		for k, v := range d.ToolCategories {
			tc[k] = slices.Clone(v)
		}
		d.ToolCategories = tc
	}
	return d
}

// All returns deep copies of every harness definition in canonical order.
func All() []Definition {
	src := loaded()
	out := make([]Definition, len(src))
	for i, d := range src {
		out[i] = cloneDef(d)
	}
	return out
}

// Runnable returns deep copies of every runnable harness definition (used by mux and store).
func Runnable() []Definition {
	var out []Definition
	for _, d := range loaded() {
		if d.Runnable {
			out = append(out, cloneDef(d))
		}
	}
	return out
}

// Lookup finds a harness definition by canonical ID or alias (case-insensitive).
func Lookup(name string) (Definition, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return Definition{}, false
	}
	for _, d := range loaded() {
		if d.ID == want || slices.Contains(d.Aliases, want) {
			return cloneDef(d), true
		}
	}
	return Definition{}, false
}

// ToolCategory reports whether toolName belongs to category on harnessID.
func ToolCategory(harnessID, category, toolName string) bool {
	for _, d := range loaded() {
		if d.ID == harnessID {
			return slices.Contains(d.ToolCategories[category], toolName)
		}
	}
	return false
}

// SkillDirs returns deduplicated harness skill directories in canonical order.
func SkillDirs() []string {
	var out []string
	for _, d := range loaded() {
		for _, dir := range d.SkillDirs {
			if !slices.Contains(out, dir) {
				out = append(out, dir)
			}
		}
	}
	return out
}

// InstructionFiles returns deduplicated harness instruction files in canonical order.
func InstructionFiles() []string {
	var out []string
	for _, d := range loaded() {
		for _, file := range d.InstructionFiles {
			if !slices.Contains(out, file) {
				out = append(out, file)
			}
		}
	}
	return out
}

// TranscriptFiles returns the transcript glob pattern for a harness ID or alias.
func TranscriptFiles(name string) string {
	if d, ok := Lookup(name); ok && d.TranscriptFormat != nil {
		return d.TranscriptFormat.Files
	}
	return ""
}

// SessionStrategy returns the session ID extraction strategy for a harness ID or alias.
func SessionStrategy(name string) string {
	if d, ok := Lookup(name); ok && d.TranscriptFormat != nil {
		return d.TranscriptFormat.SessionStrategy
	}
	return ""
}

// HookProps returns a JSON-friendly map representation of Hooks, or nil.
func (d Definition) HookProps() map[string]any {
	if d.Hooks == nil {
		return nil
	}
	m := map[string]any{
		"file":    d.Hooks.File,
		"timeout": d.Hooks.Timeout,
		"events":  slices.Clone(d.Hooks.Events),
	}
	if d.Hooks.Named {
		m["named"] = true
	}
	return m
}

// TranscriptProps returns a JSON-friendly map representation of TranscriptFormat, or nil.
func (d Definition) TranscriptProps() map[string]any {
	if d.TranscriptFormat == nil {
		return nil
	}
	m := map[string]any{
		"files": d.TranscriptFormat.Files,
	}
	if d.TranscriptFormat.SessionStrategy != "" {
		m["sessionStrategy"] = d.TranscriptFormat.SessionStrategy
	}
	return m
}

// ToolCategoryProps returns a JSON-friendly clone of ToolCategories, or nil.
func (d Definition) ToolCategoryProps() map[string][]string {
	if len(d.ToolCategories) == 0 {
		return nil
	}
	out := make(map[string][]string, len(d.ToolCategories))
	for k, v := range d.ToolCategories {
		out[k] = slices.Clone(v)
	}
	return maps.Clone(out)
}
