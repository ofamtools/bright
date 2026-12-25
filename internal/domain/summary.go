package domain

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	SummaryModeAgent     = "agent"
	SummaryModeHeuristic = "heuristic"
	SummaryModeOff       = "off"

	SummaryWriteJSON = "json"
	SummaryWriteMCP  = "mcp"

	SummaryScopeTurn    = "turn"
	SummaryScopePane    = "pane"
	SummaryScopeTask    = "task"
	SummaryScopeLane    = "lane"
	SummaryScopeProject = "project"

	SummaryStatusQueued  = "queued"
	SummaryStatusRunning = "running"
	SummaryStatusDone    = "done"
	SummaryStatusFailed  = "failed"
)

// AgentSummaryOutput is the structured JSON contract returned by headless summary agents.
type AgentSummaryOutput struct {
	Title      string   `json:"title,omitempty"`
	Headline   string   `json:"headline,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Bullets    []string `json:"bullets,omitempty"`
	Status     string   `json:"status,omitempty"`
	NextStep   string   `json:"nextStep,omitempty"`
	Highlights []string `json:"highlights,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Outline    string   `json:"outline,omitempty"`
	Body       string   `json:"body,omitempty"`
}

// SummaryPromptInput carries everything needed to render a headless summarization prompt.
type SummaryPromptInput struct {
	Scope          string
	TargetRef      Ref
	TargetTitle    string
	WriteMode      string
	ReportID       string
	CustomTemplate string
	ContextBlock   string
	ExistingTags   []string
}

// NormalizeSummaryMode normalizes summary.mode setting values.
func NormalizeSummaryMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "agent", "ai", "llm", "cli":
		return SummaryModeAgent
	case "heuristic", "deterministic", "fallback", "local":
		return SummaryModeHeuristic
	case "off", "disabled", "none", "false":
		return SummaryModeOff
	default:
		return ""
	}
}

// NormalizeSummaryWriteMode normalizes summary.write_mode setting values.
func NormalizeSummaryWriteMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mcp", "direct":
		return SummaryWriteMCP
	default:
		return SummaryWriteJSON
	}
}

// NormalizeSummaryScope normalizes supported multi-level summarization scopes.
func NormalizeSummaryScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SummaryScopeTurn:
		return SummaryScopeTurn
	case SummaryScopePane:
		return SummaryScopePane
	case SummaryScopeTask:
		return SummaryScopeTask
	case SummaryScopeLane:
		return SummaryScopeLane
	case SummaryScopeProject:
		return SummaryScopeProject
	default:
		return ""
	}
}

