package result

import (
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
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

// took keeps what an action did. Only the rows that failed stay selected, so that it can run
// on them again; when all worked, the selection stays for the next action.
func (c *choice) took(out page.Outcome) {
	c.last = out
	if bad := c.failed(); bad == 0 || bad == len(out.Did) {
		return
	}
	for _, did := range out.Did {
		if did.Err == nil {
			delete(c.picked, did.Ref)
		}
	}
}

func (c choice) failed() int {
	n := 0
	for _, did := range c.last.Did {
		if did.Err != nil {
			n++
		}
	}
	return n
}

func (c choice) ran() bool { return len(c.last.Did) > 0 }

// verdict says how the last action went.
func (c choice) verdict() string {
	total, bad := len(c.last.Did), c.failed()
	switch {
	case bad == 0 && total == 1:
		return c.last.Title + ": done"
	case bad == 0:
		return fmt.Sprintf("%s: all %d worked", c.last.Title, total)
	case total == 1:
		return c.last.Title + ": did not work"
	case bad == total:
		return fmt.Sprintf("%s: none of the %d worked", c.last.Title, total)
	}
	return fmt.Sprintf("%s: %d of %d worked, %d did not", c.last.Title, total-bad, total, bad)
}

// resultOf is what the last action did to one row, in a few words.
func (c choice) resultOf(ref domain.Ref) (text string, ok bool) {
	i := slices.IndexFunc(c.last.Did, func(d page.Did) bool { return d.Ref == ref })
	switch {
	case i < 0:
		return "", true
	case c.last.Did[i].Err != nil:
		return "✗ " + c.last.Did[i].Err.Error(), false
	}
	return "✓ done", true
}
