package replay

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	statusPending    = "pending"
	statusRunning    = "running"
	statusDone       = "done"
	statusNeedsInput = "needs_input"
	statusError      = "error"
	statusSkipped    = "skipped"

	formatConversationReplay = "conversation_replay"
	formatStepsJSON          = "steps_json"
	formatMessagesJSON       = "messages_json"
	formatText               = "text"
	formatCustom             = "custom"

	defaultSubmitTemplate = "%s\n"
)

// replayStep is one checklist item in a replay session. All fields are private and
// accessed strictly through methods on replayStep.
type replayStep struct {
	id            string
	title         string
	prompt        string
	enabled       bool
	status        string
	output        string
	startedAt     time.Time
	finishedAt    time.Time
	durationMs    int64
	errMsg        string
	rawTurnIndex  int
	userWasObject bool
	userObjKey    string
}

func newReplayStep(id, title, prompt string, enabled bool) replayStep {
	return replayStep{
		id:           id,
		title:        title,
		prompt:       prompt,
		enabled:      enabled,
		status:       statusPending,
		rawTurnIndex: -1,
	}
}

func (s replayStep) ID() string            { return s.id }
func (s replayStep) Title() string         { return s.title }
func (s replayStep) Prompt() string        { return s.prompt }
func (s replayStep) Enabled() bool         { return s.enabled }
func (s replayStep) Status() string        { return s.status }
func (s replayStep) Output() string        { return s.output }
func (s replayStep) StartedAt() time.Time  { return s.startedAt }
func (s replayStep) FinishedAt() time.Time { return s.finishedAt }
func (s replayStep) DurationMs() int64     { return s.durationMs }
func (s replayStep) ErrMsg() string        { return s.errMsg }
func (s replayStep) rawIndex() int         { return s.rawTurnIndex }
func (s replayStep) isUserObject() bool    { return s.userWasObject }
func (s replayStep) userObjectKey() string { return s.userObjKey }

func (s replayStep) effectiveStatus() string {
	if !s.enabled {
		return statusSkipped
	}
	if s.status == "" {
		return statusPending
	}
	return s.status
}

func (s replayStep) summaryLine() string {
	text := strings.TrimSpace(s.prompt)
	if text == "" {
		text = strings.TrimSpace(s.title)
	}
	if text == "" {
		return "(empty prompt)"
	}
	return strings.Join(strings.Fields(text), " ")
}

func (s *replayStep) setPrompt(prompt string) { s.prompt = prompt }
func (s *replayStep) setTitle(title string)   { s.title = title }
func (s *replayStep) setEnabled(on bool)      { s.enabled = on }
func (s *replayStep) setOutput(output string) { s.output = output }

func (s *replayStep) toggleEnabled() bool {
	s.enabled = !s.enabled
	return s.enabled
}

func (s *replayStep) setRawMeta(idx int, userObj bool, objKey string) {
	s.rawTurnIndex = idx
	s.userWasObject = userObj
	s.userObjKey = objKey
}

func (s *replayStep) markRunning(now time.Time) {
	s.status = statusRunning
	s.startedAt = now
	s.finishedAt = time.Time{}
	s.durationMs = 0
	s.errMsg = ""
}

func (s *replayStep) markDone(now time.Time, output string) {
	s.status = statusDone
	if output != "" {
		s.output = output
	}
	s.finishAt(now)
	s.errMsg = ""
}

func (s *replayStep) markNeedsInput(now time.Time, output string) {
	s.status = statusNeedsInput
	if output != "" {
		s.output = output
	}
	s.finishAt(now)
}

func (s *replayStep) markError(now time.Time, output, errMsg string) {
	s.status = statusError
	if output != "" {
		s.output = output
	}
	s.errMsg = errMsg
	s.finishAt(now)
}

func (s *replayStep) finishAt(now time.Time) {
	if now.IsZero() {
		return
	}
	s.finishedAt = now
	if !s.startedAt.IsZero() && !now.Before(s.startedAt) {
		s.durationMs = now.Sub(s.startedAt).Milliseconds()
	}
}

// replaySession owns the loaded replay checklist, raw source preservation for lossless
// save-back, target terminal configuration, and full run output persistence.
type replaySession struct {
	sourcePath     string
	sourceFormat   string
	title          string
	target         string
	harness        string
	paneID         string
	submitTemplate string
	steps          []replayStep
	dirty          bool
	startedAt      time.Time
	lastRunPath    string
	runDirOverride string
	rawRoot        map[string]any
	rawTurns       []map[string]any
	rawSteps       []map[string]any
	rawMessages    []map[string]any
}

func newReplaySession() replaySession {
	return replaySession{
		sourceFormat:   formatCustom,
		submitTemplate: defaultSubmitTemplate,
	}
}

func (s replaySession) sourceFile() string   { return s.sourcePath }
func (s replaySession) titleText() string    { return s.title }
func (s replaySession) targetName() string   { return s.target }
func (s replaySession) harnessName() string  { return s.harness }
func (s replaySession) pane() string         { return s.paneID }
func (s replaySession) isDirty() bool        { return s.dirty }
func (s replaySession) lastSavedRun() string { return s.lastRunPath }
func (s replaySession) stepCount() int       { return len(s.steps) }