// BuildTurnSummary produces a concise, deterministic multi-line summary (up to 3 lines)
// from a turn's prompt and response/tail output. Used by both debounced auto-summarization
// (write-once on turn completion) and explicit user-triggered `turn.summarize` refreshes.
func BuildTurnSummary(tr Record, fallbackTail []string) string {
	prompt := firstMeaningfulLine(tr.StringProp("prompt"))
	respLines := meaningfulLines(TurnAnswer(tr))
	if len(respLines) == 0 {
		for _, l := range fallbackTail {
			if t := strings.TrimSpace(l); t != "" {
				respLines = append(respLines, t)
			}
		}
	}

	var out []string
	if prompt != "" {
		out = append(out, trimLine(prompt, 120))
	}
	if len(respLines) > 0 {
		// Keep up to 2 concise outcome lines from the end of the response.
		// A whole answer says its outcome first; the screen shows it last.
		start := max(0, len(respLines)-2)
		if tr.StringProp("captureSource") == "hook" {
			start = 0
		}
		for _, rl := range respLines[start:min(start+2, len(respLines))] {
			trimmed := trimLine(rl, 120)
			if trimmed != "" && (len(out) == 0 || trimmed != out[0]) {
				out = append(out, trimmed)
			}
		}
	}
	if len(out) == 0 {
		return trimLine(tr.Title(), 120)
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return strings.Join(out, "\n")
}

// BuildHeadlessSummaryCommand returns the executable and argv for a headless summarization CLI.
func BuildHeadlessSummaryCommand(harness, binary, model, writeMode, prompt string) (string, []string) {
	h := strings.ToLower(strings.TrimSpace(harness))
	bin := strings.TrimSpace(binary)
	mdl := strings.TrimSpace(model)
	if strings.EqualFold(mdl, "default") || strings.EqualFold(mdl, "auto") {
		mdl = ""
	}
	_ = writeMode
	switch h {
	case "claude":
		if bin == "" {
			bin = "claude"
		}
		args := []string{"-p", prompt, "--output-format", "json"}
		if mdl != "" {
			args = append(args, "--model", mdl)
		}
		return bin, args
	case "codex":
		if bin == "" {
			bin = "codex"
		}
		args := []string{"exec", "--json"}
		if mdl != "" {
			args = append(args, "-m", mdl)
		}
		args = append(args, prompt)
		return bin, args
	case "gemini":
		if bin == "" {
			bin = "gemini"
		}
		var args []string
		if mdl != "" {
			args = append(args, "-m", mdl)
		}
		args = append(args, "--output-format", "json", "-p", prompt)
		return bin, args
	case "antigravity", "agy":
		if bin == "" {
			bin = "agy"
		}
		args := []string{"-p", prompt, "--output-format", "json"}
		if mdl != "" {
			args = append(args, "--model", mdl)
		}
		return bin, args
	case "omp":
		if bin == "" {
			bin = "omp"
		}
		var args []string
		if mdl != "" {
			args = append(args, "--model", mdl)
		}
		args = append(args, "-p", prompt)
		return bin, args
	default:
		if bin == "" {
			bin = cmp.Or(h, "claude")
		}
		var args []string
		if mdl != "" {
			args = append(args, "--model", mdl)
		}
		args = append(args, "-p", prompt)
		return bin, args
	}
}

// BuildSummaryPrompt builds the headless summarization prompt for the given scope and write mode.
func BuildSummaryPrompt(in SummaryPromptInput) string {
	scope := cmp.Or(NormalizeSummaryScope(in.Scope), SummaryScopePane)
	writeMode := NormalizeSummaryWriteMode(in.WriteMode)
	targetTitle := cmp.Or(strings.TrimSpace(in.TargetTitle), in.TargetRef.String())

	var base string
	if tpl := strings.TrimSpace(in.CustomTemplate); tpl != "" {
		repl := strings.NewReplacer(
			"{{scope}}", scope,
			"{{targetRef}}", in.TargetRef.String(),
			"{{targetKind}}", in.TargetRef.Kind,
			"{{targetId}}", in.TargetRef.ID,
			"{{targetTitle}}", targetTitle,
			"{{reportId}}", in.ReportID,
			"{{context}}", in.ContextBlock,
		)
		base = repl.Replace(tpl)
		if !strings.Contains(tpl, "{{context}}") && strings.TrimSpace(in.ContextBlock) != "" {
			base += "\n\n## Context\n" + strings.TrimSpace(in.ContextBlock)
		}
	} else {
		var b strings.Builder
		b.WriteString(fmt.Sprintf("Summarize this bright %s: %s (`%s`).\n", scope, targetTitle, in.TargetRef.String()))
		b.WriteString("Be factual, concise, and action-oriented. Focus on outcomes, current status, blockers, and the next concrete step.\n")
		if strings.TrimSpace(in.ContextBlock) != "" {
			b.WriteString("\n## Context\n")
			b.WriteString(strings.TrimSpace(in.ContextBlock))
			b.WriteString("\n")
		}
		base = WrapSummaryPrompt(b.String())
	}

	tagHints := PromptTagHints(in.ExistingTags)
	tagDirective := fmt.Sprintf(
		"\n\nAuto-Tagging: Always include 1-4 concise lowercase feature/topic tags in `tags` (no leading `#`, no structural tags like `turn`/`pane`/`task`). Prefer reusing relevant tags from: %s.",
		strings.Join(tagHints, ", "),
	)

	if writeMode == SummaryWriteMCP {
		targetHint := fmt.Sprintf("summary_report:%s", in.ReportID)
		if in.ReportID == "" {
			targetHint = in.TargetRef.String()
		}
		base += tagDirective + fmt.Sprintf("\n\nWrite Mode (MCP): Persist the summary directly via bright MCP (update `%s` with `title`, `headline`, `summary`, `bullets`, `nextStep`, `highlights`, `tags`, `outline`, `body`). After writing, output a short confirmation JSON object with `{\"title\": ..., \"summary\": ..., \"tags\": [\"...\"], \"status\": \"done\"}`.", targetHint)
	} else {
		base += tagDirective + "\n\nOutput Mode (JSON): Respond ONLY with a single valid JSON object (no markdown fences, no commentary) matching:\n" +
			`{"title":"short title","headline":"1-line takeaway","summary":"2-3 concise lines","bullets":["key point 1","key point 2"],"status":"done|in_progress|blocked|needs_input|failed","nextStep":"next concrete action","highlights":["notable artifact, file, URL, or result"],"tags":["tag1","tag2"]}`
	}
	return strings.TrimSpace(base)
}

// ParseAgentSummaryJSON extracts and normalizes an AgentSummaryOutput from raw CLI stdout.
// Supports direct JSON objects, Claude/Gemini JSON envelopes, Codex NDJSON event streams,
// and fenced markdown JSON blocks.
func ParseAgentSummaryJSON(raw string) (AgentSummaryOutput, error) {
	return parseAgentSummaryDepth(raw, 0)
}

func parseAgentSummaryDepth(raw string, depth int) (AgentSummaryOutput, error) {
	if depth > 4 {
		return AgentSummaryOutput{}, errors.New("nested agent JSON exceeded max depth")
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return AgentSummaryOutput{}, errors.New("empty agent output")
	}

	// 1. Direct JSON object or CLI wrapper envelope.
	if strings.HasPrefix(text, "{") {
		if out, ok, err := decodeSummaryObject([]byte(text), depth); err != nil {
			return AgentSummaryOutput{}, err
		} else if ok {
			return out, nil
		}
	}

	// 2. Markdown fenced ```json ... ``` or ``` ... ``` blocks.
	if fenced := extractFencedJSON(text); fenced != "" && fenced != text {
		if out, err := parseAgentSummaryDepth(fenced, depth+1); err == nil {
			return out, nil
		}
	}

	// 3. NDJSON / JSONL event streams (e.g. codex exec --json): inspect from last line backwards.
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 1 {
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(line, "{") {
				continue
			}
			if out, ok, err := decodeSummaryObject([]byte(line), depth); err != nil {
				return AgentSummaryOutput{}, err
			} else if ok {
				return out, nil
			}
		}
	}

	// 4. Outermost balanced JSON object embedded in prose stdout.
	if obj := extractBalancedJSONObject(text); obj != "" && obj != text {
		if out, ok, err := decodeSummaryObject([]byte(obj), depth); err != nil {
			return AgentSummaryOutput{}, err
		} else if ok {
			return out, nil
		}
	}

	return AgentSummaryOutput{}, errors.New("no valid summary JSON found in agent output")
}

