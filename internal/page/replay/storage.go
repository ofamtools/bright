package replay

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// loadFile parses ConversationReplay/1, steps JSON, messages JSON, or plain text/markdown.
func (s *replaySession) loadFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s.sourcePath = path
	s.dirty = false
	s.startedAt = time.Time{}
	s.lastRunPath = ""
	s.rawRoot = nil
	s.rawTurns = nil
	s.rawSteps = nil
	s.rawMessages = nil

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil && obj != nil {
		if loaded, ok := s.loadJSONObject(path, obj); ok {
			s.steps = loaded
			return nil
		}
	}

	s.sourceFormat = formatText
	s.title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	s.steps = parsePlainTextSteps(string(raw))
	return nil
}

func (s *replaySession) loadJSONObject(path string, obj map[string]any) ([]replayStep, bool) {
	baseTitle := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	title := stringField(obj, "title")
	if title == "" {
		title = baseTitle
	}
	schema := stringField(obj, "schema")

	if turnsRaw, ok := sliceOfMaps(obj["turns"]); ok || schema == "ConversationReplay/1" {
		s.sourceFormat = formatConversationReplay
		s.title = title
		s.rawRoot = obj
		s.rawTurns = turnsRaw
		steps := make([]replayStep, 0, len(turnsRaw))
		for i, tm := range turnsRaw {
			id := turnID(tm, i)
			topic := firstNonEmpty(stringField(tm, "topic"), stringField(tm, "title"), fmt.Sprintf("Turn %d", i+1))
			prompt, userObj, objKey := extractTurnUser(tm["user"])
			enabled := boolFieldDefault(tm, "enabled", true)
			step := newReplayStep(id, topic, prompt, enabled)
			step.setRawMeta(i, userObj, objKey)
			steps = append(steps, step)
		}
		return steps, true
	}

	if stepsRaw, ok := sliceOfMaps(obj["steps"]); ok {
		s.sourceFormat = formatStepsJSON
		s.title = title
		s.rawRoot = obj
		s.rawSteps = stepsRaw
		steps := make([]replayStep, 0, len(stepsRaw))
		for i, sm := range stepsRaw {
			id := firstNonEmpty(stringField(sm, "id"), fmt.Sprintf("step-%02d", i+1))
			stTitle := firstNonEmpty(stringField(sm, "title"), fmt.Sprintf("Step %d", i+1))
			prompt := firstNonEmpty(stringField(sm, "prompt"), stringField(sm, "text"), stringField(sm, "content"))
			enabled := boolFieldDefault(sm, "enabled", true)
			step := newReplayStep(id, stTitle, prompt, enabled)
			step.setRawMeta(i, false, "")
			steps = append(steps, step)
		}
		return steps, true
	}

	if msgsRaw, ok := sliceOfMaps(obj["messages"]); ok {
		s.sourceFormat = formatMessagesJSON
		s.title = title
		s.rawRoot = obj
		s.rawMessages = msgsRaw
		steps := make([]replayStep, 0, len(msgsRaw))
		userIdx := 0
		for i, mm := range msgsRaw {
			if !strings.EqualFold(strings.TrimSpace(stringField(mm, "role")), "user") {
				continue
			}
			userIdx++
			id := firstNonEmpty(stringField(mm, "id"), fmt.Sprintf("msg-%02d", userIdx))
			stTitle := firstNonEmpty(stringField(mm, "title"), fmt.Sprintf("Message %d", userIdx))
			prompt, objKey := stringField(mm, "content"), "content"
			if prompt == "" {
				if txt := stringField(mm, "text"); txt != "" {
					prompt, objKey = txt, "text"
				}
			}
			enabled := boolFieldDefault(mm, "enabled", true)
			step := newReplayStep(id, stTitle, prompt, enabled)
			step.setRawMeta(i, false, objKey)
			steps = append(steps, step)
		}
		return steps, true
	}

	return nil, false
}

