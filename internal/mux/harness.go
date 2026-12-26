package mux

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"bright/internal/domain"
)

// HarnessSpec describes how to launch one of the supported CLI AI agents or shell.
type HarnessSpec struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Binary          string `json:"binary"`
	Model           string `json:"model"`
	Effort          string `json:"effort"`
	InteractiveArgs string `json:"interactiveArgs"`
	BatchArgs       string `json:"batchArgs"`
	TakesModel      string `json:"modelArgs,omitempty"` // how it is given a model, such as --model {model}
	Installed       bool   `json:"installed"`
}

// BuiltinHarness returns the default HarnessSpec for claude, codex, antigravity, omp, or shell.
func BuiltinHarness(id string) HarnessSpec {
	var spec HarnessSpec
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "claude":
		spec = HarnessSpec{
			ID: "claude", Title: "Claude Code", Binary: "claude", Model: "default", Effort: "high",
			InteractiveArgs: "", BatchArgs: "-p --output-format text", TakesModel: "--model {model}",
		}
	case "codex":
		spec = HarnessSpec{
			ID: "codex", Title: "OpenAI Codex", Binary: "codex", Model: "default", Effort: "high",
			InteractiveArgs: "", BatchArgs: "exec", TakesModel: "--model {model}",
		}
	case "antigravity", "agy":
		spec = HarnessSpec{
			ID: "antigravity", Title: "Antigravity (agy)", Binary: "agy", Model: "default", Effort: "high",
			InteractiveArgs: "", BatchArgs: "-p --output-format text", TakesModel: "--model {model}",
		}
	case "omp":
		spec = HarnessSpec{
			ID: "omp", Title: "Oh My Pi (omp)", Binary: "omp", Model: "default", Effort: "high",
			InteractiveArgs: "", BatchArgs: "-p", TakesModel: "--model {model}",
		}
	default:
		bin := "zsh"
		if _, err := exec.LookPath(bin); err != nil {
			for _, fallback := range []string{"bash", "sh"} {
				if _, ferr := exec.LookPath(fallback); ferr == nil {
					bin = fallback
					break
				}
			}
		}
		spec = HarnessSpec{
			ID: "shell", Title: "Interactive Shell", Binary: bin, Model: "local", Effort: "none",
			InteractiveArgs: "-l", BatchArgs: "-lc",
		}
	}
	_, err := exec.LookPath(spec.Binary)
	spec.Installed = err == nil
	return spec
}

// HarnessFromRecord builds a HarnessSpec from a store `harness` record.
func HarnessFromRecord(rec domain.Record) HarnessSpec {
	base := BuiltinHarness(rec.ID)
	if binary := rec.StringProp("binary"); base.ID == "shell" && rec.ID != base.ID && binary != "" && !onlyShell(binary) {
		base = HarnessSpec{ID: rec.ID, Title: rec.ID, Model: "default"} // a program that Bright does not know
	}
	if v := rec.StringProp("title"); v != "" {
		base.Title = v
	}
	if v := rec.StringProp("binary"); v != "" {
		base.Binary = v
	}
	if v := rec.StringProp("model"); v != "" {
		base.Model = v
	}
	if v := rec.StringProp("effort"); v != "" {
		base.Effort = v
	}
	if v := rec.StringProp("interactiveArgs"); v != "" {
		base.InteractiveArgs = v
	}
	if v := rec.StringProp("batchArgs"); v != "" {
		base.BatchArgs = v
	}
	if v := rec.StringProp(domain.ModelArgsProp); v != "" {
		base.TakesModel = v
	}
	_, err := exec.LookPath(base.Binary)
	base.Installed = err == nil
	return base
}

// SupportedHarnesses returns the four required CLI AI agents plus interactive shell.
func SupportedHarnesses() []HarnessSpec {
	ids := []string{"claude", "codex", "antigravity", "omp", "shell"}
	out := make([]HarnessSpec, len(ids))
	for i, id := range ids {
		out[i] = BuiltinHarness(id)
	}
	return out
}

// ModelArgs are the arguments that start this program with a model. "default" is its own choice.
func (h HarnessSpec) ModelArgs(model string) ([]string, error) {
	takes := h.TakesModel
	if takes == "" {
		takes = BuiltinHarness(h.ID).TakesModel // a client of an older version does not send it
	}
	args, err := domain.ModelArguments(takes, model)
	if err != nil {
		return nil, fmt.Errorf("Bright does not know how %s takes a model, so it cannot be started with %s. Its record says it in “%s”: %w", h.Title, model, domain.ModelArgsProp, err)
	}
	return args, nil
}

// start is the command of a new pane, with the model that it asks for: that takes the place of
// one in the arguments of the program. A pane that asks for none shows the one of the harness.
func (h HarnessSpec) start(opts *SpawnOptions) (bin string, args []string, err error) {
	asked := opts.Model
	if opts.Model == "" {
		opts.Model = h.Model
	}
	bin, args = h.BuildCommand(opts.Command, opts.InitialPrompt)
	if strings.TrimSpace(opts.Command) != "" {
		return bin, args, nil // the command runs instead of the program
	}
	model, err := h.ModelArgs(asked)
	if err != nil || len(model) == 0 {
		return bin, args, err
	}
	own := len(strings.Fields(h.InteractiveArgs))
	return bin, slices.Concat(domain.WithoutModel(args[:own]), model, args[own:]), nil
}

// BuildCommand constructs the argv slice for launching a harness interactively in a PTY.
func (h HarnessSpec) BuildCommand(overrideCmd string, initialPrompt string) (string, []string) {
	if strings.TrimSpace(overrideCmd) != "" {
		return "sh", []string{"-c", overrideCmd}
	}
	var args []string
	if strings.TrimSpace(h.InteractiveArgs) != "" {
		args = append(args, strings.Fields(h.InteractiveArgs)...)
	}
	prompt := strings.TrimSpace(initialPrompt)
	if prompt != "" && h.ID != "shell" {
		switch h.ID {
		case "antigravity":
			// agy uses -i / --prompt-interactive to run an initial prompt and keep the session open.
			args = append(args, "-i", prompt)
		default:
			// claude, codex, and omp accept the initial prompt as a positional argument.
			args = append(args, prompt)
		}
	}
	return h.Binary, args
}
