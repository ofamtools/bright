package fable

import "ofam.dev/mabuchii/internal/proto/sample"

// The rows of this package's sets, filled from the shared sample records.

type agentRow struct {
	id     string
	name   string
	model  string
	task   string
	state  string
	note   string
	mins   int
	tokens int
}

type taskRow struct {
	id      string
	title   string
	status  string
	project string
	prio    string
	owner   string
	lanes   int
}

type prRow struct {
	num    int
	title  string
	branch string
	state  string
	checks string
	author string
	add    int
	del    int
	mins   int
}

type stageRow struct {
	name  string
	state string
	secs  int
}

type pipeRow struct {
	name    string
	trigger string
	state   string
	stages  []stageRow
}

type questionRow struct {
	id      string
	from    string
	text    string
	options []string
	mins    int
}

type docRow struct {
	title string
	kind  string
	task  string
	lines int
	mins  int
}

func agents() []agentRow {
	var out []agentRow
	for _, r := range sample.Agents() {
		out = append(out, agentRow{r.ID, r.Name, r.Model, r.Task, r.State, r.Note, r.Mins, r.Tokens})
	}
	return out
}

func tasks() []taskRow {
	var out []taskRow
	for _, r := range sample.Tasks() {
		out = append(out, taskRow{r.ID, r.Title, r.Status, r.Project, r.Prio, r.Owner, r.Lanes})
	}
	return out
}

func prs() []prRow {
	var out []prRow
	for _, r := range sample.PRs() {
		out = append(out, prRow{r.Num, r.Title, r.Branch, r.State, r.Checks, r.Author, r.Add, r.Del, r.Mins})
	}
	return out
}

func pipelines() []pipeRow {
	var out []pipeRow
	for _, r := range sample.Pipelines() {
		var stages []stageRow
		for _, s := range r.Stages {
			stages = append(stages, stageRow{s.Name, s.State, s.Secs})
		}
		out = append(out, pipeRow{r.Name, r.Trigger, r.State, stages})
	}
	return out
}

func questions() []questionRow {
	var out []questionRow
	for _, r := range sample.Questions() {
		out = append(out, questionRow{r.ID, r.From, r.Text, r.Options, r.Mins})
	}
	return out
}

func docs() []docRow {
	var out []docRow
	for _, r := range sample.Docs() {
		out = append(out, docRow{r.Title, r.Kind, r.Task, r.Lines, r.Mins})
	}
	return out
}
