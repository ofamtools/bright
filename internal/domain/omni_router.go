package domain

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"ofam.dev/o-tui/codeform"
)

// OmniRouteKind classifies how a One-Prompt Omni-Composer input executes.
type OmniRouteKind string

const (
	OmniRouteEmpty     OmniRouteKind = "empty"
	OmniRouteSlash     OmniRouteKind = "slash"
	OmniRouteReply     OmniRouteKind = "reply"
	OmniRouteCodedForm OmniRouteKind = "coded_form"
	OmniRouteTagMake   OmniRouteKind = "tag_make"
	OmniRouteQueue     OmniRouteKind = "queue"
	OmniRoutePrompt    OmniRouteKind = "prompt"
)

// OmniSlashKind classifies a `/slash` or `#new` command route.
type OmniSlashKind string

const (
	OmniSlashNone   OmniSlashKind = ""
	OmniSlashModal  OmniSlashKind = "modal"
	OmniSlashNew    OmniSlashKind = "new"
	OmniSlashPage   OmniSlashKind = "page"
	OmniSlashAction OmniSlashKind = "action"
)

// OmniRoute is a pure value object describing the deterministic route resolved from
// the Dashboard Omni-Composer text, live tag programs, pages, and noun schemas.
type OmniRoute struct {
	Kind           OmniRouteKind
	SlashKind      OmniSlashKind
	SlashCommand   string
	SlashArg       string
	TargetKind     string
	TargetPage     string
	TargetAction   string
	TargetPane     string
	QueueTag       string
	ProfileID      string
	ProfileTag     string
	MakeTag        string
	MakesWith      map[string]any
	SpawnsPane     bool
	CodedFormID    string
	CodedFormTitle string
	CodedFormEdit  bool
	CodedInput     string
	CodedTagRaw    string
	CodedValues    map[string]codeform.FacetValue
	CodedAmbiguous []string
	CleanText      string
	RawText        string
	Tags           []string
	SummaryBadge   string
	SummaryTone    string
}

type builtinOmniMake struct {
	kind       string
	makesWith  map[string]any
	spawnsPane bool
}

var builtinOmniMakes = map[string]builtinOmniMake{
	"ask": {
		kind:       "question",
		makesWith:  map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open"},
		spawnsPane: true,
	},
	"ask:small": {
		kind:       "question",
		makesWith:  map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open", "size": "small"},
		spawnsPane: true,
	},
	"ask:medium": {
		kind:       "question",
		makesWith:  map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open", "size": "medium"},
		spawnsPane: true,
	},
	"ask:large": {
		kind:       "question",
		makesWith:  map[string]any{"questionKind": "my_question", "direction": "from_user", "status": "open", "size": "large"},
		spawnsPane: true,
	},
	"agent": {
		kind:       "agent_task",
		spawnsPane: true,
	},
	"task": {
		kind: "task",
	},
	"handoff": {
		kind:      "handoff",
		makesWith: map[string]any{"usageMode": "singleUse"},
	},
}

var omniQueueTags = map[string]string{
	"queue":       "queue:ready",
	"queue:ready": "queue:ready",
	"ready":       "queue:ready",
	"queue:idle":  "queue:idle",
	"idle":        "queue:idle",
}

var omniSlashActions = map[string]string{
	"ci":           "ci.check",
	"housekeeping": "housekeeping.scan",
	"undo":         "record.undo",
	"update":       "app.upgrade",
	"upgrade":      "app.upgrade",
}

var omniPageAliases = map[string]string{
	"panes":  "by_pane",
	"queues": "queues",
	"work":   "coordination",
	"pulls":  "prs",
	"mine":   "my_questions",
}

// ParseOmniPrompt deterministically parses composer input into an OmniRoute value object
// using live tag programs, built-in/custom pages, and registered noun schemas.
func ParseOmniPrompt(text string, tagPrograms []TagProgram, pages []BuiltinPage, nouns []NounSchema) OmniRoute {
	return ParseOmniPromptWithForms(text, tagPrograms, pages, nouns, nil, codeform.DefaultMatchWeights())
}

