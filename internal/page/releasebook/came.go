package releasebook

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/page"
)

// StoredOutput is how much of the output of a step stands in the run itself.
const StoredOutput = 2000

var escapes = regexp.MustCompile("\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|[@-_])")

// Clean is what a step printed, without the colours of a terminal.
func Clean(text string) string {
	text = escapes.ReplaceAllString(strings.ReplaceAll(text, "\r\n", "\n"), "")
	return strings.ReplaceAll(text, "\t", "    ")
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// isList is how a list of data begins, also one that was cut. "[main 1a2b3c] Fix it" is text.
var isList = regexp.MustCompile(`^\[\s*[\[{"\]]`)

// ofData is a word for output that is meant for the next step and not for people.
func ofData(output string) (string, bool) {
	output = strings.TrimSpace(output)
	if !strings.HasPrefix(output, "{") && !isList.MatchString(output) && !strings.HasSuffix(output, "\n}") {
		return "", false
	}
	var data struct{ Answer, Tag, Branch string }
	_ = json.Unmarshal([]byte(output), &data)
	return cmp.Or(oneLine(data.Answer), data.Tag, data.Branch, "done"), true
}

// Came is what a step gave that went well, in a few words. command is true for one that ran a command.
func Came(st page.StepResult, command bool) string {
	if text, ok := ofData(st.Output); ok {
		return text
	}
	first, last := "", ""
	for _, line := range strings.Split(Clean(st.Output), "\n") {
		if line = oneLine(line); line != "" {
			last = line
		}
		if line = oneLine(strings.TrimLeft(line, "#*- ")); first == "" {
			first = line
		}
	}
	if command && len(st.Output) < StoredOutput {
		return last
	}
	return first
}

// Took is a duration as a clock has it.
func Took(d time.Duration) string {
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
