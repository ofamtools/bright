package signals

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// HookLink is a structured URL reported by an agent hook.
type HookLink struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
	Topic string `json:"topic,omitempty"`
}

// HookPR is a structured pull request reported by an agent hook.
type HookPR struct {
	URL    string `json:"url,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Number int    `json:"number,omitempty"`
	Title  string `json:"title,omitempty"`
	Branch string `json:"branch,omitempty"`
	Status string `json:"status,omitempty"`
	Checks string `json:"checks,omitempty"`
}

// HookQuestion is a structured question or Q&A reported by an agent hook.
type HookQuestion struct {
	Title       string   `json:"title,omitempty"`
	Question    string   `json:"question,omitempty"`
	Details     string   `json:"details,omitempty"`
	Direction   string   `json:"direction,omitempty"` // "from_agent" or "from_user"
	Status      string   `json:"status,omitempty"`
	Answer      string   `json:"answer,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	Recommended string   `json:"recommended,omitempty"`
}

// HookCommand is a structured shell command result reported by an agent hook.
type HookCommand struct {
	Title    string `json:"title,omitempty"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	Output   string `json:"output,omitempty"`
}

// HookService is a structured local service reported by an agent hook.
type HookService struct {
	Title   string `json:"title,omitempty"`
	URL     string `json:"url"`
	Port    int    `json:"port,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Command string `json:"command,omitempty"`
	Status  string `json:"status,omitempty"`
}

// HookArtifact is a generic typed artifact reported by an agent hook.
type HookArtifact struct {
	Kind   string `json:"kind"`
	Title  string `json:"title,omitempty"`
	Path   string `json:"path,omitempty"`
	URL    string `json:"url,omitempty"`
	Format string `json:"format,omitempty"`
	Body   string `json:"body,omitempty"`
}

// HookEvent is a normalized structured lifecycle and artifact event reported by a
// CLI agent hook (native mabuchii, Claude Code, Codex, Antigravity, OMP, or custom).
type HookEvent struct {
	PaneID         string         `json:"paneId,omitempty"`
	TaskID         string         `json:"taskId,omitempty"`
	Harness        string         `json:"harness,omitempty"`
	Event          string         `json:"event,omitempty"`
	State          string         `json:"state,omitempty"`
	Summary        string         `json:"summary,omitempty"`
	Response       string         `json:"response,omitempty"`
	Prompt         string         `json:"prompt,omitempty"`
	TouchedFiles   []string       `json:"touchedFiles,omitempty"`
	Links          []HookLink     `json:"links,omitempty"`
	PRs            []HookPR       `json:"prs,omitempty"`
	Questions      []HookQuestion `json:"questions,omitempty"`
	CommandResults []HookCommand  `json:"commandResults,omitempty"`
	Services       []HookService  `json:"services,omitempty"`
	Artifacts      []HookArtifact `json:"artifacts,omitempty"`
	Timestamp      time.Time      `json:"timestamp,omitempty"`

	LaneID         string `json:"laneId,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	PromptID       string `json:"promptId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`

	tool               bool   // the event is in the tool's own format
	detached           bool   // it runs in the background, so the pane it names is only where it was born
	subagent           bool   // it is about a subagent, not the main conversation
	subagentID         string // subagent identifier (agent_id)
	subagentName       string // subagent role / agent_type / description
	subagentTranscript string // subagent transcript path when provided
	subagentAsks       bool   // it waits for a person to allow something
	step               string // what it says about the main conversation
	background         bool   // work goes on after this answer, so more may follow
	final              bool   // the tool said that no work goes on
	endReason          string // why this session ended, for matching a local command
	goesOn             bool   // the session ended, but the tool begins another one, as after /clear
}

