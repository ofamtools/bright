package domain

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/o-tui/codeform"
)

// CodedFormKind is the first-class inspectable noun storing configurable coded forms.
const CodedFormKind = "coded_form"

// Settings controlling coded forms (opt-out + 3-Bucket behavioral knobs).
const (
	DashboardOmniCodedFormsSetting = "ui.dashboard_omni_coded_forms"
	CodedFormsAutoInferSetting     = "ui.coded_forms_auto_infer"
	CodedFormsMatchMarginSetting   = "ui.coded_forms_match_margin"
)

// CodedFormSpec converts a stored `coded_form` Record into a pure codeform.Spec.
// defaultAutoInfer supplies the global setting fallback when the record doesn't override autoInfer.
func CodedFormSpec(rec Record, defaultAutoInfer bool) codeform.Spec {
	autoInfer := defaultAutoInfer
	if raw, has := rec.Props["autoInfer"]; has && raw != nil {
		if b, ok := raw.(bool); ok {
			autoInfer = b
		}
	}
	spec := codeform.Spec{
		ID:          rec.ID,
		Title:       cmp.Or(rec.Title(), rec.ID),
		Triggers:    decodeStringList(rec.Props["triggers"]),
		Alphabet:    strings.TrimSpace(rec.StringProp("alphabet")),
		Prefixes:    decodeRuneList(rec.Props["prefixes"]),
		Composition: codeform.CompositionMode(strings.TrimSpace(rec.StringProp("compositionMode"))),
		Conflict:    codeform.ConflictMode(strings.TrimSpace(rec.StringProp("conflictMode"))),
		AutoInfer:   autoInfer,
		Facets:      decodeCodedFacets(rec.Props["facets"]),
		Options:     decodeCodedOptions(rec.Props["options"]),
	}
	if !defaultAutoInfer {
		// Global opt-out lets the owner switch all forms to explicit-only (#2) with one toggle.
		spec.AutoInfer = false
	}
	return spec
}

// CodedFormRecordProps serializes updated prefixes and options from a mutated codeform.Spec
// into a Store patch map so in-place rebinds in the Omni-Composer persist cleanly.
func CodedFormRecordProps(spec codeform.Spec) map[string]any {
	prefixes := make([]any, 0, len(spec.Prefixes))
	for _, r := range spec.Prefixes {
		if r != 0 {
			prefixes = append(prefixes, string(r))
		}
	}
	options := make([]any, 0, len(spec.Options))
	for _, opt := range spec.Options {
		m := map[string]any{
			"code":  opt.Code,
			"facet": opt.Facet,
			"value": opt.Value,
			"label": opt.Label,
		}
		if opt.Tone != "" {
			m["tone"] = opt.Tone
		}
		if len(opt.Requires) > 0 {
			req := make(map[string]any, len(opt.Requires))
			for k, vals := range opt.Requires {
				arr := make([]any, len(vals))
				for i, v := range vals {
					arr[i] = v
				}
				req[k] = arr
			}
			m["requires"] = req
		}
		if len(opt.Excludes) > 0 {
			ex := make(map[string]any, len(opt.Excludes))
			for k, vals := range opt.Excludes {
				arr := make([]any, len(vals))
				for i, v := range vals {
					arr[i] = v
				}
				ex[k] = arr
			}
			m["excludes"] = ex
		}
		if len(opt.Implies) > 0 {
			imp := make(map[string]any, len(opt.Implies))
			for k, v := range opt.Implies {
				imp[k] = v
			}
			m["implies"] = imp
		}
		options = append(options, m)
	}
	return map[string]any{
		"prefixes": prefixes,
		"options":  options,
	}
}

// CodedFormCandidates builds weighted matcher candidates from compiled/loaded coded form specs.
func CodedFormCandidates(forms []codeform.Spec) []codeform.FormCandidate {
	out := make([]codeform.FormCandidate, 0, len(forms))
	for _, f := range forms {
		if f.ID == "" {
			continue
		}
		var names []string
		names = append(names, f.Triggers...)
		if slug := strings.TrimPrefix(f.ID, "form-"); slug != "" {
			names = append(names, slug)
		}
		names = append(names, f.ID)
		if f.Title != "" {
			names = append(names, f.Title)
		}
		out = append(out, codeform.FormCandidate{ID: f.ID, Names: names})
	}
	return out
}

// CodedFormCommand describes an interactive `#config` or `#edit` invocation in the Omni-Composer.
type CodedFormCommand struct {
	Active   bool
	EditMode bool
	FormID   string
	Form     codeform.Spec
	Input    string
	Prefix   string // exact leading trigger text (e.g. "#config " or "#edit model ")
}

