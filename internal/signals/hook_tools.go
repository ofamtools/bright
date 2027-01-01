package signals

import (
	"ofam.dev/o-agentkit/transcript"
)

// The steps of a conversation that a tool's hook can report.
const (
	stepPrompt    = "prompt"
	stepAnswer    = "answer"
	stepFailure   = "failure"
	stepInterrupt = "interrupt"
	stepEnd       = "end"
)

// isToolPayload reports whether m is an event as Claude Code, Codex, Gemini CLI,
// Antigravity CLI, Oh My Pi (omp), or Pi sends it, not one in Mabuchii's own format.
func isToolPayload(m map[string]any) bool {
	return firstString(m, "hook_event_name", "hookEventName") != ""
}

// readToolEvent sets what a tool's event says about the main conversation. Events of
// subagents and of single tool calls say nothing about its prompt or its answer.
func readToolEvent(m map[string]any, ev *HookEvent) {
	ev.tool = true
	ev.Event = firstString(m, "hook_event_name", "hookEventName")
	ev.SessionID = firstString(m, "session_id", "sessionId", "conversationId")
	ev.PromptID = firstString(m, "prompt_id", "promptId", "turn_id", "turnId")
	ev.TranscriptPath = firstString(m, "transcript_path", "transcriptPath")
	ev.detached, _ = m["detached"].(bool)
	ev.State, ev.Summary, ev.Response, ev.Prompt = "", "", "", ""
	if firstString(m, "agent_id") != "" || ev.Event == "SubagentStart" || ev.Event == "SubagentStop" {
		ev.subagent = true
		ev.subagentID = firstString(m, "agent_id", "agentId", "subagent_id", "subagentId")
		ev.subagentName = firstString(m, "agent_type", "subagent_type", "role", "name", "description")
		ev.subagentTranscript = firstString(m, "agent_transcript_path", "agentTranscriptPath")
		ev.subagentAsks = asksPermission(m, ev.Event)
		return
	}

	switch ev.Event {
	case "UserPromptSubmit", "BeforeAgent", "before_agent_start":
		ev.step, ev.State, ev.Prompt = stepPrompt, "running", firstString(m, "prompt")
	case "agent_start", "turn_start":
		ev.State = "running"
		if prompt := firstString(m, "prompt"); prompt != "" {
			ev.step, ev.Prompt = stepPrompt, prompt
		}
	case "turn_end":
		ev.State = "running"
		switch firstString(m, "terminationReason") {
		case "ERROR":
			ev.step, ev.State = stepFailure, "failed"
		case "USER_CANCELED":
			ev.step, ev.State = stepInterrupt, "idle"
		}
	case "PreInvocation":
		// Antigravity runs it before every model call; only the first one follows a prompt.
		ev.State = "running"
		if intFromMap(m, "invocationNum") == 0 {
			ev.step, ev.Prompt = stepPrompt, firstString(m, "lastUserInput")
		}
	case "Stop", "AfterAgent", "agent_end":
		ev.step, ev.State = stepAnswer, "done"
		ev.Response = firstString(m, "last_assistant_message", "prompt_response", "response")
		ev.Prompt = firstString(m, "prompt")
		listed, says := m["background_tasks"]
		tasks, _ := listed.([]any)
		idle, told := m["fullyIdle"].(bool)
		// Antigravity leaves out fullyIdle when it is false.
		ev.background = len(tasks) > 0 || (ev.Harness == "antigravity" && !(told && idle)) || (told && !idle)
		ev.final = !ev.background && (says || idle) // else only quiet tells that it is over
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
	case "session_start":
		if busy, _ := m["busy"].(bool); busy {
			ev.State = "running"
		} else {
			ev.State = "idle"
		}
	case "SessionEnd", "session_shutdown", "session_end":
		ev.step, ev.State = stepEnd, "idle"
		ev.endReason = firstString(m, "reason")
		ev.goesOn = ev.endReason == "clear" || ev.endReason == "resume" || ev.endReason == "new" || ev.endReason == "reload" || ev.endReason == "fork"
	case "PermissionRequest", "tool_approval_requested", "plan_review_requested":
		ev.State = "needs_input"
	case "Notification":
		if asksPermission(m, ev.Event) {
			ev.State = "needs_input"
		} else if firstString(m, "notification_type") == "idle_prompt" {
			ev.State = "idle"
		}
	case "PreToolUse", "PostToolUse", "PostToolUseFailure", "BeforeTool", "AfterTool", "PostInvocation",
		"tool_execution_start", "tool_execution_end", "tool_start", "tool_end", "tool_approval_resolved":
		ev.State = "running"
	}
}

// asksPermission reports whether the event says that a person has to allow or answer something.
func asksPermission(m map[string]any, event string) bool {
	switch event {
	case "PermissionRequest", "tool_approval_requested", "plan_review_requested":
		return true
	case "Notification":
		switch firstString(m, "notification_type") {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "ToolPermission":
			return true
		}
	}
	return false
}

// hookTool is the plain name of a tool, or "" for one that has no hooks of ours.
func hookTool(name string) string { return transcript.Tool(name) }

// typedPrompt is what the person typed, without the text that a tool put around it.
func typedPrompt(raw string) string { return transcript.Typed(raw) }
