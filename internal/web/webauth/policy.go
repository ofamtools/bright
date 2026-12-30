package webauth

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
)

const (
	AuthCookieName = "mab_web_token"
	AuthHeaderName = "X-Mab-Token"
)

var execActions = map[string]bool{
	"shell.output": true, "shell.run": true,
	"command.run": true, "cli_action.run": true,
	"extension.run": true, "verb.run": true, "verb.create": true,
	"pipeline.run": true, "schedule.create": true,
	"file.write": true, "file.replace": true, "file.set_value": true, "file.add_texts": true, "file.edit": true,
	"pane.spawn": true, "pane.spawn_shell": true, "pane.spawn_editor": true, "pane.run_shell": true,
	"pane.send": true, "pane.send_prompt": true, "pane.broadcast": true, "pane.restart": true,
	"pane.resume_new": true, "pane.interrupt": true,
	"turn.reply": true, "turn.compare_agent": true,
	"prompt.send": true, "prompt.send_many": true, "prompt.send_running": true, "prompt.fill_and_send": true,
	"message.send":        true,
	"task.dispatch_agent": true, "task.send_prompt": true, "task.run_pipeline": true,
	"task.split_subtasks": true, "task.create_worktree": true,
	"checklist.dispatch_agent": true,
	"lane.start_agent":         true, "lane.ask_progress": true,
	"question.ask_back":    true,
	"document.open_editor": true, "document.ask_agent": true,
	"page.export_markdown": true, "page.comment_and_send": true, "page.ask_update": true,
	"branch.push": true, "branch.merge_set": true, "branch.bring_in": true,
	"system.stop": true, "system.free": true, "system.trim": true,
}

var execActionPrefixes = []string{"shell.", "command.", "worktree.", "release.", "queue."}

// IsWebSecuritySettingMutation reports whether an HTTP action tries to alter a web.* setting.
func IsWebSecuritySettingMutation(action string, args map[string]any) bool {
	a := strings.TrimSpace(action)
	if a != "record.set" && a != "record.create" && a != "record.delete" && a != "record.patch" && a != "setting.set" {
		return false
	}
	kind, _ := args["kind"].(string)
	id, _ := args["id"].(string)
	if a == "setting.set" {
		kind = "setting"
	}
	return strings.TrimSpace(kind) == "setting" && strings.HasPrefix(strings.TrimSpace(id), "web.")
}

// IsExecAction reports whether action is gated behind web.allow_exec_actions.
func IsExecAction(action string) bool {
	a := strings.TrimSpace(action)
	if execActions[a] {
		return true
	}
	for _, p := range execActionPrefixes {
		if strings.HasPrefix(a, p) {
			return true
		}
	}
	return false
}

// ExtractRequestToken reads the auth token from Authorization, X-Mab-Token, auth cookie, or GET ?token=.
func ExtractRequestToken(r *http.Request) (tok string, fromQuery bool) {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		if v := strings.TrimSpace(auth[7:]); v != "" {
			return v, false
		}
	}
	if v := strings.TrimSpace(r.Header.Get(AuthHeaderName)); v != "" {
		return v, false
	}
	if c, err := r.Cookie(AuthCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value), false
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if v := strings.TrimSpace(r.URL.Query().Get("token")); v != "" {
			return v, true
		}
	}
	return "", false
}

// StripTokenQuery removes ?token= from u and returns its RequestURI.
func StripTokenQuery(u *url.URL) string {
	clone := *u
	q := clone.Query()
	q.Del("token")
	clone.RawQuery = q.Encode()
	return clone.RequestURI()
}

// HasJSONContentType reports whether r has Content-Type: application/json.
func HasJSONContentType(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	return err == nil && strings.EqualFold(mt, "application/json")
}

// IsMDPath reports whether path belongs to the /md or /files subtrees.
func IsMDPath(path string) bool {
	return path == "/md" || strings.HasPrefix(path, "/md/") || path == "/files" || strings.HasPrefix(path, "/files/")
}

// IsUploadRoute reports whether path belongs to the /upload or /api/upload subtrees.
func IsUploadRoute(path string) bool {
	return path == "/upload" || path == "/api/upload" || strings.HasPrefix(path, "/api/upload/")
}

// IsMutatingMethod reports whether m is POST, PUT, PATCH, or DELETE.
func IsMutatingMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}
