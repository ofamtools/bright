package questions

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
)

const submitBatchAction = "question.submit_batch"

// BatchProgress returns (answered, total) for a slice of questions in a batch.
func BatchProgress(qs []domain.Record) (answered, total int) {
	total = len(qs)
	for _, q := range qs {
		if t := q.IntProp("batchTotal"); t > total {
			total = t
		}
		if q.StringProp("status") == "answered" || strings.TrimSpace(q.StringProp("answer")) != "" {
			answered++
		}
	}
	return answered, total
}

// BatchGroupForRecord resolves all questions in s that share rec's batchId into a
// normalized QuestionBatchGroup. Returns false when rec has no batchId.
func BatchGroupForRecord(rec domain.Record, s page.Snapshot) (domain.QuestionBatchGroup, bool) {
	bid := strings.TrimSpace(rec.StringProp("batchId"))
	if bid == "" {
		return domain.QuestionBatchGroup{}, false
	}
	var matched []domain.Record
	for q := range page.Asks(s) {
		if strings.TrimSpace(q.StringProp("batchId")) == bid {
			matched = append(matched, q)
		}
	}
	if len(matched) == 0 {
		matched = []domain.Record{rec}
	}
	groups := domain.GroupQuestionBatches(matched)
	if len(groups) == 0 {
		return domain.QuestionBatchGroup{}, false
	}
	return groups[0], true
}

// BuildBatchFormAsk constructs a multi-field draft form.Ask covering every question in
// a batch questionnaire so the owner can fill and submit all answers at once.
func BuildBatchFormAsk(batch domain.QuestionBatchGroup, drafts map[string]string) form.Ask {
	ordered := domain.NormalizeBatchQuestionRecords(batch.Records)
	total := batch.Total
	if total < len(ordered) {
		total = len(ordered)
	}
	fields := make([]form.Field, 0, len(ordered))
	required := map[string]bool{}

	for i, q := range ordered {
		idx := batchOrder(q)
		if idx <= 0 {
			idx = i + 1
		}
		label := fmt.Sprintf("[%d/%d] %s", idx, total, FullText(q))
		if q.BoolProp("required") {
			label += " *"
			required[q.ID] = true
		}

		initial := strings.TrimSpace(drafts[q.ID])
		if initial == "" {
			initial = strings.TrimSpace(q.StringProp("answer"))
		}
		if initial == "" {
			initial = strings.TrimSpace(q.StringProp("default"))
		}

		opts := choices(q)
		fieldKind := strings.ToLower(strings.TrimSpace(q.StringProp("fieldKind")))
		fld := form.Field{
			Name:       q.ID,
			Label:      label,
			Type:       domain.PropText,
			Value:      initial,
			ExpandMode: form.ExpandInsert,
		}
		switch {
		case len(opts) > 0:
			fld.Type = domain.PropEnum
			fld.Options = opts
		case fieldKind == "confirm" || fieldKind == "bool":
			fld.Type = domain.PropBool
			lower := strings.ToLower(initial)
			fld.Value = lower == "true" || lower == "yes" || lower == "1"
		}
		fields = append(fields, fld)
	}

	title := cmp.Or(strings.TrimSpace(batch.Title), batch.BatchID, "Batch Questionnaire")
	return form.Ask{
		Record: domain.Record{
			Kind: "question",
			ID:   batch.BatchID,
			Props: map[string]any{
				"title":      title,
				"batchId":    batch.BatchID,
				"batchTitle": title,
				"taskId":     batch.TaskID,
				"paneId":     batch.PaneID,
				"laneId":     batch.LaneID,
			},
		},
		Fields:     fields,
		Draft:      true,
		Required:   required,
		ExpandMode: form.ExpandInsert,
	}
}

// BuildBatchFormSpec builds a mountable page.Spec for a batch questionnaire multi-field form.
func BuildBatchFormSpec(batch domain.QuestionBatchGroup, drafts map[string]string) page.Spec {
	return form.Spec(BuildBatchFormAsk(batch, drafts))
}

// BatchSubmitArgs converts submitted multi-field form values (questionId -> value) into
// the exact argument map accepted by question.submit_batch.
func BatchSubmitArgs(batchID string, values map[string]any) map[string]any {
	answers := make(map[string]any, len(values))
	for k, v := range values {
		id := strings.TrimSpace(k)
		if id == "" || v == nil {
			continue
		}
		formatted := strings.TrimSpace(domain.FormatValue(v))
		if formatted == "" {
			continue
		}
		answers[id] = formatted
	}
	return map[string]any{
		"batchId": strings.TrimSpace(batchID),
		"answers": answers,
	}
}

func batchOrder(q domain.Record) int {
	if idx := q.IntProp("batchIndex"); idx > 0 {
		return idx
	}
	return q.IntProp("groupOrder")
}

func batchInitialAnswers(qs []domain.Record, drafts map[string]string) map[string]any {
	out := make(map[string]any, len(qs))
	for _, q := range qs {
		val := strings.TrimSpace(drafts[q.ID])
		if val == "" {
			val = strings.TrimSpace(q.StringProp("answer"))
		}
		if val == "" {
			val = strings.TrimSpace(q.StringProp("default"))
		}
		if val != "" {
			out[q.ID] = val
		}
	}
	return out
}

func batchGroupSummary(grp group) string {
	if grp.batchID == "" {
		return ""
	}
	answered, total := BatchProgress(grp.questions)
	return fmt.Sprintf("Batch %d/%d", answered, total)
}

func (p *Page) openBatchForm(s page.Snapshot) []page.Effect {
	out := p.saveDraft()
	grp, ok := p.active(groupQuestions(p.filter, s))
	if !ok || grp.batchID == "" {
		return append(out, page.Status{Text: "Focused question is not part of a batch questionnaire", IsErr: true})
	}
	initial := batchInitialAnswers(grp.questions, p.drafts)
	return append(out, page.Ask{
		Action: submitBatchAction,
		Args: map[string]any{
			"batchId": grp.batchID,
			"answers": initial,
		},
	})
}
