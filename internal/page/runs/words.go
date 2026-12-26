package runs

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// The kinds of a step as they are stored. A gate asks the owner, or looks for a text.
const (
	kindAgent   = "agent"
	kindCommand = "shell"
	kindBright  = "record"
	kindGate    = "gate"

	// askOwner is what a gate expects when it waits for the owner.
	askOwner = "APPROVE"
)

// asksOwner is a gate that waits for the owner instead of looking for a text.
func asksOwner(expect string) bool {
	return strings.TrimSpace(expect) == "" || strings.EqualFold(strings.TrimSpace(expect), askOwner)
}

// kindOf also knows the other names that a step kind may be stored under.
func kindOf(stored string) string {
	switch k := strings.ToLower(strings.TrimSpace(stored)); k {
	case "action", "verb":
		return kindBright
	case "":
		return kindAgent
	default:
		return k
	}
}

// who does a step, in a word or two. expect is what a gate looks for.
func who(kind, agent, expect string) string {
	switch kindOf(kind) {
	case kindAgent:
		return agentName(agent)
	case kindCommand:
		return "a command"
	case kindBright:
		return "Bright"
	case kindGate:
		if asksOwner(expect) {
			return "you"
		}
		return "a check"
	}
	return kind
}

func agentName(name string) string {
	if name = strings.TrimSpace(name); name == "" {
		return "an agent"
	}
	return upper(name)
}

// stepName leaves out the number that some steps have in front of their name.
func stepName(name string) string {
	name = strings.TrimSpace(name)
	if num, rest, ok := strings.Cut(name, ". "); ok && num != "" && strings.Trim(num, "0123456789") == "" {
		return strings.TrimSpace(rest)
	}
	return name
}

// blanks are the places in an instruction that Bright fills in, and how people see them.
var blanks = [][2]string{
	{"{{taskTitle}}", "‹the task›"},
	{"{{taskId}}", "‹task number›"},
	{"{{taskNotes}}", "‹its notes›"},
	{"{{taskStatus}}", "‹its status›"},
	{"{{taskPriority}}", "‹its priority›"},
	{"{{lastOutput}}", "‹what came out before›"},
	{"{{projectTitle}}", "‹the project›"},
	{"{{pipelineTitle}}", "‹the pipeline›"},
	{"{{artifactsDir}}", "‹folder of the run›"},
	{"{{artifactPaths}}", "‹files so far›"},
	{"{{worktreePath}}", "‹the working copy›"},
	{"{{branch}}", "‹the branch›"},
}

// shown writes the blanks of a stored text as people see them, and stored turns them back.
func shown(text string) string {
	for _, b := range blanks {
		text = strings.ReplaceAll(text, b[0], b[1])
	}
	return strings.NewReplacer("{{", "‹", "}}", "›").Replace(text)
}

func stored(text string) string {
	for _, b := range blanks {
		text = strings.ReplaceAll(text, b[1], b[0])
	}
	return strings.NewReplacer("‹", "{{", "›", "}}").Replace(text)
}

// readable is an instruction to read, not to edit: with the task's name in it once a run has
// one, and without its number.
func readable(text, task string) string {
	for _, drop := range []string{" ({{taskId}})", "({{taskId}})"} {
		text = strings.ReplaceAll(text, drop, "")
	}
	if task != "" {
		text = strings.ReplaceAll(text, "{{taskTitle}}", "“"+task+"”")
	}
	return strings.ReplaceAll(shown(text), "‹the task›", "the task")
}

// brightDoes is an action that Bright runs as a step, in words: "marks the task as done".
func brightDoes(action string, args map[string]any, s page.Snapshot) string {
	value := strings.ReplaceAll(domain.FormatValue(args["value"]), "_", " ")
	action = strings.TrimSpace(action)
	switch {
	case action == "":
		return "does nothing yet"
	case action == "task.complete":
		return "marks the task as done"
	case action == "record.set" && args["kind"] == "task" && args["key"] == "status":
		return "marks the task as " + value
	case action == "record.set" && args["kind"] == "task":
		return fmt.Sprintf("sets the task's %s to %s", domain.FormatValue(args["key"]), value)
	case action == "pr.create":
		return "opens a draft pull request"
	case action == "pr.babysit":
		return "watches the checks of the pull request"
	}
	if cat, ok := s.(page.ActionCatalog); ok {
		all := cat.Actions()
		if i := slices.IndexFunc(all, func(a page.Action) bool { return a.ID == action }); i >= 0 {
			return "does this: " + strings.ToLower(all[i].Title)
		}
	}
	return "does this: " + strings.NewReplacer(".", " ", "_", " ").Replace(action)
}

// took is a duration as a clock has it, and long the same in one full word.
func took(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Second:
		return "under 1s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func long(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "a minute"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func upper(text string) string {
	if text == "" {
		return ""
	}
	r := []rune(text)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// with puts before in front of a text that is not empty.
func with(before, text string) string {
	if text == "" {
		return ""
	}
	return before + text
}