// HookIngestResult summarizes everything persisted by Extractor.IngestHook.
type HookIngestResult struct {
	TookPrompt bool `json:"-"` // the tool just took in a prompt of its main conversation
	EndedTurn  bool `json:"-"` // the main conversation is free again
	// The tool itself is gone, not only its conversation as after /clear.
	EndedSession bool `json:"-"`

	PaneID      string         `json:"paneId"`
	TaskID      string         `json:"taskId,omitempty"`
	LaneID      string         `json:"laneId,omitempty"`
	State       string         `json:"state,omitempty"`
	TurnID      string         `json:"turnId,omitempty"`
	Created     int            `json:"created"`
	Updated     int            `json:"updated"`
	CapturedRef []domain.Ref   `json:"capturedRefs,omitempty"`
	Items       []CapturedItem `json:"items,omitempty"`
}

// ParseHookPayload normalizes raw JSON from native mabuchii hooks, from the hooks of Claude
// Code, Codex, Gemini CLI and Antigravity CLI (see hook_tools.go), or from Codex notify
// into a single structured HookEvent.
func ParseHookPayload(raw []byte) (HookEvent, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return HookEvent{}, errors.New("empty hook payload")
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return HookEvent{}, fmt.Errorf("decode hook payload: %w", err)
	}
	return ParseHookMap(m)
}

// ParseHookMap normalizes a decoded JSON object into a HookEvent.
func ParseHookMap(m map[string]any) (HookEvent, error) {
	if len(m) == 0 {
		return HookEvent{}, errors.New("empty hook payload")
	}
	ev := HookEvent{
		PaneID:         firstString(m, "paneId", "pane_id", "pane"),
		TaskID:         firstString(m, "taskId", "task_id", "task"),
		LaneID:         firstString(m, "laneId", "lane_id", "lane"),
		Harness:        firstString(m, "harness", "agent"),
		Event:          firstString(m, "event", "hook_event_name", "hookEvent", "type"),
		State:          strings.ToLower(firstString(m, "state", "status")),
		Summary:        firstString(m, "summary", "last_assistant_message", "last-assistant-message", "message"),
		Response:       firstString(m, "response", "output", "assistant_response"),
		Prompt:         firstString(m, "prompt", "user_prompt"),
		SessionID:      firstString(m, "sessionId", "session_id", "conversationId"),
		TranscriptPath: firstString(m, "transcriptPath", "transcript_path"),
	}

	if ts := firstString(m, "timestamp", "time"); ts != "" {
		if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			ev.Timestamp = parsed
		}
	}

	// Codex `input-messages` array fallback for prompt.
	if ev.Prompt == "" {
		if msgs := stringListFromAny(m["input-messages"]); len(msgs) > 0 {
			ev.Prompt = msgs[len(msgs)-1]
		}
	}

	// Infer lifecycle state from the event name when state wasn't explicit.
	if isToolPayload(m) {
		readToolEvent(m, &ev)
	} else if ev.State == "" && ev.Event != "" {
		switch strings.ToLower(ev.Event) {
		case "stop", "subagentstop", "agent-turn-complete", "turn_complete", "turn_end", "turn.done", "done":
			ev.State = "done"
		case "notification", "permission_request", "permissionrequest", "needs_input":
			ev.State = "needs_input"
		case "pretooluse", "posttooluse", "userpromptsubmit", "beforeagent", "running", "start":
			ev.State = "running"
		case "error", "failed", "posttoolusefailure":
			ev.State = "failed"
		}
	}
	if ev.State == "needs_input" && !ev.tool {
		if nt := strings.ToLower(firstString(m, "notification_type")); nt == "idle_prompt" && !reAgentAsk.MatchString(ev.Summary) {
			ev.State = "idle"
		}
	}

	ev.TouchedFiles = appendUniqueStrings(ev.TouchedFiles, extractFileList(m["touchedFiles"])...)
	ev.TouchedFiles = appendUniqueStrings(ev.TouchedFiles, extractFileList(m["touched_files"])...)
	ev.TouchedFiles = appendUniqueStrings(ev.TouchedFiles, extractFileList(m["files"])...)
	ev.Links = append(ev.Links, parseHookLinks(m["links"])...)
	ev.Links = append(ev.Links, parseHookLinks(m["urls"])...)
	ev.PRs = append(ev.PRs, parseHookPRs(m["prs"])...)
	ev.PRs = append(ev.PRs, parseHookPRs(m["pullRequests"])...)
	ev.PRs = append(ev.PRs, parseHookPRs(m["pull_requests"])...)
	ev.Questions = append(ev.Questions, parseHookQuestions(m["questions"])...)
	ev.CommandResults = append(ev.CommandResults, parseHookCommands(m["commandResults"])...)
	ev.CommandResults = append(ev.CommandResults, parseHookCommands(m["command_results"])...)
	ev.CommandResults = append(ev.CommandResults, parseHookCommands(m["commands"])...)
	ev.Services = append(ev.Services, parseHookServices(m["services"])...)
	ev.Artifacts = append(ev.Artifacts, parseHookArtifacts(m["artifacts"])...)

	// A permission request is about a call that has not run yet.
	if ev.Event != "PermissionRequest" && ev.Event != "tool_approval_requested" {
		parseClaudeToolPayload(m, &ev)
	}

	if ev.PaneID == "" && ev.Event == "" && ev.Summary == "" && ev.Response == "" && ev.Prompt == "" &&
		len(ev.TouchedFiles) == 0 && len(ev.Links) == 0 && len(ev.PRs) == 0 &&
		len(ev.Questions) == 0 && len(ev.CommandResults) == 0 && len(ev.Services) == 0 && len(ev.Artifacts) == 0 {
		return HookEvent{}, errors.New("hook payload contained no recognizable fields")
	}
	return ev, nil
}

