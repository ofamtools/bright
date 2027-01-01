package signals

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/transcript"
)

var (
	reMessageSender = regexp.MustCompile(`\bsender=([^\s\]>"]+)`)
	reTaskNotifID   = regexp.MustCompile(`<task-id>([^<]+)</task-id>`)
	reTaskNotifStat = regexp.MustCompile(`<status>([^<]+)</status>`)
	reTaskNotifUse  = regexp.MustCompile(`<tool-use-id>([^<]+)</tool-use-id>`)
	// The ID follows a colon or "=": the text also speaks of "the agentId below".
	reClaudeAgentID = regexp.MustCompile(`(?i)(?:agentId|agent_id)["']?\s*[:=]\s*["']?([A-Za-z0-9_-]{3,})`)
	reClaudeOutFile = regexp.MustCompile(`(?i)output_file["'\s:=]+([^\s"',}]+)`)
)

// transcriptSubagentScanner incrementally reads an agent's JSONL transcript to track
// live in-process subagents (Antigravity invoke_subagent / Claude Agent & Task calls).
// Strictly encapsulated: zero exported fields.
type transcriptSubagentScanner struct {
	tool      string
	path      string
	offset    int64
	size      int64
	modTime   time.Time
	active    map[string]domain.Subagent
	known     map[string]domain.Subagent
	pending   []domain.Subagent
	claudeIDs map[string]string          // background agentId -> tool_use_id
	claudeBg  map[string]bool            // tool_use_id -> launched in background
	done      map[string]domain.Subagent // ended, well or not

	agents  map[string]domain.Subagent // every Claude agent by its agent ID, so that one can be resumed
	sends   map[string]bool            // tool_use IDs of SendMessage calls
	resumed map[string]time.Time       // when an agent ID was resumed
	noticed map[[32]byte]bool          // task notifications read: one comes on several lines
}

func newTranscriptSubagentScanner() *transcriptSubagentScanner {
	return &transcriptSubagentScanner{
		active:    make(map[string]domain.Subagent),
		known:     make(map[string]domain.Subagent),
		claudeIDs: make(map[string]string),
		claudeBg:  make(map[string]bool),
		done:      make(map[string]domain.Subagent),

		agents:  make(map[string]domain.Subagent),
		sends:   make(map[string]bool),
		resumed: make(map[string]time.Time),
		noticed: make(map[[32]byte]bool),
	}
}

func (s *transcriptSubagentScanner) reset(tool, path string) {
	s.tool = tool
	s.path = path
	s.offset = 0
	s.size = 0
	s.modTime = time.Time{}
	clear(s.active)
	clear(s.known)
	s.pending = nil
	clear(s.claudeIDs)
	clear(s.claudeBg)
	clear(s.done)
	clear(s.agents)
	clear(s.sends)
	clear(s.resumed)
	clear(s.noticed)
}

// idOf is the ID under which a subagent is listed, for the agent ID that hooks and notices use.
func (s *transcriptSubagentScanner) idOf(id string) string {
	if _, ok := s.active[id]; ok {
		return id
	}
	return s.claudeIDs[id]
}

// endedOnes are those that ended, by ID. Who reads them drops the ones that are too old.
func (s *transcriptSubagentScanner) endedOnes() map[string]domain.Subagent { return s.done }

// finish drops a subagent that ended, and keeps how it did. An end without a time is not kept.
func (s *transcriptSubagentScanner) finish(id string, state domain.SubagentState, at time.Time) bool {
	listed := s.idOf(id)
	sub, ok := s.active[listed]
	if !s.dropID(id) || !ok {
		return false
	}
	if !at.IsZero() {
		sub.State, sub.Since = state, at
		s.done[listed] = sub
	}
	return true
}

func (s *transcriptSubagentScanner) count() int { return len(s.active) }

func (s *transcriptSubagentScanner) list() []domain.Subagent {
	if len(s.active) == 0 {
		return nil
	}
	out := make([]domain.Subagent, 0, len(s.active))
	for _, sub := range s.active {
		out = append(out, sub)
	}
	return out
}

