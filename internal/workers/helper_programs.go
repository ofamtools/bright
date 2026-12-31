package workers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// HelperPrograms are the agent programs as Mabuchii's own helpers use them: one question, one
// answer, no window. The records of the programs say how, and a setting says in which order.
type HelperPrograms struct {
	list    domain.OffLimits
	records []domain.Record
	order   []string
}

// ReadHelperPrograms loads the configured helper programs, off-limits rules, and preference order.
func ReadHelperPrograms(ctx context.Context, st *store.Store) (HelperPrograms, error) {
	list, err := st.OffLimits(ctx)
	if err != nil {
		return HelperPrograms{}, err
	}
	records, err := st.List(ctx, domain.Query{Kind: "harness"})
	if err != nil {
		return HelperPrograms{}, err
	}
	order := st.SettingString(ctx, domain.HelperOrderSetting, "")
	if order == "" {
		usual, _ := store.Default(domain.Ref{Kind: "setting", ID: domain.HelperOrderSetting})
		order = domain.FormatValue(usual.Value)
	}
	return HelperPrograms{list: list, records: records, order: domain.Strings(order)}, nil
}

// record is the record of a program by its ID or, for a name such as agy, its file.
func (p HelperPrograms) record(name string) (domain.Record, bool) {
	for _, same := range []func(domain.Record) bool{
		func(r domain.Record) bool { return strings.EqualFold(r.ID, name) },
		func(r domain.Record) bool { return strings.EqualFold(r.StringProp("binary"), name) },
	} {
		if at := slices.IndexFunc(p.records, same); at >= 0 {
			return p.records[at], true
		}
	}
	return domain.Record{}, false
}

func (p HelperPrograms) title(name string) string {
	rec, _ := p.record(name)
	return cmp.Or(rec.Title(), name)
}

// AnyProgram is true for a setting that leaves the choice to the order.
func AnyProgram(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name == "" || name == domain.AnyProgram
}

// Allowed is the request as it may be made. For auto it takes the first program that is
// installed, can do it and is not off limits; one that has the asked model comes before the
// others. Another program than the one that was asked for it never takes.
func (r AgentSummaryRequest) Allowed(ctx context.Context, st *store.Store) (AgentSummaryRequest, error) {
	programs, err := ReadHelperPrograms(ctx, st)
	if err != nil {
		return r, err
	}
	return r.By(programs)
}

// By resolves the request against the provided helper program table.
func (r AgentSummaryRequest) By(programs HelperPrograms) (AgentSummaryRequest, error) {
	if !AnyProgram(r.Harness) {
		r = r.with(programs, strings.ToLower(strings.TrimSpace(r.Harness)))
		return r, programs.check(r.start())
	}
	var first *domain.OffLimitsError
	var others []string
	missing := r
	for _, name := range programs.inOrder(r.Model) {
		try := r.with(programs, name)
		if !try.canAnswer() {
			continue
		}
		if _, err := exec.LookPath(try.Binary); err != nil {
			if AnyProgram(missing.Harness) {
				missing = try
			}
			continue
		}
		var blocked *domain.OffLimitsError
		if errors.As(programs.check(try.start()), &blocked) {
			if first == nil {
				first = blocked
			} else {
				others = append(others, programs.title(name))
			}
			continue
		}
		return try, nil
	}
	if first != nil {
		return r, first.AlsoBlocked(others)
	}
	return missing, programs.check(missing.start()) // its start says that it is not installed
}

func (p HelperPrograms) check(start domain.ProgramStart) error { return p.list.Check(start) }

func (p HelperPrograms) fit(program, model string) domain.ModelFit {
	return p.list.FitOf(program, model)
}

// inOrder are the programs in the order of the setting, first those that have the model.
func (p HelperPrograms) inOrder(model string) []string {
	order := slices.Clone(p.order)
	slices.SortStableFunc(order, func(a, b string) int {
		return cmp.Compare(p.hasModel(b, model), p.hasModel(a, model))
	})
	return order
}

// hasModel is 1 for a program that surely has a model that somebody named.
func (p HelperPrograms) hasModel(program, model string) int {
	if p.fit(program, model) == domain.ModelFits {
		return 1
	}
	return 0
}

// with is the request for one program, as its record says that it is asked. A model of another
// brand is not given to it. One that only answers takes the small model of its record then, and
// when no model is named.
func (r AgentSummaryRequest) with(programs HelperPrograms, name string) AgentSummaryRequest {
	rec, _ := programs.record(name)
	r.Harness, r.Binary = name, cmp.Or(strings.TrimSpace(r.Binary), rec.StringProp("binary"), name)
	r.answerArgs, r.modelArgs = rec.StringProp(domain.AnswerArgsProp), rec.StringProp(domain.ModelArgsProp)
	if r.Scope == domain.SummaryScopeTurn && r.WriteMode == domain.SummaryWriteJSON && r.answerArgs != "" {
		r.System, r.Cwd = turnSummarySystem, os.TempDir() // it reads what an agent wrote and needs no tools
	}
	if programs.fit(rec.ID, r.Model) == domain.ModelOfAnother {
		r.Model = ""
	}
	if r.System != "" {
		r.Model = cmp.Or(strings.TrimSpace(r.Model), rec.StringProp(domain.HelperModelProp))
	}
	return r
}

