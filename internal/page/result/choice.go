package result

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// choice is the selected rows, and what the last action did to its rows.
type choice struct {
	picked map[domain.Ref]bool
	last   page.Outcome
}

func newChoice() choice { return choice{picked: map[domain.Ref]bool{}} }

func (c choice) has(ref domain.Ref) bool { return c.picked[ref] }
func (c choice) size() int               { return len(c.picked) }
func (c choice) clear()                  { clear(c.picked) }
func (c choice) add(ref domain.Ref)      { c.picked[ref] = true }

func (c choice) toggle(ref domain.Ref) {
	if c.picked[ref] {
		delete(c.picked, ref)
	} else {
		c.picked[ref] = true
	}
}

// took keeps what an action did, or how far it is. At the end only the rows that it did not
// work on stay selected, so that it can run on them again; when all worked, the selection
// stays for the next action.
func (c *choice) took(out page.Outcome) {
	if c.last.Running && len(out.Did) == 1 {
		return // an action on one row meanwhile, which has its message in the status line
	}
	c.last = out
	if good := out.Worked(); out.Running || good == 0 || good == len(out.Did) {
		return
	}
	for _, did := range out.Did {
		if did.Worked() {
			delete(c.picked, did.Ref)
		}
	}
}

func (c choice) failed() int     { return c.last.Failed() }
func (c choice) ran() bool       { return len(c.last.Did) > 0 }
func (c choice) running() bool   { return c.last.Running }
func (c choice) stopping() bool  { return c.last.Stopping }
func (c choice) verdict() string { return c.last.Verdict() }

// resultOf is what the last action did to one row.
func (c choice) resultOf(ref domain.Ref) (page.Did, bool) {
	i := slices.IndexFunc(c.last.Did, func(d page.Did) bool { return d.Ref == ref })
	if i < 0 {
		return page.Did{}, false
	}
	return c.last.Did[i], true
}
