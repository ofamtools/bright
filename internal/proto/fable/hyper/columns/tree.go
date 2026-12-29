// Package columns is the record of the Hyperskills set: one task and all that
// hangs on it, walked in Miller columns that remember every place.
package columns

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// node is one place in the hierarchy. A node with kids opens as a column; a
// node without shows its body in the preview.
type node struct {
	name, note, state string
	group             bool // a group of things, shown with how many it holds
	kids              []*node
	body              []line
}

// line is one row of a preview: a label with its value, or plain text.
type line struct{ label, text string }

func kv(label, value string) line { return line{label, value} }
func plain(s string) line         { return line{text: s} }

func tree() *node {
	root := &node{name: "Tasks"}
	for _, t := range sample.Tasks() {
		root.kids = append(root.kids, taskNode(t))
	}
	return root
}

func taskNode(t sample.Task) *node {
	owner := t.Owner
	if owner == "" {
		owner = "nobody yet"
	}
	n := &node{name: t.ID, note: t.Title, state: t.Status}
	n.kids = append(n.kids, &node{name: "Summary", body: []line{
		plain(t.Title), plain(""),
		kv("Status", t.Status), kv("Priority", t.Prio), kv("Project", t.Project),
		kv("Owner", owner), kv("Lanes", strconv.Itoa(t.Lanes)),
	}})

	lanes := &node{name: "Lanes", group: true}
	for i := range t.Lanes {
		state := "merged"
		if i == 0 && t.Status != "done" {
			state = "running"
		}
		branch := "lane/" + t.ID + "-" + strconv.Itoa(i+1)
		lanes.kids = append(lanes.kids, &node{name: branch, state: state, body: []line{
			kv("Branch", branch), kv("Worktree", ".worktrees/"+t.ID+"-"+strconv.Itoa(i+1)),
			kv("State", state), kv("Task", t.ID),
		}})
	}

	prs := &node{name: "Pull requests", group: true}
	for _, pr := range sample.PRs() {
		if pr.Author != t.Owner {
			continue
		}
		p := &node{name: "#" + strconv.Itoa(pr.Num), note: pr.Title, state: pr.Checks}
		for _, name := range []string{"gofmt", "vet", "test", "archtest"} {
			state := "passed"
			if name == "test" && pr.Checks != "passing" {
				state = pr.Checks
			}
			p.kids = append(p.kids, &node{name: name, state: state, body: []line{
				kv("Check", name), kv("State", state), kv("Of", "#"+strconv.Itoa(pr.Num)+" "+pr.Title),
				kv("Branch", pr.Branch),
			}})
		}
		prs.kids = append(prs.kids, p)
	}

	docs := &node{name: "Documents", group: true}
	for _, d := range sample.Docs() {
		if d.Task == t.ID {
			docs.kids = append(docs.kids, &node{name: d.Title, body: []line{
				plain(d.Title), plain(""),
				kv("Kind", d.Kind), kv("Length", strconv.Itoa(d.Lines)+" lines"), kv("Edited", look.Ago(d.Mins)+" ago"),
			}})
		}
	}

	asks := &node{name: "Questions", group: true}
	for _, q := range sample.Questions() {
		if q.From != t.Owner {
			continue
		}
		ask := &node{name: q.ID, note: q.Text, state: "waiting"}
		for _, opt := range q.Options {
			ask.kids = append(ask.kids, &node{name: opt, body: []line{
				plain(q.Text), plain(""), kv("Answer", opt), kv("Asked by", q.From), kv("Waiting", look.Ago(q.Mins)),
			}})
		}
		asks.kids = append(asks.kids, ask)
	}

	agents := &node{name: "Agents", group: true}
	for _, a := range sample.Agents() {
		if a.Task == t.ID {
			agents.kids = append(agents.kids, &node{name: a.Name, state: a.State, body: []line{
				kv("Pane", a.ID), kv("Model", a.Model), kv("State", a.State), kv("Doing", a.Note),
				kv("Running", look.Ago(a.Mins)), kv("Tokens", strconv.Itoa(a.Tokens)),
			}})
		}
	}
	n.kids = append(n.kids, lanes, prs, docs, asks, agents)
	return n
}