// ParseCodedFormCommand checks whether Omni-Composer text begins with `#config` or `#edit`
// (the interactive coded-form drawer triggers) and resolves the target form and live code input.
// Examples:
//   - `#config`              -> default config form (form-model), USE mode, input ""
//   - `#config hna`          -> form-model, USE mode, input "hna"
//   - `#config task hr`      -> form-task, USE mode, input "hr"
//   - `#edit`                -> form-model, EDIT mode, input ""
//   - `#edit hna`            -> form-model, EDIT mode, input "hna"
//   - `#edit question s`     -> form-question, EDIT mode, input "s"
func ParseCodedFormCommand(text string, forms []codeform.Spec, weights codeform.MatchWeights) CodedFormCommand {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "#") || len(forms) == 0 {
		return CodedFormCommand{}
	}
	low := strings.ToLower(trimmed)
	var (
		editMode bool
		rest     string
		prefix   string
	)
	switch {
	case low == "#config":
		prefix = trimmed
	case strings.HasPrefix(low, "#config "):
		prefix = trimmed[:len("#config ")]
		rest = strings.TrimSpace(trimmed[len("#config "):])
	case low == "#edit":
		editMode = true
		prefix = trimmed
	case strings.HasPrefix(low, "#edit "):
		editMode = true
		prefix = trimmed[:len("#edit ")]
		rest = strings.TrimSpace(trimmed[len("#edit "):])
	default:
		return CodedFormCommand{}
	}

	// Default form: whichever form declares "config" or "edit" as a trigger, else first form.
	defaultForm := forms[0]
	for _, f := range forms {
		if slices.ContainsFunc(f.Triggers, func(t string) bool {
			return strings.EqualFold(t, "config") || strings.EqualFold(t, "edit")
		}) {
			defaultForm = f
			break
		}
	}

	chosen := defaultForm
	codeInput := rest

	// If rest begins with a token that explicitly names another form (e.g. `#config task hr` or `#config q`),
	// switch to that form and pass any remaining text as its code input.
	if rest != "" {
		first, after, hasSpace := strings.Cut(rest, " ")
		if matched, ok := matchNamedFormSelector(first, forms, weights, hasSpace); ok {
			chosen = matched
			codeInput = strings.TrimSpace(after)
			if hasSpace {
				prefix = prefix + first + " "
			} else {
				prefix = prefix + first
			}
		}
	}

	return CodedFormCommand{
		Active:   true,
		EditMode: editMode,
		FormID:   chosen.ID,
		Form:     chosen,
		Input:    codeInput,
		Prefix:   prefix,
	}
}

func matchNamedFormSelector(token string, forms []codeform.Spec, weights codeform.MatchWeights, hasFollowingCodes bool) (codeform.Spec, bool) {
	q := strings.ToLower(strings.TrimSpace(token))
	if q == "" {
		return codeform.Spec{}, false
	}
	// Require exact match when single-token so `#config hna` treats `hna` as codes, not a fuzzy form name!
	// When followed by space (`#config task hr` or `#config que s`), allow unambiguous weighted match if token len >= 2.
	for _, f := range forms {
		if strings.EqualFold(f.ID, q) || strings.EqualFold(strings.TrimPrefix(f.ID, "form-"), q) {
			return f, true
		}
		for _, tr := range f.Triggers {
			if len([]rune(tr)) >= 2 && strings.EqualFold(tr, q) {
				return f, true
			}
		}
	}
	if hasFollowingCodes && len([]rune(q)) >= 2 {
		out := codeform.MatchForm(q, CodedFormCandidates(forms), weights)
		if out.Winner != nil {
			for _, f := range forms {
				if f.ID == out.Winner.ID {
					return f, true
				}
			}
		}
	}
	return codeform.Spec{}, false
}

// InlineCodedMatch is the result of scanning an Omni-Composer prompt for `#<selector>:<codes>`.
type InlineCodedMatch struct {
	Found     bool
	RawTag    string
	Selector  string
	Codes     string
	Form      codeform.Spec
	Result    codeform.Result
	Ambiguous []string
}

