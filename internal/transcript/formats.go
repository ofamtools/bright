package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"bright/internal/defs/harnesses"
)

// format is where a tool saves its conversations and how it writes a line of them.
type format struct {
	files string // under the home directory
	read  func(c *conversation, line []byte)
	steps func(w *workLog, line []byte) // nil: Bright cannot tell where it works
}

var formats = loadFormats()

func loadFormats() map[string]format {
	parsers := map[string]format{
		"claude":      {read: readClaude, steps: stepsClaude},
		"codex":       {read: readCodex, steps: stepsCodex},
		"antigravity": {read: readAntigravity, steps: stepsAntigravity},
		"omp":         {read: readOmp},
	}
	out := make(map[string]format, len(parsers))
	for _, h := range harnesses.All() {
		if h.TranscriptFormat == nil {
			continue
		}
		if p, ok := parsers[h.ID]; ok {
			p.files = h.TranscriptFormat.Files
			out[h.ID] = p
		}
	}
	return out
}

// Tool is the plain name of an agent tool, or "" for anything else.
func Tool(name string) string {
	if def, ok := harnesses.Lookup(name); ok && def.ID != "shell" {
		return def.ID
	}
	return ""
}

// Saves reports whether Bright can read the saved conversations of a tool.
func Saves(tool string) bool {
	_, ok := formats[Tool(tool)]
	return ok
}

// Find lists the conversations of a tool that were written to since a time, newest first.
func Find(home, tool string, since time.Time) []string {
	f, ok := formats[Tool(tool)]
	if !ok || home == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(home, filepath.FromSlash(f.files)))
	changed := map[string]time.Time{}
	paths = slices.DeleteFunc(paths, func(path string) bool {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.ModTime().Before(since) {
			return true
		}
		changed[path] = st.ModTime()
		return false
	})
	slices.SortFunc(paths, func(a, b string) int { return changed[b].Compare(changed[a]) })
	return paths
}

// SessionOf is the ID that a tool gives to the conversation in a file.
func SessionOf(tool, path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if def, ok := harnesses.Lookup(tool); ok && def.TranscriptFormat != nil {
		switch def.TranscriptFormat.SessionStrategy {
		case "parent_3":
			return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		case "uuid_suffix": // the time comes first
			return reSession.FindString(name)
		}
	}
	return name
}