// ParseOmniPromptWithForms extends ParseOmniPrompt with live coded_form definitions so
// interactive #config/#edit forms and unambiguous inline #form:codes shorthands resolve cleanly.
func ParseOmniPromptWithForms(text string, tagPrograms []TagProgram, pages []BuiltinPage, nouns []NounSchema, forms []codeform.Spec, weights codeform.MatchWeights) OmniRoute {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return OmniRoute{
			Kind:         OmniRouteEmpty,
			SummaryBadge: "Ready · #config #ask #agent #re: #queue:ready · /tasks /profiles /usage /unread /new",
			SummaryTone:  "muted",
		}
	}

	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		return parseOmniSlash(trimmed[1:], pages, nouns, trimmed)
	}

	if rest, isHashNew := cutHashNew(trimmed); isHashNew {
		return buildOmniNewRoute(rest, nouns, trimmed)
	}

	if cmd := ParseCodedFormCommand(trimmed, forms, weights); cmd.Active {
		res := codeform.Compile(cmd.Form).Eval(cmd.Input)
		badge := "⌨ " + cmp.Or(cmd.Form.Title, cmd.FormID)
		if cmd.EditMode {
			badge += " · EDIT"
		}
		if summary := formatCodedValuesSummary(res); summary != "" {
			badge += " → " + summary
		}
		tone := "violet"
		if cmd.EditMode {
			tone = "amber"
		} else if !res.Valid {
			tone = "rose"
		}
		return OmniRoute{
			Kind:           OmniRouteCodedForm,
			CodedFormID:    cmd.FormID,
			CodedFormTitle: cmd.Form.Title,
			CodedFormEdit:  cmd.EditMode,
			CodedInput:     cmd.Input,
			CodedValues:    res.Values,
			RawText:        trimmed,
			CleanText:      cmd.Input,
			SummaryBadge:   badge,
			SummaryTone:    tone,
		}
	}

	byTag := make(map[string]TagProgram, len(tagPrograms))
	for _, tp := range tagPrograms {
		if name := strings.ToLower(NormalizeTagName(tp.Name())); name != "" {
			byTag[name] = tp
		}
	}

	inlineCoded := ExtractInlineCodedTag(trimmed, forms, weights, byTag)
	workingText := trimmed
	if inlineCoded.Found && len(inlineCoded.Ambiguous) == 0 && inlineCoded.RawTag != "" {
		workingText = strings.TrimSpace(strings.Replace(trimmed, inlineCoded.RawTag, "", 1))
	}

	acting := ActingTags(workingText)
	route := OmniRoute{
		RawText:    trimmed,
		Tags:       acting,
		TargetPane: extractOmniPaneMention(workingText),
	}
	applyInlineCoded := func(r *OmniRoute) {
		if !inlineCoded.Found {
			return
		}
		r.CodedTagRaw = inlineCoded.RawTag
		if len(inlineCoded.Ambiguous) > 0 {
			r.CodedAmbiguous = inlineCoded.Ambiguous
			r.SummaryBadge += " · ⚠ Ambiguous #" + inlineCoded.Selector + ": (" + strings.Join(inlineCoded.Ambiguous, ", ") + ")"
			r.SummaryTone = "amber"
			return
		}
		r.CodedFormID = inlineCoded.Form.ID
		r.CodedFormTitle = inlineCoded.Form.Title
		r.CodedInput = inlineCoded.Codes
		r.CodedValues = inlineCoded.Result.Values
		if summary := formatCodedValuesSummary(inlineCoded.Result); summary != "" {
			r.SummaryBadge += " · ⌨ " + summary
		}
	}

	// 1. Resolve #profile override from any acting tag whose TagProgram declares profileId.
	for _, tag := range acting {
		if tp, ok := byTag[tag]; ok && tp.Profile() != "" {
			route.ProfileID = tp.Profile()
			route.ProfileTag = tag
			break
		}
	}

	// 1b. Direct agent reply via #re:<agent> (pane ID, slug, or title prefix).
	if replyTarget, replyTag := extractOmniReplyMention(workingText); replyTarget != "" {
		route.Kind = OmniRouteReply
		route.TargetPane = replyTarget
		route.CleanText = cleanOmniReplyText(workingText, replyTag, byTag, route.ProfileTag)
		badge := "↩ Reply → " + replyTarget
		if route.ProfileTag != "" {
			badge += " · #" + route.ProfileTag
		}
		route.SummaryBadge = badge
		route.SummaryTone = "cyan"
		applyInlineCoded(&route)
		return route
	}

	// 2. Check acting tags for a tag_make program (user-configured TagProgram first, then built-in defaults).
	for _, tag := range acting {
		if tp, ok := byTag[tag]; ok && tp.Makes() != "" {
			route.Kind = OmniRouteTagMake
			route.TargetKind = tp.Makes()
			route.MakeTag = tag
			route.MakesWith = tp.MakesWith()
			route.SpawnsPane = tp.SpawnsPane()
			if fallback, has := builtinOmniMakes[tag]; has {
				if len(route.MakesWith) == 0 && len(fallback.makesWith) > 0 {
					route.MakesWith = maps.Clone(fallback.makesWith)
				}
				if !tp.HasSpawnsPane() && fallback.spawnsPane {
					route.SpawnsPane = true
				}
			}
			route.CleanText = cleanOmniText(workingText, byTag, tag, route.ProfileTag, "")
			route.SummaryBadge, route.SummaryTone = formatOmniTagMakePreview(route)
			applyInlineCoded(&route)
			return route
		}
		if fallback, has := builtinOmniMakes[tag]; has {
			route.Kind = OmniRouteTagMake
			route.TargetKind = fallback.kind
			route.MakeTag = tag
			route.SpawnsPane = fallback.spawnsPane
			if len(fallback.makesWith) > 0 {
				route.MakesWith = maps.Clone(fallback.makesWith)
			}
			route.CleanText = cleanOmniText(workingText, byTag, tag, route.ProfileTag, "")
			route.SummaryBadge, route.SummaryTone = formatOmniTagMakePreview(route)
			applyInlineCoded(&route)
			return route
		}
	}

	// 3. Check acting tags for work queue routing (#queue, #queue:ready, #queue:idle, #ready, #idle).
	for _, tag := range acting {
		if canonical, ok := omniQueueTags[tag]; ok {
			route.Kind = OmniRouteQueue
			route.TargetKind = "task"
			route.QueueTag = canonical
			route.CleanText = cleanOmniText(workingText, byTag, tag, route.ProfileTag, "")
			badge := "⇄ Queue (#" + canonical + ")"
			if route.ProfileTag != "" {
				badge += " · #" + route.ProfileTag
			}
			route.SummaryBadge = badge
			route.SummaryTone = "violet"
			applyInlineCoded(&route)
			return route
		}
	}

	// 4. Plain prompt (optionally targeting @pane, #profile, or inline #form:codes).
	route.Kind = OmniRoutePrompt
	route.CleanText = cleanOmniText(workingText, byTag, "", route.ProfileTag, route.TargetPane)
	switch {
	case route.TargetPane != "":
		route.SummaryBadge = "▸ Send to @" + route.TargetPane
		route.SummaryTone = "cyan"
	case route.ProfileTag != "":
		route.SummaryBadge = "⚡ Prompt · #" + route.ProfileTag
		route.SummaryTone = "cyan"
	default:
		route.SummaryBadge = "▸ Prompt"
		route.SummaryTone = "sky"
	}
	applyInlineCoded(&route)
	return route
}

