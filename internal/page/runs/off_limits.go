package runs

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// offLimits is why the step that a run is at may not start on this machine, or "".
func (r run) offLimits() string {
	if step := r.step(); r.st == stuck && step.Status == "needs_input" && domain.SaysOffLimits(step.Output) {
		return strings.TrimRight(oneLine(step.Output), ".")
	}
	return ""
}

func (r run) mayNotStart() bool { return r.offLimits() != "" }
