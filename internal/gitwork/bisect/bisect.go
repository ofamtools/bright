// Package bisect locates a breaking branch among candidates in O(log N) probes,
// checking the full merged set first so flakes finish in O(1) and on-top commits in 2 probes.
package bisect

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Outcome reports whether one trial passed, failed, or exceeded its time limit.
type Outcome int

const (
	Passed Outcome = iota
	Failed
	TooLong
)

// Probe runs the command on the subset of branch indices in with and returns its outcome.
type Probe func(what string, with []int) (Outcome, error)

// Find locates a breaking branch (or topName / baseName) using inverted O(1) checks followed by
// O(log N) binary search and pair-interaction narrowing.
func Find(baseName string, names []string, topName string, run Probe) (blamed string, onTop, baseFailed, undecided bool, err error) {
	n := len(names)
	all := make([]int, n)
	for i := range n {
		all[i] = i
	}
	if topName != "" {
		got, err := run(fmt.Sprintf("with all of them and %q", topName), append(slices.Clone(all), n))
		if err != nil || got == Passed {
			return "", false, false, false, err
		}
		if got == TooLong {
			return "", false, false, true, nil
		}
	}
	if n > 0 {
		got, err := run(label(baseName, names, all), all)
		if err != nil {
			return "", false, false, false, err
		}
		if got == Passed {
			return "", topName != "", false, false, nil
		}
		if got == TooLong {
			return "", false, false, true, nil
		}
	}
	got, err := run("only "+baseName, nil)
	switch {
	case err != nil:
		return "", false, false, false, err
	case got == TooLong:
		return "", false, false, true, nil
	case got == Failed:
		return "", false, true, false, nil
	case n == 0:
		return "", topName != "", false, false, nil
	case n == 1:
		return names[0], false, false, false, nil
	}
	return searchHalf(baseName, names, all, run)
}

func searchHalf(baseName string, names []string, set []int, run Probe) (string, bool, bool, bool, error) {
	mid := len(set) / 2
	left, right := set[:mid], set[mid:]
	lg, err := run(label(baseName, names, left), left)
	if err != nil {
		return "", false, false, false, err
	}
	if lg == Failed {
		if len(left) == 1 {
			return names[left[0]], false, false, false, nil
		}
		return searchHalf(baseName, names, left, run)
	}
	rg, err := run(label(baseName, names, right), right)
	if err != nil {
		return "", false, false, false, err
	}
	if rg == Failed {
		if len(right) == 1 {
			return names[right[0]], false, false, false, nil
		}
		return searchHalf(baseName, names, right, run)
	}
	if lg == TooLong || rg == TooLong {
		return "", false, false, true, nil
	}
	// Both halves pass alone while their union fails: narrow an interacting branch (later first).
	for _, pair := range [][2][]int{{left, right}, {right, left}} {
		culprit, timedOut, err := narrow(baseName, names, pair[0], pair[1], run)
		if err != nil || timedOut {
			return "", false, false, timedOut, err
		}
		name := names[culprit]
		without := slices.DeleteFunc(slices.Clone(set), func(i int) bool { return i == culprit })
		what := label(baseName, names, without)
		if len(set) == len(names) {
			what = "without " + name
		}
		got, err := run(what, without)
		if err != nil {
			return "", false, false, false, err
		}
		if got == Passed {
			return name, false, false, false, nil
		}
		if got == TooLong {
			return "", false, false, true, nil
		}
	}
	return "", false, false, false, errors.New("each branch passes alone, all of them together fail, and leaving out one does not help")
}

func narrow(baseName string, names []string, fixed, cand []int, run Probe) (int, bool, error) {
	cur := slices.Clone(fixed)
	for len(cand) > 1 {
		m := len(cand) / 2
		probe := slices.Concat(cur, cand[:m])
		slices.Sort(probe)
		got, err := run(label(baseName, names, probe), probe)
		if err != nil {
			return 0, false, err
		}
		if got == TooLong {
			return 0, true, nil
		}
		if got == Failed {
			cand = cand[:m]
		} else {
			cur, cand = probe, cand[m:]
		}
	}
	return cand[0], false, nil
}

func label(baseName string, names []string, with []int) string {
	switch len(with) {
	case 0:
		return "only " + baseName
	case 1:
		return "with " + names[with[0]]
	case len(names):
		return "with all of them"
	}
	picked := make([]string, len(with))
	for i, idx := range with {
		picked[i] = names[idx]
	}
	if len(picked) > 5 {
		return "with " + strings.Join(picked[:5], ", ") + fmt.Sprintf(" and %d more", len(picked)-5)
	}
	return "with " + strings.Join(picked, ", ")
}