var reSession = regexp.MustCompile(`[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func readClaude(c *conversation, line []byte) {
	var l struct {
		Type      string          `json:"type"`
		Subtype   string          `json:"subtype"`
		Sidechain bool            `json:"isSidechain"`
		Meta      bool            `json:"isMeta"`
		Compact   bool            `json:"isCompactSummary"`
		UUID      string          `json:"uuid"`
		PromptID  string          `json:"promptId"`
		At        time.Time       `json:"timestamp"`
		Operation string          `json:"operation"`
		Content   json.RawMessage `json:"content"`
		Origin    struct {
			Kind string `json:"kind"`
		} `json:"origin"`
		Message struct {
			ID      string          `json:"id"`
			Stop    string          `json:"stop_reason"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Attachment struct {
			Type   string          `json:"type"`
			Mode   string          `json:"commandMode"`
			Meta   bool            `json:"isMeta"`
			Prompt json.RawMessage `json:"prompt"`
			UUID   string          `json:"source_uuid"`
			At     time.Time       `json:"timestamp"`
			Origin struct {
				Kind string `json:"kind"`
			} `json:"origin"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &l) != nil || l.Sidechain {
		return
	}
	byPerson := func(kind string) bool { return kind == "" || kind == "human" }
	switch l.Type {
	case "queue-operation": // a line of its own, before the message is anywhere else
		switch prompt := Typed(messageText(l.Content)); l.Operation {
		case "enqueue":
			c.enqueue(prompt, l.At)
		case "remove":
			c.dequeue(prompt)
		case "popAll": // the person took them back to change them
			c.dequeueAll()
		}
	case "user":
		c.now(l.At)
		if l.PromptID != "" {
			c.run(l.PromptID)
		}
		text := messageText(l.Message.Content)
		switch {
		case strings.HasPrefix(text, "[Request interrupted by user"):
			c.interrupt()
			return
		case strings.HasPrefix(text, "<local-command-stdout>"):
			c.ranLocally()
			return
		case l.Meta || l.Compact || !byPerson(l.Origin.Kind):
			return
		}
		if prompt := Typed(text); prompt != "" {
			c.finish() // a message sent while it works comes as an attachment
			c.ask(firstOf(l.PromptID, l.UUID), prompt, l.At)
		}
	case "attachment": // what the person sent while the agent was at work
		a := l.Attachment
		if a.Type == "queued_command" && a.Mode == "prompt" && !a.Meta && byPerson(a.Origin.Kind) {
			c.ask(firstOf(a.UUID, l.UUID), Typed(messageText(a.Prompt)), a.At)
		}
	case "assistant":
		c.now(l.At)
		stop := l.Message.Stop
		c.say(l.Message.ID, messageText(l.Message.Content), stop != "" && stop != "tool_use" && stop != "pause_turn")
	case "system":
		if l.Subtype == "turn_duration" {
			c.now(l.At)
			c.finish()
		}
	}
}

func readCodex(c *conversation, line []byte) {
	var l struct {
		Type    string    `json:"type"`
		At      time.Time `json:"timestamp"`
		Payload struct {
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			TurnID  string          `json:"turn_id"`
			Role    string          `json:"role"`
			Phase   string          `json:"phase"`
			Content json.RawMessage `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	p := l.Payload
	switch {
	case l.Type == "turn_context" && p.TurnID != "":
		c.run(p.TurnID)
	case l.Type == "event_msg" && p.Type == "task_started":
		c.finish()
		c.run(p.TurnID)
	case l.Type == "event_msg" && p.Type == "task_complete":
		c.now(l.At)
		c.finish()
	case l.Type == "event_msg" && p.Type == "turn_aborted":
		c.now(l.At)
		c.interrupt()
	case l.Type != "response_item" || p.Type != "message":
	case p.Role == "user":
		c.now(l.At)
		text := messageText(p.Content)
		if strings.HasPrefix(text, "# AGENTS.md instructions") || strings.HasPrefix(text, "<skill>") {
			return
		}
		id := c.running()
		if id == "" || len(c.open()) > 0 {
			id = firstOf(p.ID, fmt.Sprintf("%s/%d", id, c.count()))
		}
		c.ask(id, Typed(text), l.At)
	case p.Role == "assistant":
		c.now(l.At)
		c.say(p.ID, messageText(p.Content), p.Phase == "final_answer")
	}
}

func readAntigravity(c *conversation, line []byte) {
	var l struct {
		Type    string            `json:"type"`
		Status  string            `json:"status"`
		Step    int               `json:"step_index"`
		At      time.Time         `json:"created_at"`
		Content json.RawMessage   `json:"content"`
		Calls   []json.RawMessage `json:"tool_calls"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	switch l.Type {
	case "USER_INPUT":
		c.now(l.At)
		c.ask(fmt.Sprintf("step-%d", l.Step), Typed(messageText(l.Content)), l.At)
	case "PLANNER_RESPONSE":
		c.now(l.At)
		c.say("", messageText(l.Content), len(l.Calls) == 0)
		if l.Status == "CANCELED" {
			c.interrupt()
		}
	}
}

func readOmp(c *conversation, line []byte) {
	var l struct {
		Type    string    `json:"type"`
		ID      string    `json:"id"`
		At      time.Time `json:"timestamp"`
		Message struct {
			Role        string          `json:"role"`
			Attribution string          `json:"attribution"`
			Stop        string          `json:"stopReason"`
			Content     json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "message" {
		return
	}
	c.now(l.At)
	text := messageText(l.Message.Content)
	switch m := l.Message; {
	case m.Role == "user" && (m.Attribution == "" || m.Attribution == "user"):
		c.ask(l.ID, Typed(text), l.At)
	case m.Role == "assistant" && m.Stop == "aborted":
		c.say(l.ID, text, false)
		c.interrupt()
	case m.Role == "assistant":
		c.say(l.ID, text, m.Stop != "toolUse")
		if m.Stop != "toolUse" {
			c.finish() // also without a text, after an error
		}
	}
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// messageText joins the text blocks of a message; tool calls and their results have none.
func messageText(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return strings.TrimSpace(plain)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); t != "" && strings.HasSuffix(b.Type, "text") {
			texts = append(texts, t)
		}
	}
	return strings.Join(texts, "\n\n")
}
