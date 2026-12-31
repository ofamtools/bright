// Package pipelineactions prepares the same confirmations on Runs and Queues.
package pipelineactions

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

//go:embed questions.json
var questionsJSON []byte

var words struct {
	Cancel, WithoutTask, UnknownTask, UnknownPipeline, Untitled, NoStep string
	Questions                                                           map[string]struct{ Title, Button, Body string }
}

func init() {
	if err := json.Unmarshal(questionsJSON, &words); err != nil {
		panic(err)
	}
}

// Title avoids exposing a record ID when the label is missing.
func Title(r domain.Record) string {
	if name := r.Title(); name != "" && name != r.ID {
		return name
	}
	return words.Untitled
}

// Confirm keeps the exact target and arguments chosen before opening the dialog.
func Confirm(s page.Snapshot, key, target, detail string, then page.Effect, values ...any) []page.Effect {
	if !s.Flag("pipelines.confirm_actions", true) {
		return []page.Effect{then}
	}
	q := words.Questions[key]
	return []page.Effect{page.Confirm{
		Title: q.Title, Target: target, Detail: detail, Body: fmt.Sprintf(q.Body, values...),
		ConfirmLabel: q.Button, CancelLabel: words.Cancel, Then: then,
	}}
}

func Steer(s page.Snapshot, action page.Run, target, detail, step string) []page.Effect {
	return Confirm(s, action.Action, target, detail, action, cmp.Or(step, words.NoStep))
}

// Start preserves bound-action handling, including wait and custom binding arguments.
func Start(s page.Snapshot, args map[string]any) []page.Effect {
	pipe, _ := s.Record(domain.Ref{Kind: "pipeline", ID: domain.FormatValue(args["id"])})
	task := words.WithoutTask
	if id := cmp.Or(domain.FormatValue(args["taskId"]), pipe.StringProp("taskId")); id != "" {
		task = s.TaskTitle(id)
		if task == "" || task == id {
			task = words.UnknownTask
		}
	}
	return Confirm(s, "pipeline.run", cmp.Or(pipe.StringProp("title"), words.UnknownPipeline), "", page.Bound{Action: "pipeline.run", Args: args}, task)
}
