package domain

import (
	_ "embed"
	"encoding/json"
	"strings"
)

// Local commands are handled by the tool itself and have no assistant reply.
// Match the entire submitted text, never paths, arguments or prose about a command.
//
//go:embed turn_commands.json
var commandCopy []byte

var commandMarkers = func() map[string]string {
	var markers map[string]string
	if err := json.Unmarshal(commandCopy, &markers); err != nil {
		panic(err)
	}
	return markers
}()

// LocalCommandMarker is the literal receipt for a local agent command.
func LocalCommandMarker(turn Record) string {
	prompt := strings.TrimSpace(turn.StringProp("prompt"))
	if !strings.HasPrefix(prompt, "/") || IsShellHarness(turn.StringProp("harness")) {
		return ""
	}
	return commandMarkers[prompt]
}

// CompletedCommand reports a receipt only when the command has actually finished.
func CompletedCommand(turn Record) string {
	if turn.StringProp("status") != "done" || turn.BoolProp(HookOpenProp) {
		return ""
	}
	return LocalCommandMarker(turn)
}
