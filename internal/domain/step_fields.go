package domain

import "encoding/json"

// What a pipeline does when it is started while it or another one runs, and after a restart.
const (
	RunsAny   = "any"
	RunsOne   = "one"   // one at a time, and one more that waits
	RunsAlone = "alone" // begins when no other pipeline is at work, and then the others wait; until then they go on

	RestartLeave = "leave"
	RestartAgain = "again"
)

// Where an answer leads, and what a step keeps its answer for.
const (
	AnswerOn   = "on"
	AnswerBack = "back"
	AnswerEnd  = "end"

	RememberCommit = "commit" // while the commit is the same
	RememberFiles  = "files"  // while the files are the same
)

// What happens with the agent that Mabuchii started for a step, once it has said how the step ended.
const (
	WhenDoneKeep = "keep"
	WhenDoneStop = "stop" // unless somebody typed into its pane
)

// StepAnswer is where one answer of a step leads.
type StepAnswer struct {
	Go          string   `json:"go"`                    // on, back or end
	To          string   `json:"to,omitempty"`          // the ID of the step that gets the work back
	NeedsReason bool     `json:"needsReason,omitempty"` // refused without a reason
	Times       int      `json:"times,omitempty"`       // how often in one run
	Then        string   `json:"then,omitempty"`        // after that: the ID of a step, or end
	Skip        []string `json:"skip,omitempty"`        // steps that are passed over on the way back here
}

// StepFields are the fields that every step can have, whatever its kind.
type StepFields struct {
	Answers      map[string]StepAnswer `json:"answers,omitempty"`      // only one of these ends the step
	NotBy        []string              `json:"notBy,omitempty"`        // not the agent that did these steps
	Remember     string                `json:"remember,omitempty"`     // commit or files
	OnlyWhenSent bool                  `json:"onlyWhenSent,omitempty"` // passed over on the normal way
	PaneID       string                `json:"paneId,omitempty"`       // an agent step goes to this pane while it is open
	CleanEnv     bool                  `json:"cleanEnv,omitempty"`     // a command gets no MABUCHII_ / MAB_ values
	Handoff      bool                  `json:"handoff,omitempty"`      // refused without a text for the next agent
	Model        string                `json:"model,omitempty"`        // that the program of the agent is started with
	WhenDone     string                `json:"whenDone,omitempty"`     // keep or stop
	CheckInFields
}

// PipelineFields are the fields of a pipeline that say how it runs.
type PipelineFields struct {
	Runs         string   `json:"runs,omitempty"`         // any, one or alone
	AfterRestart string   `json:"afterRestart,omitempty"` // leave or again
	RestartTimes int      `json:"restartTimes,omitempty"` // at most so often
	Needs        []string `json:"needs,omitempty"`        // the values that a run cannot begin without
}

// ReadStepFields reads them from the record of a step.
func ReadStepFields(rec Record) StepFields {
	var f StepFields
	readProp(rec, "answers", &f.Answers)
	readProp(rec, "notBy", &f.NotBy)
	f.Remember = rec.StringProp("remember")
	f.OnlyWhenSent = rec.BoolProp("onlyWhenSent")
	f.PaneID = rec.StringProp("paneId")
	f.CleanEnv = rec.BoolProp("cleanEnv")
	f.CheckInFields = readCheckIns(rec)
	f.Handoff = rec.BoolProp("handoff")
	f.Model = rec.StringProp("model")
	f.WhenDone = rec.StringProp("whenDone")
	return f
}

// ReadPipelineFields reads them from the record of a pipeline. What is not set is as it always was.
func ReadPipelineFields(rec Record) PipelineFields {
	f := PipelineFields{Runs: rec.StringProp("runs"), AfterRestart: rec.StringProp("afterRestart"), RestartTimes: rec.IntProp("restartTimes")}
	readProp(rec, "needs", &f.Needs)
	if f.Runs == "" {
		f.Runs = RunsAny
	}
	if f.AfterRestart == "" {
		f.AfterRestart = RestartLeave
	}
	return f
}

// readProp reads a JSON value into a typed one. It can be stored as text too.
func readProp(rec Record, name string, into any) {
	raw := rec.Props[name]
	if raw == nil {
		return
	}
	b, isText := []byte(nil), false
	if text, ok := raw.(string); ok {
		b, isText = []byte(text), true
	}
	if !isText {
		b, _ = json.Marshal(raw)
	}
	_ = json.Unmarshal(b, into)
}
