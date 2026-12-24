package domain

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// QuestionBatchIDPrefix is the canonical prefix for generated batch questionnaire IDs.
const QuestionBatchIDPrefix = "qbatch-"

// BatchQuestionInput describes one question item supplied to question.ask_batch.
type BatchQuestionInput struct {
	Title    string   `json:"title"`
	Prompt   string   `json:"prompt,omitempty"`
	Details  string   `json:"details,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Default  string   `json:"default,omitempty"`
	Required bool     `json:"required,omitempty"`
	Kind     string   `json:"kind,omitempty"`
}

// BatchAnswerItem captures one ordered question/answer pair in a submitted questionnaire.
type BatchAnswerItem struct {
	ID       string `json:"id"`
	Index    int    `json:"index"`
	Title    string `json:"title"`
	Prompt   string `json:"prompt,omitempty"`
	Answer   string `json:"answer"`
	Required bool   `json:"required,omitempty"`
}

// QuestionBatchBundle is the immutable structured response returned by question.submit_batch
// and used to format a single consolidated delivery back to a waiting agent pane or MCP client.
type QuestionBatchBundle struct {
	BatchID     string            `json:"batchId"`
	Title       string            `json:"title"`
	TaskID      string            `json:"taskId,omitempty"`
	PaneID      string            `json:"paneId,omitempty"`
	LaneID      string            `json:"laneId,omitempty"`
	Count       int               `json:"count"`
	Answered    int               `json:"answered"`
	SubmittedAt string            `json:"submittedAt"`
	DeliveredAt string            `json:"deliveredAt,omitempty"`
	Delivered   bool              `json:"delivered"`
	TurnID      string            `json:"turnId,omitempty"`
	Markdown    string            `json:"markdown"`
	Answers     []BatchAnswerItem `json:"answers"`
}

// QuestionBatchGroup summarizes a set of question records sharing a non-empty batchId.
type QuestionBatchGroup struct {
	BatchID  string   `json:"batchId"`
	Title    string   `json:"title"`
	Total    int      `json:"total"`
	Answered int      `json:"answered"`
	Open     int      `json:"open"`
	TaskID   string   `json:"taskId,omitempty"`
	PaneID   string   `json:"paneId,omitempty"`
	LaneID   string   `json:"laneId,omitempty"`
	Records  []Record `json:"records"`
}

// NewQuestionBatchID generates a unique qbatch-<hex> identifier.
func NewQuestionBatchID() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return QuestionBatchIDPrefix + hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("%s%x", QuestionBatchIDPrefix, time.Now().UnixNano())
}

// ParseBatchQuestions decodes the questions payload accepted by question.ask_batch.
// Supports []any, []map[string]any, []BatchQuestionInput, or a JSON string encoding an array.
func ParseBatchQuestions(raw any) ([]BatchQuestionInput, error) {
	if raw == nil {
		return nil, errors.New("questions is required")
	}
	if typed, ok := raw.([]BatchQuestionInput); ok {
		return validateBatchQuestions(typed)
	}
	if s, ok := raw.(string); ok {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return nil, errors.New("questions is required")
		}
		var decoded []any
		if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
			return nil, fmt.Errorf("invalid questions JSON: %w", err)
		}
		raw = decoded
	}

	var rawItems []map[string]any
	switch items := raw.(type) {
	case []any:
		rawItems = make([]map[string]any, 0, len(items))
		for i, entry := range items {
			m, ok := entry.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("questions[%d] must be an object", i)
			}
			rawItems = append(rawItems, m)
		}
	case []map[string]any:
		rawItems = items
	default:
		return nil, errors.New("questions must be an array of question objects")
	}

	if len(rawItems) == 0 {
		return nil, errors.New("questions must contain at least one item")
	}

	out := make([]BatchQuestionInput, 0, len(rawItems))
	for i, item := range rawItems {
		title := strings.TrimSpace(firstNonEmptyString(item, "title", "question", "label"))
		prompt := strings.TrimSpace(firstNonEmptyString(item, "prompt"))
		details := strings.TrimSpace(firstNonEmptyString(item, "details", "description"))
		if title == "" && prompt != "" {
			title = CompactTaskTitle(prompt)
		}
		if title == "" {
			return nil, fmt.Errorf("questions[%d] requires title or prompt", i)
		}
		choices := Strings(item["choices"])
		defVal := strings.TrimSpace(firstNonEmptyString(item, "default"))
		kind := strings.TrimSpace(firstNonEmptyString(item, "kind", "fieldKind"))
		req := parseBoolValue(item["required"])
		out = append(out, BatchQuestionInput{
			Title:    title,
			Prompt:   prompt,
			Details:  details,
			Choices:  choices,
			Default:  defVal,
			Required: req,
			Kind:     kind,
		})
	}
	return validateBatchQuestions(out)
}

func validateBatchQuestions(items []BatchQuestionInput) ([]BatchQuestionInput, error) {
	if len(items) == 0 {
		return nil, errors.New("questions must contain at least one item")
	}
	out := make([]BatchQuestionInput, len(items))
	for i, item := range items {
		item.Title = strings.TrimSpace(item.Title)
		item.Prompt = strings.TrimSpace(item.Prompt)
		item.Details = strings.TrimSpace(item.Details)
		item.Default = strings.TrimSpace(item.Default)
		item.Kind = strings.TrimSpace(item.Kind)
		if item.Title == "" && item.Prompt != "" {
			item.Title = CompactTaskTitle(item.Prompt)
		}
		if item.Title == "" {
			return nil, fmt.Errorf("questions[%d] requires title or prompt", i)
		}
		item.Choices = slices.Clone(item.Choices)
		out[i] = item
	}
	return out, nil
}

// ParseBatchAnswers decodes answers supplied to question.submit_batch as either:
//   - a map of questionId -> answer (map[string]any or map[string]string)
//   - an array of {id, answer} (or {questionId, answer}) objects
//   - a JSON string encoding either form
func ParseBatchAnswers(raw any) (map[string]string, error) {
	if raw == nil {
		return nil, errors.New("answers is required")
	}
	if s, ok := raw.(string); ok {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return nil, errors.New("answers is required")
		}
		var decoded any
		if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
			return nil, fmt.Errorf("invalid answers JSON: %w", err)
		}
		raw = decoded
	}

	out := map[string]string{}
	switch v := raw.(type) {
	case map[string]string:
		for k, ans := range v {
			id := strings.TrimSpace(k)
			val := strings.TrimSpace(ans)
			if id != "" && val != "" {
				out[id] = val
			}
		}
	case map[string]any:
		for k, ans := range v {
			id := strings.TrimSpace(k)
			val := strings.TrimSpace(FormatValue(ans))
			if id != "" && val != "" {
				out[id] = val
			}
		}
	case []any:
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id := strings.TrimSpace(firstNonEmptyString(m, "id", "questionId"))
			val := strings.TrimSpace(FormatValue(m["answer"]))
			if id != "" && val != "" {
				out[id] = val
			}
		}
	case []map[string]any:
		for _, m := range v {
			id := strings.TrimSpace(firstNonEmptyString(m, "id", "questionId"))
			val := strings.TrimSpace(FormatValue(m["answer"]))
			if id != "" && val != "" {
				out[id] = val
			}
		}
	default:
		return nil, errors.New("answers must be a map of questionId->answer or array of {id, answer}")
	}

	if len(out) == 0 {
		return nil, errors.New("answers must contain at least one non-empty answer")
	}
	return out, nil
}

// NormalizeBatchQuestionRecords returns a deterministically ordered copy of question
// records within a batch (sorted by batchIndex, groupOrder, createdAt, then ID).
func NormalizeBatchQuestionRecords(records []Record) []Record {
	out := slices.Clone(records)
	sort.SliceStable(out, func(i, j int) bool {
		bi := batchRecordIndex(out[i])
		bj := batchRecordIndex(out[j])
		if bi > 0 && bj > 0 && bi != bj {
			return bi < bj
		}
		if (bi > 0) != (bj > 0) {
			return bi > 0
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func batchRecordIndex(q Record) int {
	if idx := q.IntProp("batchIndex"); idx > 0 {
		return idx
	}
	return q.IntProp("groupOrder")
}

// GroupQuestionBatches collects records sharing a non-empty batchId into ordered
// QuestionBatchGroup summaries.
func GroupQuestionBatches(records []Record) []QuestionBatchGroup {
	byID := map[string]*QuestionBatchGroup{}
	var order []string
	for _, q := range records {
		bid := strings.TrimSpace(q.StringProp("batchId"))
		if bid == "" {
			continue
		}
		grp, ok := byID[bid]
		if !ok {
			grp = &QuestionBatchGroup{
				BatchID: bid,
				Title:   cmp.Or(strings.TrimSpace(q.StringProp("batchTitle")), strings.TrimSpace(q.StringProp("groupTitle")), bid),
				TaskID:  strings.TrimSpace(q.StringProp("taskId")),
				PaneID:  strings.TrimSpace(q.StringProp("paneId")),
				LaneID:  strings.TrimSpace(q.StringProp("laneId")),
			}
			byID[bid] = grp
			order = append(order, bid)
		}
		if grp.TaskID == "" {
			grp.TaskID = strings.TrimSpace(q.StringProp("taskId"))
		}
		if grp.PaneID == "" {
			grp.PaneID = strings.TrimSpace(q.StringProp("paneId"))
		}
		if grp.LaneID == "" {
			grp.LaneID = strings.TrimSpace(q.StringProp("laneId"))
		}
		grp.Records = append(grp.Records, q)
	}

	out := make([]QuestionBatchGroup, 0, len(order))
	for _, bid := range order {
		grp := byID[bid]
		grp.Records = NormalizeBatchQuestionRecords(grp.Records)
		grp.Total = len(grp.Records)
		for _, q := range grp.Records {
			if t := q.IntProp("batchTotal"); t > grp.Total {
				grp.Total = t
			}
			switch q.StringProp("status") {
			case "answered":
				grp.Answered++
			case "open":
				grp.Open++
			}
		}
		out = append(out, *grp)
	}
	return out
}

// BatchBadge formats the compact display badge for a batched question record
// (e.g. "[Batch 1/3]"), returning "" for standalone non-batched questions.
func BatchBadge(q Record) string {
	if strings.TrimSpace(q.StringProp("batchId")) == "" {
		return ""
	}
	idx := batchRecordIndex(q)
	total := q.IntProp("batchTotal")
	if idx > 0 && total > 0 {
		return fmt.Sprintf("[Batch %d/%d]", idx, total)
	}
	if idx > 0 {
		return fmt.Sprintf("[Batch %d]", idx)
	}
	return "[Batch]"
}

// FormatBatchAnswerMarkdown renders a clean, structured Markdown answer bundle
// suitable for single-shot delivery to a waiting agent pane or MCP response.
func FormatBatchAnswerMarkdown(title, batchID string, items []BatchAnswerItem) string {
	headerTitle := strings.TrimSpace(title)
	if headerTitle == "" {
		headerTitle = "Questionnaire"
	}
	var b strings.Builder
	if strings.TrimSpace(batchID) != "" {
		fmt.Fprintf(&b, "[Questionnaire Answered: %s (%s)]", headerTitle, strings.TrimSpace(batchID))
	} else {
		fmt.Fprintf(&b, "[Questionnaire Answered: %s]", headerTitle)
	}
	for i, item := range items {
		num := i + 1
		if item.Index > 0 {
			num = item.Index
		}
		qLabel := strings.TrimSpace(item.Title)
		if qLabel == "" {
			qLabel = item.ID
		}
		ans := strings.TrimSpace(item.Answer)
		if strings.Contains(ans, "\n") {
			lines := strings.Split(ans, "\n")
			fmt.Fprintf(&b, "\n%d. %s: %s", num, qLabel, strings.TrimSpace(lines[0]))
			for _, ln := range lines[1:] {
				fmt.Fprintf(&b, "\n   %s", strings.TrimRight(ln, " \t\r"))
			}
		} else {
			fmt.Fprintf(&b, "\n%d. %s: %s", num, qLabel, ans)
		}
	}
	return b.String()
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if raw, ok := m[k]; ok && raw != nil {
			if s := strings.TrimSpace(FormatValue(raw)); s != "" {
				return s
			}
		}
	}
	return ""
}

func parseBoolValue(raw any) bool {
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1" || s == "yes"
	case int:
		return v != 0
	case float64:
		return v != 0
	default:
		return false
	}
}
