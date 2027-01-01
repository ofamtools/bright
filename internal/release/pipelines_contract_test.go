package release

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

type releasePipelineFile struct {
	Pipelines []releasePipelineSpec `json:"pipelines"`
	Queues    []releaseQueueSpec    `json:"queues"`
}

type releasePipelineSpec struct {
	ID    string                `json:"id"`
	Needs []string              `json:"needs"`
	Steps []releaseStepSpecJSON `json:"steps"`
}

type releaseStepSpecJSON struct {
	ID           string                          `json:"id"`
	Name         string                          `json:"name"`
	StepKind     string                          `json:"stepKind"`
	Command      string                          `json:"command"`
	Prompt       string                          `json:"prompt"`
	Action       string                          `json:"action"`
	Args         map[string]any                  `json:"args"`
	CleanEnv     bool                            `json:"cleanEnv"`
	LoopBackTo   string                          `json:"loopBackTo"`
	NotBy        []string                        `json:"notBy"`
	OnlyWhenSent bool                            `json:"onlyWhenSent"`
	Answers      map[string]releaseAnswerWayJSON `json:"answers"`
}

type releaseAnswerWayJSON struct {
	Go   string   `json:"go"`
	To   string   `json:"to"`
	Then string   `json:"then"`
	Skip []string `json:"skip"`
}

type releaseQueueSpec struct {
	ID              string         `json:"id"`
	ReadyPipelineID string         `json:"readyPipelineId"`
	RunPipelineID   string         `json:"runPipelineId"`
	MaxReady        int            `json:"maxReady"`
	MaxBatch        int            `json:"maxBatch"`
	MaxRetries      int            `json:"maxRetries"`
	ClashLimit      int            `json:"clashLimit"`
	Page            map[string]any `json:"page"`
}

var (
	contractPlaceholderRe = regexp.MustCompile(`\{\{([A-Za-z_][A-Za-z0-9_.-]*)\}\}`)
	contractScriptRefRe   = regexp.MustCompile(`(?:scripts/release/|\}\}"/)([A-Za-z0-9_.-]+\.sh)\b`)
)