func parseClaudeToolPayload(m map[string]any, ev *HookEvent) {
	toolName := firstString(m, "tool_name", "toolName")
	if toolName == "" {
		return
	}
	inMap, _ := m["tool_input"].(map[string]any)
	if inMap == nil {
		inMap, _ = m["toolInput"].(map[string]any)
	}
	respMap, _ := m["tool_response"].(map[string]any)
	if respMap == nil {
		respMap, _ = m["toolResponse"].(map[string]any)
	}

	switch strings.ToLower(toolName) {
	case "edit", "write", "multiedit", "read", "notebookedit", "edit_file", "write_file":
		if fp := firstString(inMap, "file_path", "filePath", "path", "notebook_path"); fp != "" {
			ev.TouchedFiles = appendUniqueStrings(ev.TouchedFiles, fp)
		}
		if edits, ok := inMap["edits"].([]any); ok {
			for _, item := range edits {
				if em, ok := item.(map[string]any); ok {
					if fp := firstString(em, "file_path", "path"); fp != "" {
						ev.TouchedFiles = appendUniqueStrings(ev.TouchedFiles, fp)
					}
				}
			}
		}
	case "bash", "run_command", "shell":
		cmd := firstString(inMap, "command", "CommandLine", "cmd")
		if cmd != "" {
			hc := HookCommand{
				Title:    firstString(inMap, "description", "toolSummary"),
				Command:  cmd,
				Cwd:      firstString(inMap, "cwd"),
				ExitCode: intFromMap(respMap, "exit_code", "exitCode"),
				Output:   strings.TrimSpace(strings.Join(nonEmptyStrings(firstString(respMap, "stdout", "output"), firstString(respMap, "stderr")), "\n")),
			}
			ev.CommandResults = append(ev.CommandResults, hc)
		}
	case "askuserquestion", "ask_user_question":
		if inMap != nil {
			ev.Questions = append(ev.Questions, parseHookQuestions(inMap["questions"])...)
			if single := firstString(inMap, "question", "title"); single != "" {
				ev.Questions = append(ev.Questions, HookQuestion{
					Title:     single,
					Direction: "from_agent",
					Choices:   extractChoiceLabels(inMap["options"]),
				})
			}
		}
	}
}

func firstString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func intFromMap(m map[string]any, keys ...string) int {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				return parsed
			}
		}
	}
	return 0
}

func stringListFromAny(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		if ss, ok := v.([]string); ok {
			return ss
		}
		return nil
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func extractFileList(v any) []string {
	if v == nil {
		return nil
	}
	if ss, ok := v.([]string); ok {
		return ss
	}
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if t := strings.TrimSpace(x); t != "" {
				out = append(out, t)
			}
		case map[string]any:
			if fp := firstString(x, "path", "file_path", "filePath", "file"); fp != "" {
				out = append(out, fp)
			}
		}
	}
	return out
}

