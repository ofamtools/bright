package transcript

import (
	"regexp"
	"strings"
)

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

// Typed is what the person typed: the prompt without the text that the tool put
// around it. It is "" for a message that is only such text.
func Typed(raw string) string {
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