// canAnswer is false for a program that cannot run without its tools, when the question needs
// that.
func (r AgentSummaryRequest) canAnswer() bool { return r.System == "" || r.answerArgs != "" }

func (r AgentSummaryRequest) start() domain.ProgramStart {
	return domain.ProgramStart{Harness: r.Harness, Binary: r.Binary, Model: r.Model}
}

// command is what is run for the request.
func (r AgentSummaryRequest) command() (bin string, args []string, err error) {
	if r.System == "" {
		bin, args = domain.BuildHeadlessSummaryCommand(r.Harness, r.Binary, r.Model, r.WriteMode, r.Prompt)
		return bin, args, nil
	}
	args, err = domain.BuildHeadlessJudgeCommand(r.answerArgs, r.modelArgs, r.Model, r.System, r.Prompt)
	if err != nil {
		return "", nil, fmt.Errorf("%s was not asked: %w", r.Harness, err)
	}
	return cmp.Or(r.Binary, r.Harness), args, nil
}

// output is what the program said, in the one form that all readers know.
func (r AgentSummaryRequest) output(text string) string {
	if r.System == "" {
		return text
	}
	return domain.PlainAnswer(text)
}

// DescribeProgram says which program and model a kind of call would ask now, or why none, and
// which settings choose them.
func DescribeProgram(ctx context.Context, st *store.Store, k *domain.AIKindState, cfg SummaryConfig, judgeReq AgentSummaryRequest) (settings []string) {
	req := AgentSummaryRequest{Harness: cfg.Harness, Model: cfg.Model, WriteMode: domain.SummaryWriteJSON}
	settings = []string{"summary.harness", "summary.model"}
	switch k.Kind {
	case domain.AITurnSummary:
		req.Scope = domain.SummaryScopeTurn
	case domain.AISummary:
		req.WriteMode = cfg.WriteMode
	case domain.AITopics:
		req, settings = TopicRequest(ctx, st, ""), []string{domain.TopicsHarnessSetting, domain.TopicsModelSetting}
	case domain.AIAgentTasks:
		req = agentTaskRequest(ctx, st, "")
		if setting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksAutoExtractSetting}); err == nil {
			k.On, k.Note = setting.BoolProp("value"), setting.StringProp("description")
		}
		settings = []string{
			domain.AgentTasksAutoExtractSetting, domain.AgentTasksCallsPerHourSetting,
			domain.AgentTasksIntervalSecSetting, domain.AgentTasksBatchMaxTurnsSetting,
			domain.AgentTasksHarnessSetting, domain.AgentTasksModelSetting,
			domain.TopicsHarnessSetting, domain.TopicsModelSetting, "summary.timeout_sec",
		}
	case domain.AIMessageCheck:
		req, settings = judgeReq, []string{domain.CheckerHarnessSetting, domain.CheckerModelSetting}
	}
	settings = append(settings, domain.HelperOrderSetting)
	if !k.On {
		return settings
	}
	programs, err := ReadHelperPrograms(ctx, st)
	if err != nil {
		return settings
	}
	req, err = req.By(programs)
	if err != nil {
		k.Blocked = err.Error()
		return settings
	}
	k.Asks = programs.title(req.Harness)
	if domain.NamesModel(req.Model) {
		k.Asks += " with " + req.Model
	}
	if k.Kind == domain.AITurnSummary || k.Kind == domain.AISummary {
		k.Note += blockedPrompts(ctx, st, programs, k.Kind)
	}
	return settings
}

// blockedPrompts names the summary prompts whose own program is off limits. What they are for
// waits, although the others go on.
func blockedPrompts(ctx context.Context, st *store.Store, programs HelperPrograms, kind string) string {
	var names []string
	for _, rec := range ListKind(ctx, st, "prompt") {
		saved := domain.ExtractSummaryPrompt(rec)
		if saved.Harness == "" || (domain.NormalizeSummaryScope(rec.StringProp("scope")) == domain.SummaryScopeTurn) != (kind == domain.AITurnSummary) {
			continue
		}
		req := AgentSummaryRequest{Harness: saved.Harness, Model: saved.Model, WriteMode: domain.SummaryWriteJSON}
		if _, err := req.By(programs); err != nil {
			names = append(names, "“"+rec.Title()+"”")
		}
	}
	if len(names) == 0 {
		return ""
	}
	return ", but not with the prompt " + strings.Join(names, " or ") + ": its program is off limits"
}
