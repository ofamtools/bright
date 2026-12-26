package pipeline

import "bright/internal/domain"

// AgainAfterRestart starts the runs again that the last daemon left and whose pipeline wants it.
// The daemon calls it once, when it can answer.
func (e *Engine) AgainAfterRestart() {} // not built yet: a run stays left behind

// runsNotBuilt refuses the fields of a pipeline that nothing obeys yet, instead of running without them.
func runsNotBuilt(pipe domain.Record) error {
	f := domain.ReadPipelineFields(pipe)
	if f.Runs != domain.RunsAny {
		return domain.NotBuilt("runs = " + f.Runs)
	}
	if f.AfterRestart != domain.RestartLeave {
		return domain.NotBuilt("afterRestart = " + f.AfterRestart)
	}
	return nil
}