func decodeSummaryObject(data []byte, depth int) (AgentSummaryOutput, bool, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(data, &rawMap); err != nil || len(rawMap) == 0 {
		return AgentSummaryOutput{}, false, nil
	}

	// Check explicit error envelopes (Claude is_error or Gemini/generic error object).
	if isErr, ok := rawMap["is_error"].(bool); ok && isErr {
		msg := cmp.Or(stringField(rawMap, "result"), stringField(rawMap, "error"), "agent reported error")
		return AgentSummaryOutput{}, false, errors.New(msg)
	}
	if errVal, exists := rawMap["error"]; exists && errVal != nil {
		switch e := errVal.(type) {
		case string:
			if strings.TrimSpace(e) != "" {
				return AgentSummaryOutput{}, false, errors.New(strings.TrimSpace(e))
			}
		case map[string]any:
			if msg := cmp.Or(stringField(e, "message"), stringField(e, "error")); msg != "" {
				return AgentSummaryOutput{}, false, errors.New(msg)
			}
		}
	}

	// Try direct summary payload decoding first.
	var wire struct {
		Title      string   `json:"title"`
		Headline   string   `json:"headline"`
		Summary    string   `json:"summary"`
		Bullets    []string `json:"bullets"`
		Status     string   `json:"status"`
		NextStep   string   `json:"nextStep"`
		NextStepSn string   `json:"next_step"`
		Highlights []string `json:"highlights"`
		Tags       any      `json:"tags"`
		Outline    string   `json:"outline"`
		Body       string   `json:"body"`
	}
	if err := json.Unmarshal(data, &wire); err == nil {
		out := normalizeAgentSummaryOutput(AgentSummaryOutput{
			Title:      wire.Title,
			Headline:   wire.Headline,
			Summary:    wire.Summary,
			Bullets:    wire.Bullets,
			Status:     wire.Status,
			NextStep:   cmp.Or(wire.NextStep, wire.NextStepSn),
			Highlights: wire.Highlights,
			Tags:       parseSummaryTagsField(wire.Tags),
			Outline:    wire.Outline,
			Body:       wire.Body,
		})
		if hasSummaryContent(out) {
			return out, true, nil
		}
	}

	// Unwrap known CLI JSON envelopes (Claude `result`, Gemini `response`, Codex `item.text`, etc.).
	for _, key := range []string{"result", "response", "output", "text", "content", "message"} {
		v, ok := rawMap[key]
		if !ok || v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			if out, err := parseAgentSummaryDepth(s, depth+1); err == nil {
				return out, true, nil
			}
		}
		if m, ok := v.(map[string]any); ok {
			if subBytes, err := json.Marshal(m); err == nil {
				if out, ok, err := decodeSummaryObject(subBytes, depth+1); err != nil {
					return AgentSummaryOutput{}, false, err
				} else if ok {
					return out, true, nil
				}
			}
		}
	}
	if item, ok := rawMap["item"].(map[string]any); ok {
		if subBytes, err := json.Marshal(item); err == nil {
			if out, ok, err := decodeSummaryObject(subBytes, depth+1); err != nil {
				return AgentSummaryOutput{}, false, err
			} else if ok {
				return out, true, nil
			}
		}
	}

	return AgentSummaryOutput{}, false, nil
}