// ExtractInlineCodedTag locates the first `#<selector>:<codes>` token in text (ignoring reserved
// system prefixes like `#re:`, `#queue:`, and `#ask:`) and resolves `<selector>` unambiguously
// using weighted exact > prefix > fuzzy > has-all-letters matching.
func ExtractInlineCodedTag(text string, forms []codeform.Spec, weights codeform.MatchWeights, knownTags map[string]TagProgram) InlineCodedMatch {
	if len(forms) == 0 || !strings.Contains(text, ":") {
		return InlineCodedMatch{}
	}
	candidates := CodedFormCandidates(forms)
	byID := make(map[string]codeform.Spec, len(forms))
	for _, f := range forms {
		byID[f.ID] = f
	}

	for _, tag := range InlineTags(text) {
		if tag.Quoted {
			continue
		}
		// Never steal built-in or user-defined exact tag programs (like #ask:medium, #queue:ready, #re:pane).
		if _, isRe := CutReplyPrefixQuery(tag.Name); isRe {
			continue
		}
		if _, isQueue := omniQueueTags[tag.Name]; isQueue {
			continue
		}
		if _, isBuiltin := builtinOmniMakes[tag.Name]; isBuiltin {
			continue
		}
		if _, isKnown := knownTags[tag.Name]; isKnown {
			continue
		}
		raw := text[tag.Start:tag.End]
		body := strings.TrimPrefix(raw, "#!")
		body = strings.TrimPrefix(body, "#")
		sel, codes, hasColon := strings.Cut(body, ":")
		if !hasColon || sel == "" || codes == "" {
			continue
		}
		outcome := codeform.MatchForm(sel, candidates, weights)
		if outcome.Ambiguous {
			names := make([]string, 0, len(outcome.Candidates))
			for _, h := range outcome.Candidates {
				if f, ok := byID[h.ID]; ok {
					names = append(names, cmp.Or(f.Title, f.ID))
				} else {
					names = append(names, h.ID)
				}
			}
			return InlineCodedMatch{
				Found:     true,
				RawTag:    raw,
				Selector:  sel,
				Codes:     codes,
				Ambiguous: names,
			}
		}
		if outcome.Winner == nil {
			continue
		}
		form := byID[outcome.Winner.ID]
		res := codeform.Compile(form).Eval(codes)
		return InlineCodedMatch{
			Found:    true,
			RawTag:   raw,
			Selector: sel,
			Codes:    codes,
			Form:     form,
			Result:   res,
		}
	}
	return InlineCodedMatch{}
}

func decodeStringList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return slices.Clone(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(FormatValue(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(v); s != "" {
			parts := strings.Split(s, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
			return out
		}
	}
	return nil
}

func decodeRuneList(raw any) []rune {
	var out []rune
	for _, s := range decodeStringList(raw) {
		r, _ := utf8.DecodeRuneInString(s)
		if r != 0 && r != utf8.RuneError && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

func decodeCodedFacets(raw any) []codeform.Facet {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]codeform.Facet, 0, len(items))
	for i, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(FormatValue(m["id"]))
		if id == "" {
			continue
		}
		order := i + 1
		if o, ok := asInt(m["order"]); ok && o > 0 {
			order = o
		}
		multi, _ := m["multi"].(bool)
		out = append(out, codeform.Facet{
			ID:      id,
			Label:   cmp.Or(strings.TrimSpace(FormatValue(m["label"])), HumanName(id)),
			Tone:    strings.TrimSpace(FormatValue(m["tone"])),
			Multi:   multi,
			Default: strings.TrimSpace(FormatValue(m["default"])),
			Order:   order,
		})
	}
	return out
}

func decodeCodedOptions(raw any) []codeform.Option {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]codeform.Option, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		facet := strings.TrimSpace(FormatValue(m["facet"]))
		val := strings.TrimSpace(FormatValue(m["value"]))
		if facet == "" || val == "" {
			continue
		}
		out = append(out, codeform.Option{
			Code:     strings.TrimSpace(FormatValue(m["code"])),
			Facet:    facet,
			Value:    val,
			Label:    cmp.Or(strings.TrimSpace(FormatValue(m["label"])), HumanName(val)),
			Tone:     strings.TrimSpace(FormatValue(m["tone"])),
			Requires: decodeConstraintMap(m["requires"]),
			Excludes: decodeConstraintMap(m["excludes"]),
			Implies:  decodeImpliesMap(m["implies"]),
		})
	}
	return out
}

func decodeConstraintMap(raw any) map[string][]string {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		if vals := decodeStringList(v); len(vals) > 0 {
			out[k] = vals
		}
	}
	return out
}

func decodeImpliesMap(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s := strings.TrimSpace(FormatValue(v)); s != "" {
			out[k] = s
		}
	}
	return out
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	}
	return 0, false
}
