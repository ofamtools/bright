package runs

import (
	"fmt"
	"regexp"
	"strings"

	"ofam.dev/mabuchii/internal/page"
)

// why is the reason that a step stopped its run: in a few words, and in lines to read.
type why struct {
	short string
	lines []string
}

func (w why) brief() string  { return w.short }
func (w why) full() []string { return w.lines }

var (
	failedTest  = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)
	testMessage = regexp.MustCompile(`^\s+\S+\.\w+:\d+: (.+)$`)
	codeError   = regexp.MustCompile(`^(?:vet: )?(\S+\.\w+):(\d+)(?::\d+)?: (.+)$`)
	exitStatus  = regexp.MustCompile(`exit status (\d+)`)
	paneExit    = regexp.MustCompile(`exited with code (-?\d+)`)
	wantedText  = regexp.MustCompile(`gate failed: expected "(.*)" in prior output`)
)

const mostReasons = 3

// whyFailed reads the reason out of what the engine stored about the run and what the step
// printed. It guesses nothing: what it does not know, it quotes.
func whyFailed(step page.StepResult, summary, output string) why {
	_, reason, _ := strings.Cut(summary, step.Name+": ")
	if reason == "" {
		reason = summary
	}
	if m := wantedText.FindStringSubmatch(reason); m != nil {
		return why{fmt.Sprintf("“%s” is not in what came out before", m[1]), []string{
			fmt.Sprintf("It looked for “%s” in what the step before it gave, and that is not there.", m[1])}}
	}
	if strings.Contains(reason, "working tree is not clean") {
		return why{"some changes are not committed", []string{"It starts only when everything is committed, and some changes are not."}}
	}
	if strings.Contains(reason, "contract SHA mismatch") {
		return why{"a protected file was changed", []string{"A file that must stay as it is was changed."}}
	}
	if m := paneExit.FindStringSubmatch(reason); m != nil {
		return why{"the agent's terminal ended with an error", []string{
			"The terminal of the agent ended with error " + m[1] + ", before the agent said that it was done."}}
	}
	if kindOf(step.Kind) == kindAgent {
		said := strings.TrimSpace(output)
		if said == "" {
			said = reason
		}
		return why{"the agent says it did not work", append([]string{"The agent says that it did not work:"}, strings.Split(said, "\n")...)}
	}
	lines := strings.Split(output, "\n")
	if w, ok := failedTests(lines); ok {
		return w
	}
	if w, ok := codeErrors(lines); ok {
		return w
	}
	last := lastLine(lines)
	m := exitStatus.FindStringSubmatch(reason)
	if m == nil {
		reason = oneLine(reason)
		return why{reason, []string{upper(reason)}}
	}
	text := "The command ended with error " + m[1] + "."
	if m[1] == "127" {
		text = "A program that the command needs is not there."
	}
	if last == "" {
		return why{"the command ended with error " + m[1], []string{text, "It said nothing."}}
	}
	return why{last, []string{text, "The last thing it said:", last}}
}

func failedTests(lines []string) (why, bool) {
	type fail struct{ name, text string }
	var all []fail
	for i, line := range lines {
		m := failedTest.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		f := fail{name: m[1]}
		if n := len(all); n > 0 && strings.HasPrefix(f.name, all[n-1].name+"/") {
			all = all[:n-1] // the part of a test that failed says more than the test itself
		}
		for _, next := range lines[i+1 : min(len(lines), i+12)] {
			if failedTest.MatchString(next) {
				break
			}
			if msg := testMessage.FindStringSubmatch(next); msg != nil {
				f.text = oneLine(msg[1])
				break
			}
		}
		all = append(all, f)
	}
	if len(all) == 0 {
		return why{}, false
	}
	w := why{short: plural(len(all), "test fails", "tests fail")}
	w.lines = []string{w.short + ":"}
	for _, f := range all[:min(len(all), mostReasons)] {
		w.lines = append(w.lines, "✗ "+f.name)
		if f.text != "" {
			w.lines = append(w.lines, "  "+f.text)
		}
	}
	return withMore(w, len(all)), true
}

func codeErrors(lines []string) (why, bool) {
	var all []string
	for _, line := range lines {
		if m := codeError.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			all = append(all, "✗ "+m[1]+" line "+m[2]+": "+oneLine(m[3]))
		}
	}
	if len(all) == 0 {
		return why{}, false
	}
	w := why{short: plural(len(all), "mistake", "mistakes") + " in the code"}
	w.lines = append([]string{w.short + ":"}, all[:min(len(all), mostReasons)]...)
	return withMore(w, len(all)), true
}

func withMore(w why, n int) why {
	if n > mostReasons {
		w.lines = append(w.lines, fmt.Sprintf("and %d more", n-mostReasons))
	}
	return w
}

func lastLine(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if line := oneLine(lines[i]); line != "" {
			return line
		}
	}
	return ""
}