func normalizeAgentSummaryOutput(out AgentSummaryOutput) AgentSummaryOutput {
	out.Title = strings.TrimSpace(out.Title)
	out.Headline = strings.TrimSpace(out.Headline)
	out.Summary = strings.TrimSpace(out.Summary)
	out.Status = strings.TrimSpace(out.Status)
	out.NextStep = strings.TrimSpace(out.NextStep)
	out.Outline = strings.TrimSpace(out.Outline)
	out.Body = strings.TrimSpace(out.Body)
	if out.Headline == "" && out.Title != "" {
		out.Headline = out.Title
	}
	if out.Title == "" && out.Headline != "" {
		out.Title = out.Headline
	}
	out.Bullets = cleanStringList(out.Bullets)
	out.Highlights = cleanStringList(out.Highlights)
	out.Tags = NormalizeAutoTags(out.Tags, MaxAutoTags)
	return out
}

func hasSummaryContent(out AgentSummaryOutput) bool {
	return out.Title != "" || out.Headline != "" || out.Summary != "" ||
		out.Outline != "" || out.Body != "" || len(out.Bullets) > 0
}

func cleanStringList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func stringField(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func extractFencedJSON(text string) string {
	for _, fence := range []string{"```json", "```JSON", "```"} {
		idx := strings.Index(text, fence)
		if idx < 0 {
			continue
		}
		rest := text[idx+len(fence):]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			if candidate := strings.TrimSpace(rest[:end]); candidate != "" {
				return candidate
			}
		}
	}
	return ""
}

func extractBalancedJSONObject(text string) string {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return ""
	}
	depth := 0
	inStr := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return strings.TrimSpace(text[start : i+1])
			}
		}
	}
	return ""
}

// FormatAgentTurnSummary formats structured agent summary output into up to 3 crisp lines for turn.summary.
func FormatAgentTurnSummary(out AgentSummaryOutput) string {
	out = normalizeAgentSummaryOutput(out)
	var lines []string
	add := func(s string) {
		t := trimLine(s, 120)
		if t == "" || slices.Contains(lines, t) {
			return
		}
		if len(lines) < 3 {
			lines = append(lines, t)
		}
	}
	if out.Headline != "" {
		add(out.Headline)
	}
	for _, sl := range meaningfulLines(out.Summary) {
		add(sl)
	}
	for _, bl := range out.Bullets {
		add(bl)
	}
	if out.NextStep != "" && len(lines) < 3 {
		add("Next: " + out.NextStep)
	}
	return strings.Join(lines, "\n")
}