func formatCodedValuesSummary(res codeform.Result) string {
	var parts []string
	for _, fv := range res.OrderedValues {
		if fv.Defaulted {
			continue
		}
		if fv.Inferred {
			parts = append(parts, "("+fv.Label+")")
		} else {
			parts = append(parts, fv.Label)
		}
	}
	return strings.Join(parts, " · ")
}

func cutHashNew(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	rest := trimmed[1:]
	low := strings.ToLower(rest)
	if low == "new" {
		return "", true
	}
	if strings.HasPrefix(low, "new ") || strings.HasPrefix(low, "new\t") {
		return strings.TrimSpace(rest[3:]), true
	}
	return "", false
}

func parseOmniSlash(afterSlash string, pages []BuiltinPage, nouns []NounSchema, raw string) OmniRoute {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(afterSlash), " ")
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	arg = strings.TrimSpace(arg)

	if cmd == "" {
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashNone,
			RawText:      raw,
			SummaryBadge: "/tasks · /usage · /unread · /new <noun>",
			SummaryTone:  "amber",
		}
	}

	switch cmd {
	case "tasks":
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashModal,
			SlashCommand: "tasks",
			SlashArg:     arg,
			RawText:      raw,
			SummaryBadge: "/tasks → Tasks tree modal",
			SummaryTone:  "emerald",
		}
	case "profiles", "profile":
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashModal,
			SlashCommand: "profiles",
			SlashArg:     arg,
			TargetKind:   "profile",
			RawText:      raw,
			SummaryBadge: "/profiles → Profiles modal",
			SummaryTone:  "violet",
		}
	case "new":
		return buildOmniNewRoute(arg, nouns, raw)
	case "unread":
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashPage,
			SlashCommand: "unread",
			SlashArg:     arg,
			TargetPage:   "unread",
			RawText:      raw,
			SummaryBadge: "/unread → Unread feed",
			SummaryTone:  "amber",
		}
	case "usage":
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashPage,
			SlashCommand: "usage",
			SlashArg:     arg,
			TargetPage:   "usage",
			RawText:      raw,
			SummaryBadge: "/usage → Usage",
			SummaryTone:  "cyan",
		}
	}

	if actionID, ok := omniSlashActions[cmd]; ok {
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashAction,
			SlashCommand: cmd,
			SlashArg:     arg,
			TargetAction: actionID,
			RawText:      raw,
			SummaryBadge: "/" + cmd + " → " + actionID,
			SummaryTone:  "amber",
		}
	}

	if pageID, title, ok := resolveOmniPage(cmd, pages); ok {
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashPage,
			SlashCommand: cmd,
			SlashArg:     arg,
			TargetPage:   pageID,
			RawText:      raw,
			SummaryBadge: "/" + cmd + " → " + title,
			SummaryTone:  "teal",
		}
	}

	// Dotted catalog action IDs (e.g. /ci.check, /queue.tick_work) or unknown slash command.
	if strings.Contains(cmd, ".") {
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashAction,
			SlashCommand: cmd,
			SlashArg:     arg,
			TargetAction: cmd,
			RawText:      raw,
			SummaryBadge: "/" + cmd + " → run action",
			SummaryTone:  "amber",
		}
	}

	return OmniRoute{
		Kind:         OmniRouteSlash,
		SlashKind:    OmniSlashPage,
		SlashCommand: cmd,
		SlashArg:     arg,
		TargetPage:   cmd,
		RawText:      raw,
		SummaryBadge: "/" + cmd + " → open " + cmd,
		SummaryTone:  "amber",
	}
}

