package signals

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// transcriptTail is how much of the end of a transcript is searched for the last answer.
const transcriptTail = 8 << 20

// lastTranscriptAnswer reads the final text of the last turn from a tool's own transcript,
// for tools that do not send it with the event. The file can be a moment behind.
func lastTranscriptAnswer(tool, path string) string {
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" {
		return ""
	}
	if hookTool(tool) == "antigravity" {
		// Antigravity shortens long texts in transcript.jsonl and keeps them whole beside it.
		full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl")
		if _, err := os.Stat(full); err == nil {
			path = full
		}
	}
	for try := 0; ; try++ {
		if text := answerIn(readTail(path)); text != "" || try == 3 {
			return text
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func readTail(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	from := max(0, st.Size()-transcriptTail)
	raw, _ := io.ReadAll(io.NewSectionReader(f, from, st.Size()-from))
	if from > 0 {
		_, raw, _ = bytes.Cut(raw, []byte("\n")) // the first line is cut in the middle
	}
	return raw
}

// answerIn returns the last assistant message after the last prompt in lines of JSON, in
// the format of Claude Code, Codex or Antigravity.
func answerIn(raw []byte) string {
	answer, answerID := "", ""
	for line := range bytes.Lines(raw) {
		var l struct {
			Type      string `json:"type"`
			Sidechain bool   `json:"isSidechain"`
			Meta      bool   `json:"isMeta"`
			Message   struct {
				ID      string          `json:"id"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Payload struct {
				Type    string          `json:"type"`
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"payload"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(line, &l) != nil || l.Sidechain {
			continue
		}
		prompt, id, content := false, "", json.RawMessage(nil)
		switch l.Type {
		case "user", "USER_INPUT": // Claude Code, Antigravity
			if content = l.Message.Content; l.Type == "USER_INPUT" {
				content = l.Content
			}
			prompt = !l.Meta
		case "assistant":
			id, content = l.Message.ID, l.Message.Content
		case "PLANNER_RESPONSE":
			content = l.Content
		case "response_item": // Codex
			if l.Payload.Type != "message" || (l.Payload.Role != "user" && l.Payload.Role != "assistant") {
				continue
			}
			prompt, content = l.Payload.Role == "user", l.Payload.Content
		default:
			continue
		}
		text := messageText(content)
		switch {
		case text == "":
		case prompt:
			answer, answerID = "", ""
		case l.Type == "user": // a note of the tool
		case id != "" && id == answerID:
			answer += "\n\n" + text
		default:
			answer, answerID = text, id
		}
	}
	return answer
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
