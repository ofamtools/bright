package signals

import (
	"bright/internal/transcript"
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
	ev.detached, _ = m["detached"].(bool)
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
		ev.final = !ev.background && saysWhenOver(ev.Harness)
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

// saysWhenOver reports whether the Stop event of a tool tells if helpers that the agent started
// still run. Codex and Gemini do not tell; omp has no hooks.
func saysWhenOver(tool string) bool {
	tool = hookTool(tool)
	return tool == "claude" || tool == "antigravity"
}

// hookTool is the plain name of a tool, or "" for one that has no hooks of ours.
func hookTool(name string) string { return transcript.Tool(name) }

// typedPrompt is what the person typed, without the text that a tool put around it.
func typedPrompt(raw string) string { return transcript.Typed(raw) }
