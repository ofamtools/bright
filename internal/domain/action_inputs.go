package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/catalog"
)

// Prompt kinds returned by MissingRequiredInputs for declarative action auto-prompting.
const (
	InputPromptRefPicker  = "ref_picker"
	InputPromptEnumPicker = "enum_picker"
	InputPromptBoolPicker = "bool_picker"
	InputPromptTextInput  = "text_input"
)

// ActionInputPrompt describes a single missing required input for an action
// along with the classified UI prompt widget required to collect it.
type ActionInputPrompt struct {
	Name           string   `json:"name"`
	Label          string   `json:"label"`
	Description    string   `json:"description,omitempty"`
	Type           string   `json:"type"`
	PromptKind     string   `json:"promptKind"`
	TargetKind     string   `json:"targetKind,omitempty"`
	TargetKindFrom string   `json:"targetKindFrom,omitempty"`
	Options        []string `json:"options,omitempty"`
	Default        any      `json:"default,omitempty"`
	AllowNew       bool     `json:"allowNew,omitempty"`
	Multiple       bool     `json:"multiple,omitempty"`
	Required       bool     `json:"required"`
}

// MissingRequiredInputs inspects spec.Params (plus any explicit declarative `inputs`
// attached to args) and returns every missing required input in declaration order,
// classified into ref_picker, enum_picker, bool_picker, or text_input.
// Explicit declarative `inputs` can declare additional required inputs or enrich/override
// a matching ParamSpec (for example adding enum options or making an optional param required).
func MissingRequiredInputs(spec catalog.ActionSpec, args map[string]any) []ActionInputPrompt {
	var declList []ActionInputPrompt
	declByName := map[string]ActionInputPrompt{}
	if args != nil {
		if rawInputs, ok := args["inputs"]; ok && rawInputs != nil {
			declList = parseDeclarativeActionInputs(rawInputs)
			for _, d := range declList {
				if name := strings.TrimSpace(d.Name); name != "" {
					declByName[name] = d
				}
			}
		}
	}

	var missing []ActionInputPrompt
	seen := make(map[string]bool, len(spec.Params)+len(declList))

	for _, p := range spec.Params {
		name := strings.TrimSpace(p.Name)
		if name == "" || seen[name] {
			continue
		}
		if decl, hasDecl := declByName[name]; hasDecl {
			seen[name] = true
			merged := mergeParamWithDeclarative(p, decl)
			if !merged.Required || actionInputValuePresent(merged.Type, args, name) {
				continue
			}
			missing = append(missing, finalizeDeclarativePrompt(merged, args))
			continue
		}
		seen[name] = true
		if !p.Required {
			continue
		}
		if actionInputValuePresent(p.Type, args, name) {
			continue
		}
		missing = append(missing, ClassifyActionInputPrompt(p, args))
	}

	for _, decl := range declList {
		name := strings.TrimSpace(decl.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if !decl.Required {
			continue
		}
		if actionInputValuePresent(decl.Type, args, name) {
			continue
		}
		missing = append(missing, finalizeDeclarativePrompt(decl, args))
	}

	return missing
}

func mergeParamWithDeclarative(p catalog.ParamSpec, decl ActionInputPrompt) ActionInputPrompt {
	out := ActionInputPrompt{
		Name:           p.Name,
		Label:          decl.Label,
		Description:    decl.Description,
		Type:           decl.Type,
		TargetKind:     decl.TargetKind,
		TargetKindFrom: decl.TargetKindFrom,
		Options:        decl.Options,
		Default:        decl.Default,
		AllowNew:       decl.AllowNew || p.AllowNew,
		Multiple:       decl.Multiple || p.Multiple,
		Required:       decl.Required,
	}
	if strings.TrimSpace(out.Description) == "" {
		out.Description = strings.TrimSpace(p.Description)
	}
	if strings.TrimSpace(out.Type) == "" {
		out.Type = strings.TrimSpace(p.Type)
	}
	if strings.TrimSpace(out.TargetKind) == "" {
		out.TargetKind = strings.TrimSpace(p.TargetKind)
	}
	if strings.TrimSpace(out.TargetKindFrom) == "" {
		out.TargetKindFrom = strings.TrimSpace(p.TargetKindFrom)
	}
	if len(out.Options) == 0 && len(p.Enum) > 0 {
		out.Options = slices.Clone(p.Enum)
	}
	if out.Default == nil {
		out.Default = p.Default
	}
	return out
}

// ClassifyActionInputPrompt classifies a catalog.ParamSpec into an ActionInputPrompt
// using the current args map to resolve any dynamic TargetKindFrom reference.
func ClassifyActionInputPrompt(p catalog.ParamSpec, args map[string]any) ActionInputPrompt {
	typ := strings.ToLower(strings.TrimSpace(p.Type))
	if typ == "" {
		typ = "string"
	}
	targetKind := strings.TrimSpace(p.TargetKind)
	if targetKind == "" && strings.TrimSpace(p.TargetKindFrom) != "" && args != nil {
		targetKind = strings.TrimSpace(FormatValue(args[p.TargetKindFrom]))
	}
	options := slices.Clone(p.Enum)

	return ActionInputPrompt{
		Name:           p.Name,
		Label:          humanizeActionInputLabel(p.Name),
		Description:    strings.TrimSpace(p.Description),
		Type:           typ,
		PromptKind:     classifyPromptKind(typ, options),
		TargetKind:     targetKind,
		TargetKindFrom: strings.TrimSpace(p.TargetKindFrom),
		Options:        options,
		Default:        p.Default,
		AllowNew:       p.AllowNew,
		Multiple:       p.Multiple,
		Required:       p.Required,
	}
}

func classifyPromptKind(typ string, options []string) string {
	switch {
	case typ == "ref":
		return InputPromptRefPicker
	case len(options) > 0:
		return InputPromptEnumPicker
	case typ == "bool":
		return InputPromptBoolPicker
	default:
		return InputPromptTextInput
	}
}

func finalizeDeclarativePrompt(p ActionInputPrompt, args map[string]any) ActionInputPrompt {
	typ := strings.ToLower(strings.TrimSpace(p.Type))
	if typ == "" {
		typ = "string"
	}
	p.Type = typ
	if strings.TrimSpace(p.Label) == "" {
		p.Label = humanizeActionInputLabel(p.Name)
	}
	if strings.TrimSpace(p.TargetKind) == "" && strings.TrimSpace(p.TargetKindFrom) != "" && args != nil {
		p.TargetKind = strings.TrimSpace(FormatValue(args[p.TargetKindFrom]))
	}
	p.PromptKind = classifyPromptKind(typ, p.Options)
	return p
}

func actionInputValuePresent(paramType string, args map[string]any, name string) bool {
	if args == nil {
		return false
	}
	val, exists := args[name]
	if !exists || val == nil {
		return false
	}
	typ := strings.ToLower(strings.TrimSpace(paramType))
	switch v := val.(type) {
	case bool:
		return true
	case int, int64, float64:
		return true
	case string:
		return strings.TrimSpace(v) != ""
	case []string:
		return len(v) > 0
	case []any:
		return len(v) > 0
	default:
		if typ == "bool" {
			return true
		}
		return strings.TrimSpace(FormatValue(val)) != ""
	}
}

func parseDeclarativeActionInputs(raw any) []ActionInputPrompt {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []ActionInputPrompt:
		out := make([]ActionInputPrompt, len(v))
		copy(out, v)
		return out
	case []catalog.ParamSpec:
		out := make([]ActionInputPrompt, 0, len(v))
		for _, p := range v {
			out = append(out, ActionInputPrompt{
				Name:           p.Name,
				Description:    p.Description,
				Type:           p.Type,
				TargetKind:     p.TargetKind,
				TargetKindFrom: p.TargetKindFrom,
				Options:        slices.Clone(p.Enum),
				Default:        p.Default,
				AllowNew:       p.AllowNew,
				Multiple:       p.Multiple,
				Required:       p.Required,
			})
		}
		return out
	}

	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var decoded any
		if err := json.Unmarshal([]byte(s), &decoded); err != nil {
			return nil
		}
		raw = decoded
	}

	rawBytes, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var items []map[string]any
	if err := json.Unmarshal(rawBytes, &items); err != nil {
		return nil
	}

	out := make([]ActionInputPrompt, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(FormatValue(item["name"]))
		if name == "" {
			continue
		}
		req := true
		if rawReq, exists := item["required"]; exists && rawReq != nil {
			req = Truthy(rawReq)
		}
		opts := Strings(item["options"])
		if len(opts) == 0 {
			opts = Strings(item["enum"])
		}
		out = append(out, ActionInputPrompt{
			Name:           name,
			Label:          strings.TrimSpace(FormatValue(item["label"])),
			Description:    strings.TrimSpace(FormatValue(item["description"])),
			Type:           strings.TrimSpace(FormatValue(item["type"])),
			TargetKind:     strings.TrimSpace(FormatValue(item["targetKind"])),
			TargetKindFrom: strings.TrimSpace(FormatValue(item["targetKindFrom"])),
			Options:        opts,
			Default:        item["default"],
			AllowNew:       Truthy(item["allowNew"]),
			Multiple:       Truthy(item["multiple"]),
			Required:       req,
		})
	}
	return out
}

func humanizeActionInputLabel(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var words []string
	var cur []rune
	runes := []rune(name)
	for i, r := range runes {
		if r == '_' || r == '-' || r == '.' {
			if len(cur) > 0 {
				words = append(words, string(cur))
				cur = cur[:0]
			}
			continue
		}
		if i > 0 && unicode.IsUpper(r) && len(cur) > 0 && !unicode.IsUpper(runes[i-1]) {
			words = append(words, string(cur))
			cur = cur[:0]
		}
		cur = append(cur, r)
	}
	if len(cur) > 0 {
		words = append(words, string(cur))
	}
	for i, w := range words {
		if strings.EqualFold(w, "id") {
			words[i] = "ID"
		} else if len(w) > 0 {
			wr := []rune(strings.ToLower(w))
			wr[0] = unicode.ToUpper(wr[0])
			words[i] = string(wr)
		}
	}
	return strings.Join(words, " ")
}

// HumanName is a field name such as projectId as people read it: "Project ID".
func HumanName(name string) string { return humanizeActionInputLabel(name) }
