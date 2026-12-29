// Package panels is the list of the Hyperskills set: related lists with fixed
// panel roles and a detail panel that follows the focused one.
package panels

import (
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/sample"
)

// check is one CI check of a pull request.
type check struct {
	name, state string
	secs        int
	optional    bool
	log         []string
}

func checksOf(pr sample.PR) []check {
	cs := []check{
		{name: "gofmt", state: "passed", secs: 4, log: []string{"gofmt -l .", "no files listed"}},
		{name: "vet", state: "passed", secs: 22, log: []string{"go vet ./...", "ok"}},
		{name: "test", state: "passed", secs: 148, log: []string{"go test ./...", "ok  bright/internal/daemon 12.4s", "ok  bright/internal/mux 8.1s"}},
		{name: "archtest", state: "passed", secs: 41, log: []string{"go test ./internal/archtest", "ok  bright/internal/archtest 3.9s"}},
		{name: "lint", state: "passed", secs: 31, optional: true, log: []string{"staticcheck ./...", "no findings"}},
	}
	fail := func(i int, lines ...string) { cs[i].state, cs[i].log = "failed", lines }
	switch {
	case pr.Checks == "failing" && pr.Num%2 == 0:
		fail(4, "staticcheck ./...", "mux/handshake.go:88: SA4006 value never used", "1 finding")
	case pr.Checks == "failing":
		fail(3, "go test ./internal/archtest", "form.go:212 cross-receiver access to list.cursor", "FAIL bright/internal/archtest 4.2s")
	case pr.Checks == "running":
		cs[2].state, cs[2].secs, cs[2].log = "running", 0, []string{"go test ./...", "ok  bright/internal/store 6.0s", "still running"}
		cs[3].state, cs[3].secs, cs[3].log = "queued", 0, []string{"waits for test"}
	}
	return cs
}

// sorts are the orders of the pull request list. The selection stays on the
// same pull request when the order changes.
var sorts = []struct {
	name string
	less func(a, b sample.PR) int
}{
	{"number", func(a, b sample.PR) int { return b.Num - a.Num }},
	{"newest", func(a, b sample.PR) int { return a.Mins - b.Mins }},
	{"largest", func(a, b sample.PR) int { return (b.Add + b.Del) - (a.Add + a.Del) }},
}

func ordered(prs []sample.PR, order int, filter string) []sample.PR {
	var out []sample.PR
	needle := strings.ToLower(strings.TrimSpace(filter))
	for _, pr := range prs {
		hay := strings.ToLower("#" + strconv.Itoa(pr.Num) + " " + pr.Title + " " + pr.Branch + " " + pr.State)
		if strings.Contains(hay, needle) {
			out = append(out, pr)
		}
	}
	slices.SortStableFunc(out, sorts[order].less)
	return out
}

// tally counts the checks by how they ended.
func tally(cs []check) (failed, passed, other int) {
	for _, c := range cs {
		switch c.state {
		case "failed":
			failed++
		case "passed":
			passed++
		default:
			other++
		}
	}
	return
}

// overall is one word for all checks of a pull request.
func overall(cs []check) string {
	failed, _, other := tally(cs)
	switch {
	case failed > 0:
		return "failed"
	case other > 0:
		return "running"
	}
	return "passed"
}