// saveChecklist writes the edited checklist back to sourcePath atomically while
// preserving original JSON fields in ConversationReplay/1, steps, and messages files.
func (s *replaySession) saveChecklist() error {
	if strings.TrimSpace(s.sourcePath) == "" {
		return errors.New("no replay file loaded")
	}
	var payload []byte
	var err error
	switch s.sourceFormat {
	case formatConversationReplay:
		payload, err = s.marshalConversationReplay()
	case formatStepsJSON:
		payload, err = s.marshalStepsJSON()
	case formatMessagesJSON:
		payload, err = s.marshalMessagesJSON()
	default:
		parts := make([]string, 0, len(s.steps))
		for _, st := range s.steps {
			parts = append(parts, strings.TrimSpace(st.Prompt()))
		}
		payload = []byte(strings.Join(parts, "\n\n---\n\n") + "\n")
	}
	if err != nil {
		return err
	}
	if err := atomicWriteFile(s.sourcePath, payload, 0o644); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

func (s *replaySession) marshalConversationReplay() ([]byte, error) {
	root := map[string]any{"schema": "ConversationReplay/1", "title": s.title}
	if s.rawRoot != nil {
		root = cloneAnyMap(s.rawRoot)
	}
	turns := make([]any, 0, len(s.steps))
	for i, st := range s.steps {
		var tm map[string]any
		if origIdx := st.rawIndex(); origIdx >= 0 && origIdx < len(s.rawTurns) {
			tm = cloneAnyMap(s.rawTurns[origIdx])
		} else {
			tm = map[string]any{"index": i + 1, "id": st.ID(), "topic": st.Title()}
		}
		if st.isUserObject() {
			userMap, _ := tm["user"].(map[string]any)
			userMap = cloneAnyMap(userMap)
			key := firstNonEmpty(st.userObjectKey(), "text")
			userMap[key] = st.Prompt()
			tm["user"] = userMap
		} else {
			tm["user"] = st.Prompt()
		}
		tm["enabled"] = st.Enabled()
		turns = append(turns, tm)
	}
	root["turns"] = turns
	if _, has := root["turnCount"]; has {
		root["turnCount"] = len(turns)
	}
	return marshalIndentedJSON(root)
}

func (s *replaySession) marshalStepsJSON() ([]byte, error) {
	root := map[string]any{"title": s.title}
	if s.rawRoot != nil {
		root = cloneAnyMap(s.rawRoot)
	}
	stepsOut := make([]any, 0, len(s.steps))
	for _, st := range s.steps {
		var sm map[string]any
		if origIdx := st.rawIndex(); origIdx >= 0 && origIdx < len(s.rawSteps) {
			sm = cloneAnyMap(s.rawSteps[origIdx])
		} else {
			sm = map[string]any{}
		}
		sm["id"] = st.ID()
		sm["title"] = st.Title()
		sm["prompt"] = st.Prompt()
		sm["enabled"] = st.Enabled()
		stepsOut = append(stepsOut, sm)
	}
	root["steps"] = stepsOut
	return marshalIndentedJSON(root)
}

func (s *replaySession) marshalMessagesJSON() ([]byte, error) {
	root := map[string]any{"title": s.title}
	if s.rawRoot != nil {
		root = cloneAnyMap(s.rawRoot)
	}
	byOrig := map[int]replayStep{}
	var added []replayStep
	for _, st := range s.steps {
		if idx := st.rawIndex(); idx >= 0 && idx < len(s.rawMessages) {
			byOrig[idx] = st
		} else {
			added = append(added, st)
		}
	}
	msgsOut := make([]any, 0, len(s.rawMessages)+len(added))
	for i, orig := range s.rawMessages {
		if strings.EqualFold(strings.TrimSpace(stringField(orig, "role")), "user") {
			st, keep := byOrig[i]
			if !keep {
				continue
			}
			mm := cloneAnyMap(orig)
			mm[firstNonEmpty(st.userObjectKey(), "content")] = st.Prompt()
			mm["enabled"] = st.Enabled()
			msgsOut = append(msgsOut, mm)
			continue
		}
		msgsOut = append(msgsOut, cloneAnyMap(orig))
	}
	for _, st := range added {
		msgsOut = append(msgsOut, map[string]any{"role": "user", "content": st.Prompt(), "enabled": st.Enabled()})
	}
	root["messages"] = msgsOut
	return marshalIndentedJSON(root)
}

// Wire DTOs for ReplayRun/1 JSON serialization (pure value data, no methods, never stored on Page).
type runStepDTO struct {
	Index      int    `json:"index"`
	ID         string `json:"id"`
	Title      string `json:"title,omitempty"`
	Prompt     string `json:"prompt"`
	Enabled    bool   `json:"enabled"`
	Status     string `json:"status"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	ErrMsg     string `json:"errMsg,omitempty"`
	Output     string `json:"output"`
}

type runFileDTO struct {
	Schema         string       `json:"schema"`
	Title          string       `json:"title,omitempty"`
	SourceFile     string       `json:"sourceFile,omitempty"`
	Target         string       `json:"target,omitempty"`
	Harness        string       `json:"harness,omitempty"`
	PaneID         string       `json:"paneId,omitempty"`
	SubmitTemplate string       `json:"submitTemplate"`
	StartedAt      string       `json:"startedAt,omitempty"`
	SavedAt        string       `json:"savedAt"`
	StepCount      int          `json:"stepCount"`
	EnabledCount   int          `json:"enabledCount"`
	CompletedCount int          `json:"completedCount"`
	Steps          []runStepDTO `json:"steps"`
}

// saveRun atomically writes a complete ReplayRun/1 JSON snapshot (including full untruncated
// output for every step) to ~/.mabuchii/replays/<slug>-<YYYYMMDD-HHMMSS>.json.
func (s *replaySession) saveRun(now time.Time) (string, error) {
	if now.IsZero() {
		now = time.Now()
	}
	dir := s.runDirOverride
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".mabuchii", "replays")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	outPath := s.lastRunPath
	if outPath == "" {
		slug := slugify(s.title)
		if slug == "" && s.sourcePath != "" {
			slug = slugify(strings.TrimSuffix(filepath.Base(s.sourcePath), filepath.Ext(s.sourcePath)))
		}
		if slug == "" {
			slug = "replay"
		}
		outPath = filepath.Join(dir, fmt.Sprintf("%s-%s.json", slug, now.UTC().Format("20060102-150405")))
	}
	stepsDTO := make([]runStepDTO, 0, len(s.steps))
	for i, st := range s.steps {
		item := runStepDTO{
			Index:      i + 1,
			ID:         st.ID(),
			Title:      st.Title(),
			Prompt:     st.Prompt(),
			Enabled:    st.Enabled(),
			Status:     st.effectiveStatus(),
			DurationMs: st.DurationMs(),
			ErrMsg:     st.ErrMsg(),
			Output:     st.Output(),
		}
		if !st.StartedAt().IsZero() {
			item.StartedAt = st.StartedAt().UTC().Format(time.RFC3339Nano)
		}
		if !st.FinishedAt().IsZero() {
			item.FinishedAt = st.FinishedAt().UTC().Format(time.RFC3339Nano)
		}
		stepsDTO = append(stepsDTO, item)
	}
	doc := runFileDTO{
		Schema:         "ReplayRun/1",
		Title:          s.title,
		SourceFile:     s.sourcePath,
		Target:         s.target,
		Harness:        s.harness,
		PaneID:         s.paneID,
		SubmitTemplate: s.template(),
		SavedAt:        now.UTC().Format(time.RFC3339Nano),
		StepCount:      len(s.steps),
		EnabledCount:   s.enabledCount(),
		CompletedCount: s.completedCount(),
		Steps:          stepsDTO,
	}
	if !s.startedAt.IsZero() {
		doc.StartedAt = s.startedAt.UTC().Format(time.RFC3339Nano)
	}
	b, err := marshalIndentedJSON(doc)
	if err != nil {
		return "", err
	}
	if err := atomicWriteFile(outPath, b, 0o644); err != nil {
		return "", err
	}
	s.lastRunPath = outPath
	return outPath, nil
}

func parsePlainTextSteps(raw string) []replayStep {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	var blocks, cur []string
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if txt := strings.TrimSpace(strings.Join(cur, "\n")); txt != "" {
			blocks = append(blocks, txt)
		}
		cur = cur[:0]
	}
	for _, line := range strings.Split(norm, "\n") {
		if trim := strings.TrimSpace(line); trim == "" || trim == "---" {
			flush()
			continue
		}
		cur = append(cur, line)
	}
	flush()

	steps := make([]replayStep, 0, len(blocks))
	for i, b := range blocks {
		steps = append(steps, newReplayStep(fmt.Sprintf("step-%02d", i+1), fmt.Sprintf("Step %d", i+1), b, true))
	}
	return steps
}

func extractTurnUser(raw any) (prompt string, isObj bool, objKey string) {
	switch v := raw.(type) {
	case string:
		return v, false, ""
	case map[string]any:
		if txt, ok := v["text"].(string); ok {
			return txt, true, "text"
		}
		if txt, ok := v["content"].(string); ok {
			return txt, true, "content"
		}
		return "", true, "text"
	default:
		return "", false, ""
	}
}

func turnID(tm map[string]any, idx int) string {
	if s := stringField(tm, "id"); s != "" {
		return s
	}
	switch t := tm["turn"].(type) {
	case string:
		if strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	case float64:
		return fmt.Sprintf("turn-%02d", int(t))
	}
	if v, ok := tm["index"].(float64); ok && v > 0 {
		return fmt.Sprintf("turn-%02d", int(v))
	}
	return fmt.Sprintf("turn-%02d", idx+1)
}

func sliceOfMaps(raw any) ([]map[string]any, bool) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, true
}

func stringField(m map[string]any, key string) string {
	switch t := m[key].(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return ""
	}
}

func boolFieldDefault(m map[string]any, key string, fallback bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return fallback
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func cloneAnyMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	maps.Copy(out, src)
	return out
}

func marshalIndentedJSON(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".replay-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func slugify(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
