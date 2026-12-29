// Package detail is the record of the Pageton set: one pull request as aligned
// label and value pairs, in three tabs, with a log view one step down the stack.
package detail

import (
	"strings"

	"ofam.dev/mabuchii/internal/proto/sample"
)

// check is one CI check of a pull request.
type check struct {
	name     string
	state    string // passed, failed, running
	optional bool
	secs     int
	left     int // ticks until a running check ends
	log      []string
}

// file is one changed file.
type file struct {
	path     string
	add, del int
}

// record is a pull request with what hangs off it.
type record struct {
	pr     sample.PR
	checks []check
	files  []file
	task   sample.Task
	agent  sample.Agent
}

var checkNames = []string{"gofmt", "go vet", "unit tests", "archtest", "lint"}

func records() []record {
	var out []record
	for _, pr := range sample.PRs() {
		r := record{pr: pr}
		for i, name := range checkNames {
			c := check{name: name, state: "passed", optional: name == "lint", secs: 4 + i*19 + pr.Num%7}
			switch {
			case pr.Checks == "failing" && i == 3+pr.Num%2:
				c.state = "failed"
			case pr.Checks == "running" && i >= 2:
				c.state, c.left = "running", -1
			}
			c.log = logOf(c, pr)
			r.checks = append(r.checks, c)
		}
		lane := strings.TrimPrefix(strings.TrimPrefix(pr.Branch, "lane/"), "proto/")
		pkg, _, _ := strings.Cut(lane, "-")
		for i, f := range []struct {
			path  string
			share int
		}{
			{"internal/" + pkg + "/" + strings.ReplaceAll(lane, "-", "_") + ".go", 50},
			{"internal/" + pkg + "/" + strings.ReplaceAll(lane, "-", "_") + "_test.go", 27},
			{"internal/store/builtin_records/" + pkg + ".json", 12},
			{"docs/designs/" + lane + "-design.md", 8},
			{"CHANGELOG.md", 3},
		} {
			add, del := pr.Add*f.share/100, pr.Del*f.share/100
			if i == 0 {
				add, del = pr.Add-pr.Add*50/100, pr.Del-pr.Del*50/100
			}
			if add+del > 0 {
				r.files = append(r.files, file{f.path, add, del})
			}
		}
		for _, t := range sample.Tasks() {
			if t.Owner == pr.Author {
				r.task = t
			}
		}
		for _, a := range sample.Agents() {
			if a.Name == pr.Author {
				r.agent = a
			}
		}
		out = append(out, r)
	}
	return out
}

func logOf(c check, pr sample.PR) []string {
	head := []string{
		"$ " + c.name + " ./...   on " + pr.Branch,
		"ok    bright/internal/keymap     0.412s",
		"ok    bright/internal/render     1.038s",
	}
	switch c.state {
	case "failed":
		return append(head,
			"FAIL  bright/internal/"+strings.ReplaceAll(c.name, " ", "")+"   2.204s",
			"✗ form.go:212: cross-receiver access to .cursor",
			"✗ 1 of 148 checks failed",
			"exit status 1")
	case "running":
		return append(head, "…   bright/internal/store      running")
	}
	return append(head, "ok    bright/internal/store      3.377s", "✓ all checks passed", "exit status 0")
}

// tally counts the checks by state.
func tally(checks []check) (passed, failed, running int) {
	for _, c := range checks {
		switch c.state {
		case "passed":
			passed++
		case "failed":
			failed++
		default:
			running++
		}
	}
	return
}
