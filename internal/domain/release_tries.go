package domain

// TryStep is what the tries of a release are counted from: a step as the pipeline has it. Its ID and
// name belong to the owner, so only what it does and where it sends the work say what it is for.
type TryStep struct {
	ID      string                `json:"id"`
	Action  string                `json:"action"`
	Answers map[string]StepAnswer `json:"answers"`
}

// TryStepsOf are the steps that a run began with.
func TryStepsOf(run Record) []TryStep {
	var steps []TryStep
	readProp(run, "steps", &steps)
	return steps
}

// TriesInRun is how many tries of a release one run made, and the step that began each of them. Such a
// step merges the branches, or it is the test after which the breaking branch is looked for. To take
// from the queue counts only where nothing is merged: a take that finds nothing is no try.
func TriesInRun(steps []TryStep, attempts func(stepID string) int) (tries int, stepID string) {
	finds, merges := map[string]bool{}, false
	for _, s := range steps {
		finds[s.ID] = s.Action == "branch.find_breaking"
		merges = merges || s.Action == "branch.merge_set"
	}
	tries = 1
	for _, s := range steps {
		begins := s.Action == "branch.merge_set" || s.Action == "queue.take" && !merges || finds[s.Answers["failed"].To]
		if n := attempts(s.ID); begins && (n > tries || stepID == "") {
			tries, stepID = max(tries, n), s.ID
		}
	}
	return tries, stepID
}

// TryTally counts the tries of a release from its parts and runs. The same parts and runs give the same
// number, however often it is counted.
type TryTally struct {
	seen   map[string]map[int]bool // the first run of each chain, and the tries that its parts name
	chains []string
}

// Add notes a part of a try, or with try 0 only its run. Without a run the chain is empty.
func (t *TryTally) Add(chain string, try int) {
	if t.seen == nil {
		t.seen = map[string]map[int]bool{}
	}
	if t.seen[chain] == nil {
		t.seen[chain] = map[int]bool{}
		if chain != "" {
			t.chains = append(t.chains, chain)
		}
	}
	if try > 0 {
		t.seen[chain][try] = true
	}
}

// Total is the least number of tries that there were. made is how many the runs of a chain made.
func (t *TryTally) Total(made func(chain string) int) int {
	total, loose := 0, 0
	for try := range t.seen[""] {
		if !t.inChain(try) {
			loose++
		}
	}
	for _, chain := range t.chains {
		n := max(1, made(chain), len(t.seen[chain]))
		total += n
		if len(t.seen[chain]) == 0 { // the parts that name no run can be of this one
			loose -= n
		}
	}
	return total + max(0, loose)
}

func (t *TryTally) inChain(try int) bool {
	for _, chain := range t.chains {
		if t.seen[chain][try] {
			return true
		}
	}
	return false
}