// FormatAgentReportBody renders an AgentSummaryOutput into low-cognitive-load outline & Markdown body.
func FormatAgentReportBody(out AgentSummaryOutput, meta map[string]string) (string, string) {
	out = normalizeAgentSummaryOutput(out)
	var outlineLines []string
	if out.Outline != "" {
		outlineLines = meaningfulLines(out.Outline)
	} else {
		for _, bl := range out.Bullets {
			if len(outlineLines) >= 3 {
				break
			}
			outlineLines = append(outlineLines, "- "+trimLine(bl, 96))
		}
		if len(outlineLines) == 0 && out.Headline != "" {
			outlineLines = append(outlineLines, "- "+trimLine(out.Headline, 96))
		}
		if len(outlineLines) == 0 && out.Summary != "" {
			outlineLines = append(outlineLines, "- "+trimLine(firstMeaningfulLine(out.Summary), 96))
		}
		if out.NextStep != "" && len(outlineLines) < 3 {
			outlineLines = append(outlineLines, "- Next: "+trimLine(out.NextStep, 90))
		}
	}
	outline := strings.Join(outlineLines, "\n")

	if out.Body != "" {
		return outline, out.Body
	}
	var b strings.Builder
	b.WriteString("## Outline\n")
	for _, line := range outlineLines {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n## Summary\n")
	if out.Headline != "" {
		b.WriteString("- **Headline:** " + out.Headline + "\n")
	}
	if out.Status != "" {
		b.WriteString("- **Status:** " + out.Status + "\n")
	}
	if ref := strings.TrimSpace(meta["targetRef"]); ref != "" {
		b.WriteString("- **Target:** `" + ref + "`\n")
	}
	if out.Summary != "" {
		for _, line := range meaningfulLines(out.Summary) {
			b.WriteString("- " + line + "\n")
		}
	}
	if len(out.Bullets) > 0 {
		b.WriteString("\n## Key Points\n")
		for _, bl := range out.Bullets {
			b.WriteString("- " + bl + "\n")
		}
	}
	if len(out.Highlights) > 0 {
		b.WriteString("\n## Highlights\n")
		for _, hl := range out.Highlights {
			b.WriteString("- " + hl + "\n")
		}
	}
	if out.NextStep != "" {
		b.WriteString("\n## Next Step\n- " + out.NextStep + "\n")
	}
	return outline, strings.TrimSpace(b.String())
}

func firstMeaningfulLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func meaningfulLines(s string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func trimLine(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

// SavedSummaryPrompt captures a resolved saved `prompt` record's template and optional overrides.
type SavedSummaryPrompt struct {
	ID       string
	Template string
	Model    string
	Harness  string
}

// ExtractSummaryPrompt extracts template and model/harness overrides from a `prompt` record.
func ExtractSummaryPrompt(rec Record) SavedSummaryPrompt {
	return SavedSummaryPrompt{
		ID:       rec.ID,
		Template: strings.TrimSpace(cmp.Or(rec.StringProp("body"), rec.StringProp("template"), rec.StringProp("prompt"))),
		Model:    strings.TrimSpace(rec.StringProp("model")),
		Harness:  strings.TrimSpace(rec.StringProp("harness")),
	}
}

// SelectRelatedSummaryPrompt selects a scope-matching (or unscoped) prompt from records linked via `summary_prompt`.
func SelectRelatedSummaryPrompt(scope string, prompts []Record) (SavedSummaryPrompt, bool) {
	var fallback *Record
	for i := range prompts {
		rec := prompts[i]
		pScope := NormalizeSummaryScope(cmp.Or(rec.StringProp("scope"), rec.StringProp("targetKind")))
		if pScope == scope {
			return ExtractSummaryPrompt(rec), true
		}
		if pScope == "" && fallback == nil {
			cp := rec
			fallback = &cp
		}
	}
	if fallback != nil {
		return ExtractSummaryPrompt(*fallback), true
	}
	return SavedSummaryPrompt{}, false
}

// SelectSummaryPrompt picks the best matching saved `prompt` record for (scope, projID).
// Project-specific and scope-specific matches score higher than unscoped/global summary prompts.
func SelectSummaryPrompt(scope, projID string, prompts []Record) (SavedSummaryPrompt, bool) {
	bestScore := 0
	var best Record
	for _, p := range prompts {
		pScope := NormalizeSummaryScope(cmp.Or(p.StringProp("scope"), p.StringProp("targetKind")))
		isSummary := strings.EqualFold(p.StringProp("purpose"), "summary") ||
			strings.EqualFold(p.StringProp("role"), "summary") ||
			strings.EqualFold(p.StringProp("category"), "summary") ||
			p.HasTag("summary") || p.HasTag("summary_prompt")
		if pScope == "" && !isSummary {
			continue
		}
		if pScope != "" && pScope != scope {
			continue
		}
		pProj := strings.TrimSpace(p.StringProp("projectId"))
		if pProj != "" && pProj != projID {
			continue
		}
		score := 1
		if pScope == scope {
			score += 2
		}
		if pProj != "" && pProj == projID {
			score += 4
		}
		if score > bestScore {
			bestScore = score
			best = p
		}
	}
	if bestScore == 0 {
		return SavedSummaryPrompt{}, false
	}
	return ExtractSummaryPrompt(best), true
}

// AgentOutputFromRecord reads MCP-written summary fields from a summary_report record.
func AgentOutputFromRecord(rec Record, fallbackTitle string) (AgentSummaryOutput, bool) {
	if strings.TrimSpace(cmp.Or(rec.StringProp("summary"), rec.StringProp("headline"), rec.StringProp("body"))) == "" {
		return AgentSummaryOutput{}, false
	}
	return AgentSummaryOutput{
		Title:      cmp.Or(rec.Title(), fallbackTitle),
		Headline:   cmp.Or(rec.StringProp("headline"), rec.Title(), fallbackTitle),
		Summary:    rec.StringProp("summary"),
		Bullets:    RecordStringSlice(rec.Props["bullets"]),
		NextStep:   rec.StringProp("nextStep"),
		Highlights: RecordStringSlice(rec.Props["highlights"]),
		Tags:       NormalizeAutoTags(RecordStringSlice(rec.Props["tags"]), MaxAutoTags),
		Outline:    rec.StringProp("outline"),
		Body:       rec.StringProp("body"),
		Status:     cmp.Or(rec.StringProp("agentStatus"), "done"),
	}, true
}

// RecordStringSlice converts a stored string-slice property ([]string or []any) into []string.
func RecordStringSlice(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return cleanStringList(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(FormatValue(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// SummaryRunPropsInput carries pure metadata for building summary_report property maps.
type SummaryRunPropsInput struct {
	Scope, TargetID, TargetRef, PaneID, TaskID, LaneID, ProjectID string
	Mode, Harness, Model, WriteMode, PromptID                     string
	Status, Error, CompletedAt                                    string
	DurationMs                                                    int64
	Fallback, PreserveContent                                     bool
	Heuristic                                                     PaneSummaryOutput
	Final                                                         AgentSummaryOutput
}

// BuildSummaryQueuedProps constructs the initial queued summary_report property map.
func BuildSummaryQueuedProps(in SummaryRunPropsInput) map[string]any {
	return map[string]any{
		"title": in.Heuristic.Title, "scope": in.Scope, "targetKind": in.Scope, "targetId": in.TargetID,
		"targetRef": in.TargetRef, "sourceKind": in.Scope, "sourceId": in.TargetID,
		"paneId": in.PaneID, "taskId": in.TaskID, "laneId": in.LaneID, "projectId": in.ProjectID, "read": false,
		"status": SummaryStatusQueued, "mode": in.Mode, "harness": in.Harness,
		"model": in.Model, "writeMode": in.WriteMode, "promptId": in.PromptID,
		"error": "", "fallback": false, "turnIds": in.Heuristic.TurnIDs, "turnCount": len(in.Heuristic.TurnIDs),
		"docCount": in.Heuristic.DocCount, "linkCount": in.Heuristic.LinkCount,
		"serviceCount": in.Heuristic.ServiceCount, "links": in.Heuristic.Links,
	}
}

// BuildSummaryFinalPatch constructs the terminal (done|failed) summary_report patch map.
func BuildSummaryFinalPatch(in SummaryRunPropsInput) map[string]any {
	patch := map[string]any{
		"status": in.Status, "mode": in.Mode, "harness": in.Harness, "model": in.Model,
		"writeMode": in.WriteMode, "promptId": in.PromptID, "durationMs": in.DurationMs,
		"fallback": in.Fallback, "error": in.Error, "completedAt": in.CompletedAt,
	}
	if in.PreserveContent {
		return patch
	}
	outline, body := in.Final.Outline, in.Final.Body
	if outline == "" || body == "" {
		fmtOutline, fmtBody := FormatAgentReportBody(in.Final, map[string]string{"targetRef": in.TargetRef})
		outline, body = cmp.Or(outline, fmtOutline), cmp.Or(body, fmtBody)
	}
	patch["title"] = cmp.Or(in.Final.Title, in.Heuristic.Title)
	patch["headline"] = cmp.Or(in.Final.Headline, in.Final.Title, in.Heuristic.Title)
	patch["summary"] = cmp.Or(in.Final.Summary, in.Final.Headline)
	patch["bullets"] = in.Final.Bullets
	patch["nextStep"] = in.Final.NextStep
	patch["highlights"] = in.Final.Highlights
	patch["agentStatus"] = in.Final.Status
	patch["outline"] = outline
	patch["body"] = body
	return patch
}
