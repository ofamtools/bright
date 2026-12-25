package signals

import (
	"regexp"
	"strings"
)

// The steps of a conversation that a tool's hook can report.
const (
	stepPrompt    = "prompt"
	stepAnswer    = "answer"
	stepFailure   = "failure"
	stepInterrupt = "interrupt"
	stepEnd       = "end"
)

// isToolPayload reports whether m is an event as Claude Code, Codex, Gemini CLI or
// Antigravity CLI sends it, not one in Bright's own format.
func isToolPayload(m map[string]any) bool {
	return firstString(m, "hook_event_name", "hookEventName") != ""
}

// readToolEvent sets what a tool's event says about the main conversation. Events of
// subagents and of single tool calls say nothing about its prompt or its answer.
func readToolEvent(m map[string]any, ev *HookEvent) {
	ev.tool = true
	ev.Event = firstString(m, "hook_event_name", "hookEventName")
	ev.SessionID = firstString(m, "session_id", "conversationId")
	ev.PromptID = firstString(m, "prompt_id", "turn_id")
	ev.TranscriptPath = firstString(m, "transcript_path", "transcriptPath")
	ev.State, ev.Summary, ev.Response, ev.Prompt = "", "", "", ""
	if firstString(m, "agent_id") != "" {
		ev.subagent = true
		return
	}

	switch ev.Event {
	case "UserPromptSubmit", "BeforeAgent":
		ev.step, ev.State, ev.Prompt = stepPrompt, "running", firstString(m, "prompt")
	case "PreInvocation":
		// Antigravity runs it before every model call; only the first one follows a prompt.
		ev.State = "running"
		if intFromMap(m, "invocationNum") == 0 {
			ev.step, ev.Prompt = stepPrompt, firstString(m, "lastUserInput")
		}
	case "Stop", "AfterAgent":
		ev.step, ev.State = stepAnswer, "done"
		ev.Response = firstString(m, "last_assistant_message", "prompt_response")
		ev.Prompt = firstString(m, "prompt")
		tasks, _ := m["background_tasks"].([]any)
		idle, told := m["fullyIdle"].(bool)
		// Antigravity leaves out fullyIdle when it is false.
		ev.background = len(tasks) > 0 || (ev.Harness == "antigravity" && !(told && idle))
		switch firstString(m, "terminationReason") {
		case "ERROR":
			ev.State = "failed"
		case "USER_CANCELED":
			ev.step, ev.State = stepInterrupt, "idle"
		}
	case "StopFailure":
		ev.step, ev.State, ev.Response = stepFailure, "failed", firstString(m, "last_assistant_message")
	case "Interrupt":
		ev.step, ev.State = stepInterrupt, "idle"
	case "SessionEnd":
		ev.step, ev.State = stepEnd, "idle"
	case "PermissionRequest":
		ev.State = "needs_input"
	case "Notification":
		switch firstString(m, "notification_type") {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "ToolPermission":
			ev.State = "needs_input"
		case "idle_prompt":
			ev.State = "idle"
		}
	case "PreToolUse", "PostToolUse", "PostToolUseFailure", "BeforeTool", "AfterTool", "PostInvocation":
		ev.State = "running"
	}
}

// hookTool is the plain name of a tool, or "" for one that has no hooks of ours.
func hookTool(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	case "gemini", "gemini-cli":
		return "gemini"
	case "antigravity", "agy":
		return "antigravity"
	}
	return ""
}

var (
	rePastedMark = regexp.MustCompile(`(?m)^</?pasted_content(?: [^>\n]*)?>[ \t]*\n?`)
	reTagStart   = regexp.MustCompile(`^<([A-Za-z][\w-]*)(?:\s[^>\n]*)?>`)
	reTagEnd     = regexp.MustCompile(`</([A-Za-z][\w-]*)>$`)
	reToolNote   = regexp.MustCompile(`^\[(?:Request interrupted by user[^\]\n]*|Image: original [^\]\n]*)\]`)
)

// injectedTags hold text that a tool adds around a prompt. The person did not type it.
var injectedTags = map[string]bool{
	"system-reminder": true, "task-notification": true, "agent-message": true,
	"teammate-message": true, "cross-session-message": true, "user-prompt-submit-hook": true,
	"local-command-caveat": true, "local-command-stdout": true, "local-command-stderr": true,
	"bash-stdout": true, "bash-stderr": true, "command-message": true, "command-contents": true,
	"ide_opened_file": true, "ide_selection": true, "ide_diagnostics": true,
	"environment_context": true, "user_instructions": true, "turn_aborted": true,
	"ADDITIONAL_METADATA": true, "USER_SETTINGS_CHANGE": true,
}

// wrapperTags hold the person's own text.
var wrapperTags = map[string]string{
	"USER_REQUEST": "", "user_query": "", "send_user_message_question_reply": "",
	"bash-input": "! ", "command-name": "", "command-args": "",
}

// typedPrompt is what the person typed: the prompt without the text that the tool put
// around it. It is "" for a message that is only such text.
func typedPrompt(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if strings.HasPrefix(s, "[SYSTEM NOTIFICATION") || strings.HasPrefix(s, "Another Claude session sent a message:") {
		if at := strings.Index(s, "\n<"); at > 0 {
			s = s[at+1:]
		}
	}
	s = strings.TrimSpace(rePastedMark.ReplaceAllString(s, ""))

	var typed []string // text taken out of wrappers at the start
	for s != "" {
		if note := reToolNote.FindString(s); note != "" {
			s = strings.TrimSpace(s[len(note):])
			continue
		}
		m := reTagStart.FindStringSubmatch(s)
		if m == nil {
			break
		}
		lead, wrapper := wrapperTags[m[1]]
		if !wrapper && !injectedTags[m[1]] {
			break
		}
		inner, rest, closed := strings.Cut(s[len(m[0]):], "</"+m[1]+">")
		if !closed {
			break
		}
		if inner = strings.TrimSpace(inner); wrapper && inner != "" {
			typed = append(typed, lead+inner)
		}
		s = strings.TrimSpace(rest)
	}
	for s != "" {
		m := reTagEnd.FindStringSubmatch(s)
		if m == nil || !injectedTags[m[1]] {
			break
		}
		at := strings.LastIndex(s, "<"+m[1]+">")
		if at < 0 {
			break
		}
		s = strings.TrimSpace(s[:at])
	}
	if s != "" {
		typed = append(typed, s)
	}
	return strings.Join(typed, " ")
}
