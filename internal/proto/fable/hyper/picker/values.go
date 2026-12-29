// Package picker is the overlay of the Hyperskills set: a value picked from a
// list that opens over the screen, takes every key while it is open and gives
// the keys back to where they were.
package picker

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/sample"
)

// option is one value a slot can take, with a note that helps to choose.
type option struct{ value, note string }

// slot is one value of the command. picked is always one of its options.
type slot struct {
	label, flag string
	opts        []option
	picked      string
}

func (s *slot) pick(v string)     { s.picked = v }
func (s *slot) name() string      { return s.label }
func (s *slot) value() string     { return s.picked }
func (s *slot) choices() []option { return s.opts }

// arg is the part of the command this slot adds, or nothing for no agent.
func (s *slot) arg() string {
	if s.picked == noAgent {
		return ""
	}
	return " " + s.flag + " " + s.picked
}

func (s *slot) note() string {
	for _, o := range s.opts {
		if o.value == s.picked {
			return o.note
		}
	}
	return ""
}

// matching lists the options that hold the filter text.
func (s *slot) matching(filter string) []option {
	var out []option
	needle := strings.ToLower(strings.TrimSpace(filter))
	for _, o := range s.opts {
		if strings.Contains(strings.ToLower(o.value+" "+o.note), needle) {
			out = append(out, o)
		}
	}
	return out
}

// noAgent is a real choice, not a missing one: it is picked like any other
// value and differs from leaving the picker with esc.
const noAgent = "none"

func slots() []*slot {
	repo := &slot{label: "Repo", flag: "--repo", picked: "bright", opts: []option{
		{"bright", "~/proj/bright"}, {"hub", "~/hub"}, {"ochazuke", "~/proj/ochazuke"},
		{"matomeru", "~/proj/matomeru"}, {"o-dotfiles", "~/proj/o-dotfiles"},
	}}
	branches := []option{{"main", "the default branch"}}
	for _, pr := range sample.PRs() {
		if pr.State != "merged" {
			branches = append(branches, option{pr.Branch, "#" + strconv.Itoa(pr.Num) + " " + pr.State + ", CI " + pr.Checks})
		}
	}
	models := []option{{noAgent, "no agent starts"}}
	seen := map[string]int{}
	var order []string
	for _, a := range sample.Agents() {
		if seen[a.Model] == 0 {
			order = append(order, a.Model)
		}
		seen[a.Model]++
	}
	for _, m := range order {
		models = append(models, option{m, strconv.Itoa(seen[m]) + " running now"})
	}
	base := &slot{label: "Base branch", flag: "--base", picked: "main", opts: branches}
	agent := &slot{label: "Agent", flag: "--agent", picked: noAgent, opts: models}
	return []*slot{repo, base, agent}
}

// command is the one clean line the screen gives back.
func command(ss []*slot) string {
	out := "bright worktree add"
	for _, s := range ss {
		out += s.arg()
	}
	return out
}