func (s replaySession) template() string {
	if s.submitTemplate == "" {
		return defaultSubmitTemplate
	}
	return s.submitTemplate
}

func (s replaySession) shortName() string {
	if s.sourcePath != "" {
		return filepath.Base(s.sourcePath)
	}
	return strings.TrimSpace(s.title)
}

func (s replaySession) enabledCount() int {
	n := 0
	for _, st := range s.steps {
		if st.Enabled() {
			n++
		}
	}
	return n
}

func (s replaySession) completedCount() int {
	n := 0
	for _, st := range s.steps {
		if st.Status() == statusDone {
			n++
		}
	}
	return n
}

func (s replaySession) stepAt(idx int) (replayStep, bool) {
	if idx < 0 || idx >= len(s.steps) {
		return replayStep{}, false
	}
	return s.steps[idx], true
}

func (s replaySession) stepsSnapshot() []replayStep {
	out := make([]replayStep, len(s.steps))
	copy(out, s.steps)
	return out
}

func (s *replaySession) setRunDir(dir string)  { s.runDirOverride = dir }
func (s *replaySession) setPane(paneID string) { s.paneID = strings.TrimSpace(paneID) }

func (s *replaySession) setConfig(target, harness, paneID, tmpl string) {
	if t := strings.TrimSpace(target); t != "" {
		s.target = t
	}
	if h := strings.TrimSpace(harness); h != "" {
		s.harness = h
	}
	if p := strings.TrimSpace(paneID); p != "" {
		s.paneID = p
	}
	if tmpl != "" {
		s.submitTemplate = tmpl
	} else if s.submitTemplate == "" {
		s.submitTemplate = defaultSubmitTemplate
	}
}

func (s *replaySession) setStepPrompt(idx int, prompt string) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps[idx].setPrompt(prompt)
	s.dirty = true
	return true
}

func (s *replaySession) toggleStepEnabled(idx int) (bool, bool) {
	if idx < 0 || idx >= len(s.steps) {
		return false, false
	}
	on := s.steps[idx].toggleEnabled()
	s.dirty = true
	return on, true
}

func (s *replaySession) addStepAfter(idx int, title, prompt string) int {
	n := len(s.steps)
	id := fmt.Sprintf("step-%02d", n+1)
	if title == "" {
		title = fmt.Sprintf("Step %d", n+1)
	}
	step := newReplayStep(id, title, prompt, true)
	if n == 0 {
		s.steps = append(s.steps, step)
		s.dirty = true
		return 0
	}
	insertAt := max(0, min(idx+1, n))
	s.steps = append(s.steps, replayStep{})
	copy(s.steps[insertAt+1:], s.steps[insertAt:])
	s.steps[insertAt] = step
	s.dirty = true
	return insertAt
}

func (s *replaySession) deleteStep(idx int) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps = append(s.steps[:idx], s.steps[idx+1:]...)
	s.dirty = true
	return true
}

func (s *replaySession) moveStep(idx, delta int) (int, bool) {
	target := idx + delta
	if idx < 0 || idx >= len(s.steps) || target < 0 || target >= len(s.steps) || delta == 0 {
		return idx, false
	}
	s.steps[idx], s.steps[target] = s.steps[target], s.steps[idx]
	s.dirty = true
	return target, true
}

func (s *replaySession) markStepRunning(idx int, now time.Time) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	if s.startedAt.IsZero() && !now.IsZero() {
		s.startedAt = now
	}
	s.steps[idx].markRunning(now)
	return true
}

func (s *replaySession) markStepDone(idx int, now time.Time, output string) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps[idx].markDone(now, output)
	return true
}

func (s *replaySession) markStepNeedsInput(idx int, now time.Time, output string) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps[idx].markNeedsInput(now, output)
	return true
}

func (s *replaySession) markStepError(idx int, now time.Time, output, errMsg string) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps[idx].markError(now, output, errMsg)
	return true
}

func (s *replaySession) setStepOutput(idx int, output string) bool {
	if idx < 0 || idx >= len(s.steps) {
		return false
	}
	s.steps[idx].setOutput(output)
	return true
}

func (s replaySession) nextEnabledAfter(idx int) int {
	for i := idx + 1; i < len(s.steps); i++ {
		if s.steps[i].Enabled() {
			return i
		}
	}
	return -1
}

func (s replaySession) firstEnabledPendingFrom(idx int) int {
	n := len(s.steps)
	if n == 0 {
		return -1
	}
	start := max(0, min(idx, n-1))
	for i := start; i < n; i++ {
		if s.steps[i].Enabled() && s.steps[i].Status() == statusPending {
			return i
		}
	}
	for i := start; i < n; i++ {
		if s.steps[i].Enabled() {
			return i
		}
	}
	return -1
}