func TestReleasePipelinesContract(t *testing.T) {
	releaseDir := filepath.Join("..", "..", "scripts", "release")
	pipelinesPath := filepath.Join(releaseDir, "pipelines.json")

	raw, err := os.ReadFile(pipelinesPath)
	if err != nil {
		t.Fatalf("read %s: %v", pipelinesPath, err)
	}

	// 1. Must parse via store.ParsePipelineFile and expand every step via pipeline.ExpandStep
	// (same contract as `pipeline read_file --sync`).
	parsedFile, err := store.ParsePipelineFile(raw)
	if err != nil {
		t.Fatalf("store.ParsePipelineFile(%s): %v", pipelinesPath, err)
	}
	for _, step := range pipeline.StepSpecs(store.StepsInFile(parsedFile)) {
		b, err := json.Marshal(step)
		if err != nil {
			t.Fatalf("marshal step %q: %v", step.ID, err)
		}
		vals := map[string]any{}
		for _, m := range contractPlaceholderRe.FindAllSubmatch(b, -1) {
			vals[string(m[1])] = "x"
		}
		if _, err := pipeline.ExpandStep(step, pipeline.Scope{Values: vals}); err != nil {
			t.Errorf("ExpandStep(%q): %v", step.ID, err)
		}
	}

	var spec releasePipelineFile
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("unmarshal %s: %v", pipelinesPath, err)
	}

	byID := make(map[string]releasePipelineSpec, len(spec.Pipelines))
	for _, p := range spec.Pipelines {
		if _, dup := byID[p.ID]; dup {
			t.Errorf("duplicate pipeline id %q", p.ID)
		}
		byID[p.ID] = p
	}

	// 2. Single 6-step serial release pipeline + standalone update helper must exist.
	relPipe, ok := byID["release-what-is-ready"]
	if !ok {
		t.Fatalf("missing required pipeline %q", "release-what-is-ready")
	}
	if got := len(relPipe.Steps); got != 6 {
		t.Errorf("release-what-is-ready steps = %d, want 6 (single serial pipeline)", got)
	}
	if _, ok := byID["update-what-runs"]; !ok {
		t.Fatalf("missing required pipeline %q", "update-what-runs")
	}
	if got := len(byID["update-what-runs"].Steps); got > 2 {
		t.Errorf("update-what-runs steps = %d, want <= 2", got)
	}

	var queue releaseQueueSpec
	foundQueue := false
	for _, q := range spec.Queues {
		if q.ID == "mabuchii-goes-out" {
			queue = q
			foundQueue = true
			break
		}
	}
	if !foundQueue {
		t.Fatalf("missing required queue %q", "mabuchii-goes-out")
	}
	if queue.ReadyPipelineID != "" || queue.RunPipelineID != "release-what-is-ready" {
		t.Errorf("queue mabuchii-goes-out pipelines = (%q, %q), want (\"\", \"release-what-is-ready\") for single serial pipeline",
			queue.ReadyPipelineID, queue.RunPipelineID)
	}
	if queue.MaxReady != 1 || queue.MaxBatch != 1 || queue.MaxRetries != 1 || queue.ClashLimit != 1 {
		t.Errorf("queue mabuchii-goes-out serial limits = (maxReady=%d, maxBatch=%d, maxRetries=%d, clashLimit=%d), want (1, 1, 1, 1)",
			queue.MaxReady, queue.MaxBatch, queue.MaxRetries, queue.ClashLimit)
	}

	knownQueueInputs := map[string]map[string]bool{}

	// 3. Validate step references, placeholder reachability, and script files across all pipelines.
	for _, p := range spec.Pipelines {
		stepIdx := make(map[string]int, len(p.Steps))
		for i, s := range p.Steps {
			if s.ID == "" {
				t.Errorf("pipeline %q step %d has empty id", p.ID, i)
			}
			if _, dup := stepIdx[s.ID]; dup {
				t.Errorf("pipeline %q has duplicate step id %q", p.ID, s.ID)
			}
			stepIdx[s.ID] = i
		}

		allowedInputs := map[string]bool{}
		for _, need := range p.Needs {
			allowedInputs[need] = true
		}
		for k := range knownQueueInputs[p.ID] {
			allowedInputs[k] = true
		}

		for i, s := range p.Steps {
			// Check loopBackTo.
			if s.LoopBackTo != "" {
				if _, ok := stepIdx[s.LoopBackTo]; !ok {
					t.Errorf("pipeline %q step %q loopBackTo unknown step %q", p.ID, s.ID, s.LoopBackTo)
				}
			}
			// Check notBy.
			for _, nb := range s.NotBy {
				if _, ok := stepIdx[nb]; !ok {
					t.Errorf("pipeline %q step %q notBy unknown step %q", p.ID, s.ID, nb)
				}
			}
			// Check answers to/then/skip and forward-order invariants.
			for ansName, way := range s.Answers {
				if strings.EqualFold(s.StepKind, "shell") && ansName != "passed" && ansName != "failed" {
					t.Errorf("pipeline %q shell step %q answer %q is invalid (shell steps can only say passed or failed)", p.ID, s.ID, ansName)
				}
				if way.To != "" {
					target, ok := stepIdx[way.To]
					if !ok {
						t.Errorf("pipeline %q step %q answer %q to unknown step %q", p.ID, s.ID, ansName, way.To)
					} else if way.Go == domain.AnswerOn && target <= i {
						t.Errorf("pipeline %q step %q answer %q go=on to %q (idx %d <= %d)", p.ID, s.ID, ansName, way.To, target, i)
					}
				}
				if way.Then != "" && way.Then != domain.AnswerEnd {
					if _, ok := stepIdx[way.Then]; !ok {
						t.Errorf("pipeline %q step %q answer %q then unknown step %q", p.ID, s.ID, ansName, way.Then)
					}
				}
				for _, sk := range way.Skip {
					if _, ok := stepIdx[sk]; !ok {
						t.Errorf("pipeline %q step %q answer %q skip unknown step %q", p.ID, s.ID, ansName, sk)
					}
				}
			}

			// Check every {{...}} placeholder in command, prompt, and args.
			stepRaw, err := json.Marshal(map[string]any{
				"command": s.Command,
				"prompt":  s.Prompt,
				"args":    s.Args,
			})
			if err != nil {
				t.Fatalf("marshal step %q fields: %v", s.ID, err)
			}
			for _, m := range contractPlaceholderRe.FindAllSubmatch(stepRaw, -1) {
				token := string(m[1])
				if root, _, dotted := strings.Cut(token, "."); dotted {
					refIdx, ok := stepIdx[root]
					if !ok {
						t.Errorf("pipeline %q step %q references {{%s}} but step %q does not exist", p.ID, s.ID, token, root)
						continue
					}
					if refIdx >= i && !isReachableBefore(p.Steps, stepIdx, refIdx, i) {
						t.Errorf("pipeline %q step %q (idx %d) references {{%s}} from later unreachable step %q (idx %d)",
							p.ID, s.ID, i, token, root, refIdx)
					}
				} else if !allowedInputs[token] && !pipeline.GivenByRun(token) {
					t.Errorf("pipeline %q step %q references undeclared input {{%s}}", p.ID, s.ID, token)
				}
			}

			// Check every referenced scripts/release/*.sh file exists and is executable.
			for _, m := range contractScriptRefRe.FindAllStringSubmatch(s.Command, -1) {
				scriptName := m[1]
				scriptPath := filepath.Join(releaseDir, scriptName)
				info, err := os.Stat(scriptPath)
				if err != nil {
					t.Errorf("pipeline %q step %q references missing script %s: %v", p.ID, s.ID, scriptPath, err)
					continue
				}
				if info.Mode()&0o111 == 0 {
					t.Errorf("pipeline %q step %q script %s is not executable (mode %o)", p.ID, s.ID, scriptPath, info.Mode().Perm())
				}
			}
			if cmdArg, ok := s.Args["command"].(string); ok {
				for _, m := range contractScriptRefRe.FindAllStringSubmatch(cmdArg, -1) {
					scriptName := m[1]
					scriptPath := filepath.Join(releaseDir, scriptName)
					info, err := os.Stat(scriptPath)
					if err != nil {
						t.Errorf("pipeline %q step %q arg command references missing script %s: %v", p.ID, s.ID, scriptPath, err)
						continue
					}
					if info.Mode()&0o111 == 0 {
						t.Errorf("pipeline %q step %q arg script %s is not executable (mode %o)", p.ID, s.ID, scriptPath, info.Mode().Perm())
					}
				}
			}
		}
	}

	// 4. Speedup A & deterministic serial invariants:
	//    - out-test MUST precede out-write-news and out-ship in release-what-is-ready.
	//    - release-what-is-ready MUST contain zero LLM agent steps (deterministic plain-news).
	//    - out-ship MUST keep MABUCHII_* env (cleanEnv=false) for MABUCHII_ARTIFACTS_DIR + MABUCHII_RUN_ID.
	//    - out-install MUST have zero {{...}} placeholders so nothing/clashed/given_back jumps succeed.
	//    - serial-*.sh scripts MUST NOT pipe multi-line jq output through `tail -n 1 | jq`.
	relIdx := func(id string) int {
		return slices.IndexFunc(relPipe.Steps, func(s releaseStepSpecJSON) bool { return s.ID == id })
	}
	testIdx := relIdx("out-test")
	writeNewsIdx := relIdx("out-write-news")
	shipIdx := relIdx("out-ship")
	installIdx := relIdx("out-install")
	if testIdx < 0 || writeNewsIdx < 0 || shipIdx < 0 || installIdx < 0 {
		t.Fatalf("release-what-is-ready missing expected steps: out-test=%d out-write-news=%d out-ship=%d out-install=%d",
			testIdx, writeNewsIdx, shipIdx, installIdx)
	}
	if !(testIdx < writeNewsIdx && writeNewsIdx < shipIdx) {
		t.Errorf("Speedup A violated: out-test (idx %d) must precede out-write-news (idx %d) and out-ship (idx %d)",
			testIdx, writeNewsIdx, shipIdx)
	}
	for _, s := range relPipe.Steps {
		if s.StepKind == "agent" {
			t.Errorf("release-what-is-ready step %q must be deterministic (not agent)", s.ID)
		}
	}
	if relPipe.Steps[shipIdx].CleanEnv {
		t.Errorf("out-ship must not set cleanEnv=true (needs MABUCHII_ARTIFACTS_DIR and MABUCHII_RUN_ID)")
	}
	if m := contractPlaceholderRe.FindString(relPipe.Steps[installIdx].Command); m != "" {
		t.Errorf("out-install must not reference placeholder %s (breaks nothing/clashed/given_back jumps)", m)
	}
	for _, name := range []string{"serial-prep.sh", "serial-test.sh", "serial-ship.sh", "serial-install.sh"} {
		body, err := os.ReadFile(filepath.Join(releaseDir, name))
		if err != nil {
			t.Errorf("read %s: %v", name, err)
			continue
		}
		if strings.Contains(string(body), "tail -n 1 | jq") {
			t.Errorf("%s pipes multi-line JSON through `tail -n 1 | jq`; use `jq -rs 'last | ...'`", name)
		}
	}

	// 5. Queue page templates must reference valid step IDs in release-what-is-ready.
	pageRaw, _ := json.Marshal(queue.Page)
	for _, m := range contractPlaceholderRe.FindAllSubmatch(pageRaw, -1) {
		if root, _, dotted := strings.Cut(string(m[1]), "."); dotted {
			if relIdx(root) < 0 {
				t.Errorf("queue mabuchii-goes-out page template references unknown step %q in {{%s}}", root, string(m[1]))
			}
		}
	}
	if results, ok := queue.Page["results"].(map[string]any); ok {
		for stepID := range results {
			if relIdx(stepID) < 0 {
				t.Errorf("queue mabuchii-goes-out page.results references unknown step %q", stepID)
			}
		}
	}
}

// isReachableBefore checks whether refIdx can run before targetIdx via an explicit jump/loop edge.
func isReachableBefore(steps []releaseStepSpecJSON, idx map[string]int, refIdx, targetIdx int) bool {
	// Walk forward edges from refIdx to see if targetIdx is reachable.
	visited := map[int]bool{}
	queue := []int{refIdx}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		s := steps[cur]
		var nexts []int
		if s.LoopBackTo != "" {
			if t, ok := idx[s.LoopBackTo]; ok {
				nexts = append(nexts, t)
			}
		}
		for _, way := range s.Answers {
			if way.To != "" {
				if t, ok := idx[way.To]; ok {
					nexts = append(nexts, t)
				}
			}
			if way.Then != "" && way.Then != domain.AnswerEnd {
				if t, ok := idx[way.Then]; ok {
					nexts = append(nexts, t)
				}
			}
		}
		for _, n := range nexts {
			if n == targetIdx {
				return true
			}
			if !visited[n] {
				queue = append(queue, n)
			}
		}
	}
	return false
}