func (s *transcriptSubagentScanner) dropID(id string) bool {
	if _, ok := s.active[id]; ok {
		delete(s.active, id)
		delete(s.claudeBg, id)
		return true
	}
	if toolID, ok := s.claudeIDs[id]; ok {
		delete(s.claudeIDs, id)
		delete(s.claudeBg, toolID)
		if _, had := s.active[toolID]; had {
			delete(s.active, toolID)
			return true
		}
	}
	return false
}

func (s *transcriptSubagentScanner) scan(paneID, harness, path string, stopped map[string]time.Time) bool {
	tool := transcript.Tool(harness)
	if tool == "" {
		tool = inferSubagentTranscriptTool(path)
	}
	if tool != "antigravity" && tool != "claude" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if s.path == path && s.tool == tool && info.Size() == s.size && info.ModTime().Equal(s.modTime) {
		return false
	}
	before := subagentSnapshotKey(s.active) + "#" + subagentSnapshotKey(s.done)
	if s.path != path || s.tool != tool || info.Size() < s.offset {
		s.reset(tool, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if s.offset > 0 {
		if _, err := f.Seek(s.offset, io.SeekStart); err != nil {
			return false
		}
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	cut := bytes.LastIndexByte(raw, '\n')
	if cut >= 0 {
		complete := raw[:cut]
		s.offset += int64(cut + 1)
		for line := range bytes.SplitSeq(complete, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			switch tool {
			case "antigravity":
				s.readAntigravityLine(paneID, line)
			case "claude":
				s.readClaudeLine(paneID, line)
			}
		}
	}
	s.size = info.Size()
	s.modTime = info.ModTime()
	for id, at := range stopped {
		if s.resumed[id].After(at) {
			delete(stopped, id) // it was resumed after that stop
			continue
		}
		s.dropID(id)
	}
	return subagentSnapshotKey(s.active)+"#"+subagentSnapshotKey(s.done) != before
}

func inferSubagentTranscriptTool(path string) string {
	clean := filepath.ToSlash(path)
	switch {
	case strings.Contains(clean, "/antigravity-cli/"):
		return "antigravity"
	case strings.Contains(clean, "/.claude/"):
		return "claude"
	default:
		return ""
	}
}

func (s *transcriptSubagentScanner) readAntigravityLine(paneID string, line []byte) {
	// Fast-path filter: skip lines unrelated to subagent lifecycle.
	if !bytes.Contains(line, []byte("invoke_subagent")) &&
		!bytes.Contains(line, []byte("manage_subagents")) &&
		!bytes.Contains(line, []byte("send_message")) &&
		!bytes.Contains(line, []byte("conversationId")) &&
		!bytes.Contains(line, []byte("SYSTEM_MESSAGE")) {
		return
	}
	var rec struct {
		Type      string          `json:"type"`
		CreatedAt time.Time       `json:"created_at"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []struct {
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &rec) != nil {
		return
	}
	switch rec.Type {
	case "PLANNER_RESPONSE":
		s.pending = nil
		for _, tc := range rec.ToolCalls {
			switch tc.Name {
			case "invoke_subagent":
				role := unquoteAnyString(tc.Args["Role"])
				typeName := unquoteAnyString(tc.Args["TypeName"])
				s.pending = append(s.pending, domain.Subagent{
					PaneID:    paneID,
					Name:      cmp.Or(role, typeName, "subagent"),
					Source:    "transcript",
					StartedAt: rec.CreatedAt,
				})
			case "send_message":
				recipient := unquoteAnyString(tc.Args["Recipient"])
				if prev, ok := s.known[recipient]; ok {
					if !rec.CreatedAt.IsZero() {
						prev.StartedAt = rec.CreatedAt
					}
					s.active[recipient] = prev
					delete(s.done, recipient)
				}
			case "manage_subagents":
				action := strings.ToLower(unquoteAnyString(tc.Args["Action"]))
				switch action {
				case "kill_all":
					for _, id := range slices.Collect(maps.Keys(s.active)) {
						s.finish(id, domain.SubagentFailed, rec.CreatedAt)
					}
				case "kill":
					for _, id := range parseArgStringList(tc.Args["ConversationIds"]) {
						s.finish(id, domain.SubagentFailed, rec.CreatedAt)
					}
				}
			}
		}

	case "GENERIC":
		text := decodeJSONText(rec.Content)
		convID, logURI := parseCreatedSubagentResult(text)
		if convID == "" {
			return
		}
		name := shortSubagentID(convID)
		startedAt := rec.CreatedAt
		if len(s.pending) > 0 {
			head := s.pending[0]
			s.pending = s.pending[1:]
			name = cmp.Or(head.Name, name)
			if !head.StartedAt.IsZero() {
				startedAt = head.StartedAt
			}
		}
		sub := domain.Subagent{
			ID:             convID,
			PaneID:         paneID,
			Name:           name,
			Source:         "transcript",
			TranscriptPath: fileURIToPath(logURI),
			StartedAt:      startedAt,
		}
		s.known[convID] = sub
		s.active[convID] = sub
		delete(s.done, convID)

	case "SYSTEM_MESSAGE":
		text := decodeJSONText(rec.Content)
		for _, m := range reMessageSender.FindAllStringSubmatch(text, -1) {
			if len(m) == 2 {
				s.finish(m[1], domain.SubagentDone, rec.CreatedAt)
			}
		}
	}
}

func (s *transcriptSubagentScanner) readClaudeLine(paneID string, line []byte) {
	if !bytes.Contains(line, []byte(`"tool_use"`)) &&
		!bytes.Contains(line, []byte(`"tool_result"`)) &&
		!bytes.Contains(line, []byte("task-notification")) &&
		!bytes.Contains(line, []byte(`"task_status"`)) &&
		!bytes.Contains(line, []byte("Request interrupted by user")) {
		return
	}
	var rec struct {
		Type      string    `json:"type"`
		Sidechain bool      `json:"isSidechain"`
		Timestamp time.Time `json:"timestamp"`
		// Summary marks the text that stands for older lines; what it quotes happened before.
		Summary       bool            `json:"isCompactSummary"`
		ToolUseResult json.RawMessage `json:"toolUseResult"`
		Operation     string          `json:"operation"`
		Content       json.RawMessage `json:"content"` // of a queue operation
		Message       struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Attachment struct {
			Type   string          `json:"type"`
			Prompt json.RawMessage `json:"prompt"`
			TaskID string          `json:"taskId"`
			Status string          `json:"status"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Sidechain || rec.Summary {
		return
	}
	switch rec.Type {
	case "assistant":
		var blocks []struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Name  string `json:"name"`
			Input struct {
				Description     string `json:"description"`
				Name            string `json:"name"`
				SubagentType    string `json:"subagent_type"`
				RunInBackground bool   `json:"run_in_background"`
			} `json:"input"`
		}
		if json.Unmarshal(rec.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			if b.Type == "tool_use" && b.Name == "SendMessage" {
				s.sends[b.ID] = true
			}
			if b.Type != "tool_use" || b.ID == "" || (b.Name != "Agent" && b.Name != "Task") {
				continue
			}
			name := cmp.Or(strings.TrimSpace(b.Input.Description), strings.TrimSpace(b.Input.Name), strings.TrimSpace(b.Input.SubagentType), "subagent")
			s.active[b.ID] = domain.Subagent{
				ID:        b.ID,
				PaneID:    paneID,
				Name:      name,
				Source:    "transcript",
				StartedAt: rec.Timestamp,
			}
			if b.Input.RunInBackground {
				s.claudeBg[b.ID] = true
			}
		}

	case "user":
		if plain := decodeJSONText(rec.Message.Content); plain != "" {
			if strings.Contains(plain, "[Request interrupted by user") {
				for id := range s.active {
					if !s.claudeBg[id] {
						delete(s.active, id)
					}
				}
			}
			if strings.Contains(plain, "<task-notification>") {
				s.handleClaudeTaskNotification(plain, rec.Timestamp)
			}
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(rec.Message.Content, &blocks) != nil {
			return
		}
		// What Claude Code says of the call in fields; older lines and errors have only the text.
		var result struct {
			IsAsync        bool   `json:"isAsync"`
			Status         string `json:"status"`
			AgentID        string `json:"agentId"`
			OutputFile     string `json:"outputFile"`
			ResumedAgentID string `json:"resumedAgentId"`
		}
		if json.Unmarshal(rec.ToolUseResult, &result) != nil {
			result.IsAsync, result.Status, result.AgentID, result.OutputFile, result.ResumedAgentID = false, "", "", "", ""
		}
		for _, b := range blocks {
			if b.Type != "tool_result" || b.ToolUseID == "" {
				continue
			}
			if s.sends[b.ToolUseID] {
				s.resume(result.ResumedAgentID, rec.Timestamp)
				continue
			}
			sub, ok := s.active[b.ToolUseID]
			if !ok {
				continue
			}
			resText := decodeJSONText(b.Content)
			isBg := result.IsAsync
			if result.Status == "" {
				isBg = s.claudeBg[b.ToolUseID] ||
					strings.Contains(resText, "running in the background") ||
					strings.Contains(resText, "Async agent launched")
			}
			agentID := result.AgentID
			if m := reClaudeAgentID.FindStringSubmatch(resText); agentID == "" && len(m) == 2 {
				agentID = m[1]
			}
			if isBg {
				s.claudeBg[b.ToolUseID] = true
				sub.TranscriptPath = cmp.Or(result.OutputFile, claudeOutputFile(resText), s.claudeHelperTranscript(agentID), sub.TranscriptPath)
				s.active[b.ToolUseID] = sub
			}
			if agentID != "" {
				s.claudeIDs[agentID] = b.ToolUseID
				s.agents[agentID] = sub
			}
			if !isBg {
				state := domain.SubagentDone
				if b.IsError {
					state = domain.SubagentFailed
				}
				s.finish(b.ToolUseID, state, rec.Timestamp)
			}
		}

	case "attachment":
		if rec.Attachment.Type == "task_status" {
			// Written after a compaction, for the tasks that there were.
			if state, ended := claudeTaskEnd(rec.Attachment.Status); ended {
				s.finish(rec.Attachment.TaskID, state, rec.Timestamp)
			}
		}
		if text := decodeJSONText(rec.Attachment.Prompt); strings.Contains(text, "<task-notification>") {
			s.handleClaudeTaskNotification(text, rec.Timestamp)
		}

	case "queue-operation":
		// A notice waits here while the parent is busy.
		if text := decodeJSONText(rec.Content); rec.Operation == "enqueue" && strings.HasPrefix(strings.TrimSpace(text), "<task-notification>") {
			s.handleClaudeTaskNotification(text, rec.Timestamp)
		}
	}
}

// claudeTaskEnd is the state that a status of Claude Code ends a task with.
func claudeTaskEnd(status string) (domain.SubagentState, bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "done":
		return domain.SubagentDone, true
	case "failed", "killed", "stopped", "canceled", "cancelled":
		return domain.SubagentFailed, true
	}
	return "", false
}

// handleClaudeTaskNotification ends the subagent that a notice names. Notices of other tasks,
// such as a command in the background, name none. Each notice counts once, so that a line that
// repeats it later does not end a subagent that was resumed since.
func (s *transcriptSubagentScanner) handleClaudeTaskNotification(text string, at time.Time) {
	text = text[strings.Index(text, "<task-notification>"):]
	text, _, _ = strings.Cut(text, "</task-notification>")
	key := sha256.Sum256([]byte(strings.TrimSpace(text)))
	statMatch := reTaskNotifStat.FindStringSubmatch(text)
	if s.noticed[key] || len(statMatch) != 2 {
		return
	}
	s.noticed[key] = true
	state, ended := claudeTaskEnd(statMatch[1])
	if !ended {
		return
	}
	if m := reTaskNotifID.FindStringSubmatch(text); len(m) == 2 && s.finish(strings.TrimSpace(m[1]), state, at) {
		return
	}
	if m := reTaskNotifUse.FindStringSubmatch(text); len(m) == 2 {
		s.finish(strings.TrimSpace(m[1]), state, at)
	}
}

// resume lists an agent again that was sent a message after it ended.
func (s *transcriptSubagentScanner) resume(agentID string, at time.Time) {
	sub, ok := s.agents[agentID]
	if !ok {
		return
	}
	sub.StartedAt = at
	delete(s.done, sub.ID)
	s.active[sub.ID] = sub
	s.claudeIDs[agentID] = sub.ID
	s.claudeBg[sub.ID] = true
	s.resumed[agentID] = at
}

// claudeHelperTranscript finds the file of an agent next to the transcript of its parent.
func (s *transcriptSubagentScanner) claudeHelperTranscript(agentID string) string {
	if s.path == "" || agentID == "" {
		return ""
	}
	candidate := filepath.Join(strings.TrimSuffix(s.path, ".jsonl"), "subagents", "agent-"+agentID+".jsonl")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	for path := range transcript.Helpers("claude", s.path) {
		if strings.Contains(filepath.Base(path), agentID) {
			return path
		}
	}
	return ""
}

func claudeOutputFile(text string) string {
	if m := reClaudeOutFile.FindStringSubmatch(text); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func parseCreatedSubagentResult(text string) (convID, logURI string) {
	idx := strings.Index(text, "Created the following subagent:")
	if idx < 0 {
		return "", ""
	}
	rest := text[idx:]
	start := strings.IndexByte(rest, '{')
	if start < 0 {
		return "", ""
	}
	dec := json.NewDecoder(strings.NewReader(rest[start:]))
	var payload struct {
		ConversationID string `json:"conversationId"`
		LogAbsoluteURI string `json:"logAbsoluteUri"`
	}
	if err := dec.Decode(&payload); err != nil {
		return "", ""
	}
	return strings.TrimSpace(payload.ConversationID), strings.TrimSpace(payload.LogAbsoluteURI)
}

func unquoteAnyString(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unq string
		if json.Unmarshal([]byte(s), &unq) == nil {
			return strings.TrimSpace(unq)
		}
	}
	return s
}

func parseArgStringList(v any) []string {
	switch x := v.(type) {
	case []any:
		return stringListFromAny(x)
	case []string:
		return x
	case string:
		s := strings.TrimSpace(x)
		var list []string
		if json.Unmarshal([]byte(s), &list) == nil {
			return list
		}
		if u := unquoteAnyString(s); u != "" {
			return []string{u}
		}
	}
	return nil
}

func decodeJSONText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var out []string
		for _, b := range blocks {
			if b.Text != "" {
				out = append(out, b.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

func fileURIToPath(uri string) string {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return ""
	}
	if !strings.HasPrefix(uri, "file://") {
		return uri
	}
	if u, err := url.Parse(uri); err == nil && u.Path != "" {
		return u.Path
	}
	return strings.TrimPrefix(uri, "file://")
}

func subagentSnapshotKey(m map[string]domain.Subagent) string {
	if len(m) == 0 {
		return ""
	}
	items := make([]domain.Subagent, 0, len(m))
	for _, s := range m {
		items = append(items, s)
	}
	slices.SortFunc(items, func(a, b domain.Subagent) int { return cmp.Compare(a.ID, b.ID) })
	var b strings.Builder
	for _, s := range items {
		b.WriteString(s.ID)
		b.WriteByte('|')
		b.WriteString(s.Name)
		b.WriteByte('|')
		b.WriteString(s.TranscriptPath)
		b.WriteByte('\n')
	}
	return b.String()
}