func buildOmniNewRoute(arg string, nouns []NounSchema, raw string) OmniRoute {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return OmniRoute{
			Kind:         OmniRouteSlash,
			SlashKind:    OmniSlashNew,
			SlashCommand: "new",
			RawText:      raw,
			SummaryBadge: "/new <noun> → Choose any noun",
			SummaryTone:  "cyan",
		}
	}
	kind, label := resolveOmniNoun(arg, nouns)
	badge := "/new " + kind + " → New " + label
	return OmniRoute{
		Kind:         OmniRouteSlash,
		SlashKind:    OmniSlashNew,
		SlashCommand: "new",
		SlashArg:     arg,
		TargetKind:   kind,
		RawText:      raw,
		SummaryBadge: badge,
		SummaryTone:  "cyan",
	}
}

// ResolveOmniNoun resolves a typed noun token against every live NounSchema in the registry
// with zero artificial exclusions, falling back to friendly aliases only when no exact noun matches.
func ResolveOmniNoun(arg string, nouns []NounSchema) (kind, label string) {
	return resolveOmniNoun(arg, nouns)
}

func resolveOmniNoun(arg string, nouns []NounSchema) (kind, label string) {
	q := strings.ToLower(strings.TrimSpace(arg))
	// 1. Exact kind match against live registry.
	for _, n := range nouns {
		if strings.EqualFold(n.Kind, q) {
			return n.Kind, cmp.Or(n.Plural, n.Kind)
		}
	}
	// 2. Match `also` aliases or plural name in live registry.
	for _, n := range nouns {
		if strings.EqualFold(n.Plural, q) || slices.ContainsFunc(n.Also, func(a string) bool { return strings.EqualFold(a, q) }) {
			return n.Kind, cmp.Or(n.Plural, n.Kind)
		}
	}
	// 3. Friendly aliases when the exact kind is not separately registered.
	if alias, ok := map[string]string{
		"agent_profile": "profile",
		"agent-profile": "profile",
		"profiles":      "profile",
	}[q]; ok {
		for _, n := range nouns {
			if strings.EqualFold(n.Kind, alias) {
				return n.Kind, cmp.Or(n.Plural, n.Kind)
			}
		}
	}
	// 4. Prefix match on live nouns if unambiguous.
	var prefixMatch *NounSchema
	for i := range nouns {
		if strings.HasPrefix(strings.ToLower(nouns[i].Kind), q) {
			if prefixMatch != nil {
				prefixMatch = nil
				break
			}
			prefixMatch = &nouns[i]
		}
	}
	if prefixMatch != nil {
		return prefixMatch.Kind, cmp.Or(prefixMatch.Plural, prefixMatch.Kind)
	}
	return q, q
}

