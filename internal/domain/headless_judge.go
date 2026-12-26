package domain

import "fmt"

// BuildHeadlessJudgeCommand runs a harness as a plain model that only answers. What it reads
// comes from an agent and may try to give it orders, so it gets no tools, no settings, no
// hooks and no memory. Only Claude can be started like that.
func BuildHeadlessJudgeCommand(harness, binary, model, system, input string) (string, []string, error) {
	if harness != "claude" {
		return "", nil, fmt.Errorf("%s cannot run without its tools", harness)
	}
	if binary == "" {
		binary = harness
	}
	return binary, []string{
		"-p", input, "--output-format", "json", "--model", model, "--system-prompt", system,
		"--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands", "--no-session-persistence", "--effort", "low",
	}, nil
}