func parseHookLinks(v any) []HookLink {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookLink
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if u := strings.TrimSpace(x); u != "" {
				out = append(out, HookLink{URL: u})
			}
		case map[string]any:
			if u := firstString(x, "url", "href"); u != "" {
				out = append(out, HookLink{
					Title: firstString(x, "title", "label"),
					URL:   u,
					Topic: firstString(x, "topic"),
				})
			}
		}
	}
	return out
}

func parseHookPRs(v any) []HookPR {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookPR
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if u := strings.TrimSpace(x); u != "" {
				out = append(out, HookPR{URL: u})
			}
		case map[string]any:
			out = append(out, HookPR{
				URL:    firstString(x, "url"),
				Repo:   firstString(x, "repo"),
				Number: intFromMap(x, "number", "num"),
				Title:  firstString(x, "title"),
				Branch: firstString(x, "branch"),
				Status: firstString(x, "status"),
				Checks: firstString(x, "checks"),
			})
		}
	}
	return out
}

func parseHookQuestions(v any) []HookQuestion {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookQuestion
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if t := strings.TrimSpace(x); t != "" {
				out = append(out, HookQuestion{Title: t, Direction: "from_agent"})
			}
		case map[string]any:
			title := firstString(x, "title", "question", "text")
			if title == "" {
				continue
			}
			choices := stringListFromAny(x["choices"])
			if len(choices) == 0 {
				choices = extractChoiceLabels(x["options"])
			}
			out = append(out, HookQuestion{
				Title:       title,
				Details:     firstString(x, "details", "header", "context"),
				Direction:   firstString(x, "direction"),
				Status:      firstString(x, "status"),
				Answer:      firstString(x, "answer"),
				Choices:     choices,
				Recommended: firstString(x, "recommended"),
			})
		}
	}
	return out
}

func extractChoiceLabels(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if t := strings.TrimSpace(x); t != "" {
				out = append(out, t)
			}
		case map[string]any:
			if lbl := firstString(x, "label", "title", "value"); lbl != "" {
				out = append(out, lbl)
			}
		}
	}
	return out
}

func parseHookCommands(v any) []HookCommand {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookCommand
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if c := strings.TrimSpace(x); c != "" {
				out = append(out, HookCommand{Command: c})
			}
		case map[string]any:
			if c := firstString(x, "command", "cmd"); c != "" {
				out = append(out, HookCommand{
					Title:    firstString(x, "title", "description"),
					Command:  c,
					Cwd:      firstString(x, "cwd"),
					ExitCode: intFromMap(x, "exitCode", "exit_code"),
					Output:   firstString(x, "output", "stdout"),
				})
			}
		}
	}
	return out
}

func parseHookServices(v any) []HookService {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookService
	for _, item := range raw {
		switch x := item.(type) {
		case string:
			if u := strings.TrimSpace(x); u != "" {
				out = append(out, HookService{URL: u})
			}
		case map[string]any:
			out = append(out, HookService{
				Title:   firstString(x, "title"),
				URL:     firstString(x, "url"),
				Port:    intFromMap(x, "port"),
				PID:     intFromMap(x, "pid"),
				Command: firstString(x, "command", "cmd"),
				Status:  firstString(x, "status"),
			})
		}
	}
	return out
}

func parseHookArtifacts(v any) []HookArtifact {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []HookArtifact
	for _, item := range raw {
		if x, ok := item.(map[string]any); ok {
			out = append(out, HookArtifact{
				Kind:   firstString(x, "kind"),
				Title:  firstString(x, "title"),
				Path:   firstString(x, "path"),
				URL:    firstString(x, "url"),
				Format: firstString(x, "format"),
				Body:   firstString(x, "body"),
			})
		}
	}
	return out
}

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst))
	for _, s := range dst {
		seen[s] = true
	}
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		dst = append(dst, s)
	}
	return dst
}

func nonEmptyStrings(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	return out
}