func resolveOmniPage(cmd string, pages []BuiltinPage) (id, title string, ok bool) {
	if target, isAlias := omniPageAliases[cmd]; isAlias {
		for _, p := range pages {
			if strings.EqualFold(p.ID, target) || strings.EqualFold(p.Token, target) {
				return p.ID, cmp.Or(p.Title, p.ID), true
			}
		}
		return target, HumanName(target), true
	}
	for _, p := range pages {
		if strings.EqualFold(p.ID, cmd) || strings.EqualFold(p.Token, cmd) || strings.EqualFold(p.Title, cmd) {
			return p.ID, cmp.Or(p.Title, p.ID), true
		}
	}
	return "", "", false
}

func extractOmniPaneMention(text string) string {
	for tok := range strings.FieldsSeq(text) {
		if !strings.HasPrefix(tok, "@") || len(tok) <= 1 {
			continue
		}
		target := strings.TrimRight(tok[1:], ",.:;!?")
		if strings.HasPrefix(target, "pane-") || strings.HasPrefix(target, "pane:") {
			return strings.TrimPrefix(target, "pane:")
		}
	}
	return ""
}

func extractOmniReplyMention(text string) (target, rawToken string) {
	for _, tag := range InlineTags(text) {
		if tag.Quoted {
			continue
		}
		if _, ok := CutReplyPrefixQuery(tag.Name); !ok {
			continue
		}
		raw := text[tag.Start:tag.End]
		trimmed := strings.TrimPrefix(raw, "#!")
		trimmed = strings.TrimPrefix(trimmed, "#")
		if after, has := CutReplyPrefixQuery(trimmed); has && after != "" {
			return after, raw
		}
	}
	return "", ""
}

func cleanOmniReplyText(raw, replyToken string, byTag map[string]TagProgram, profileTag string) string {
	cleaned := StripInlineTags(raw, func(tag InlineTag) bool {
		if tag.Quoted {
			return false
		}
		if _, isRe := CutReplyPrefixQuery(tag.Name); isRe {
			return true
		}
		if tag.Drop || (profileTag != "" && tag.Name == profileTag) {
			return true
		}
		if tp, ok := byTag[tag.Name]; ok && tp.Strips() {
			return true
		}
		return false
	})
	// StripInlineTags preserves the input when the text consists solely of stripped tags;
	// for #re:<agent> with no message yet, CleanText must be empty so we don't send "#re:<agent>" as text.
	if strings.EqualFold(strings.TrimSpace(cleaned), strings.TrimSpace(replyToken)) {
		return ""
	}
	return strings.TrimSpace(cleaned)
}

func cleanOmniText(raw string, byTag map[string]TagProgram, routeTag, profileTag, targetPane string) string {
	cleaned := StripInlineTags(raw, func(tag InlineTag) bool {
		if tag.Quoted {
			return false
		}
		if tag.Drop || tag.Name == routeTag || (profileTag != "" && tag.Name == profileTag) {
			return true
		}
		if tp, ok := byTag[tag.Name]; ok && tp.Strips() {
			return true
		}
		return false
	})
	if targetPane != "" {
		cleaned = strings.TrimSpace(strings.Replace(cleaned, "@"+targetPane, "", 1))
		cleaned = strings.TrimSpace(strings.Replace(cleaned, "@pane:"+targetPane, "", 1))
	}
	return strings.TrimSpace(cleaned)
}

func formatOmniTagMakePreview(r OmniRoute) (string, string) {
	var badge, tone string
	switch r.TargetKind {
	case "question":
		badge, tone = "? My Question", "amber"
		if sz := strings.TrimSpace(FormatValue(r.MakesWith["size"])); sz != "" {
			badge += " (" + sz + ")"
		}
	case "agent_task":
		badge, tone = "⚡ Agent Task", "cyan"
	case "task":
		badge, tone = "☑ Task", "emerald"
	case "handoff":
		badge, tone = "⇄ Handoff", "violet"
	default:
		badge, tone = "◆ "+HumanName(r.TargetKind), "teal"
	}
	if r.SpawnsPane {
		badge += " + Spawn"
	}
	if r.ProfileTag != "" {
		badge += " · #" + r.ProfileTag
	}
	return badge, tone
}
