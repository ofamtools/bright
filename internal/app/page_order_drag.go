package app

import (
	"io"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

const (
	mouseFollowSeq   = "\x1b[?1002h"
	mouseUnfollowSeq = "\x1b[?1002l\x1b[?1000h"
)

// followMouse asks the terminal where the pointer is, but only while a row is held.
// When SGR 1003h hover tracking is already active, motion is already streamed so we leave it intact.
func (a *App) followMouse(w io.Writer) {
	if a.mouse.isHoverEnabled() {
		a.mouse.setFollowed(false)
		return
	}
	switch want := a.mouse.isEnabled() && a.sideTabs.Dragging(); {
	case want == a.mouse.isFollowed():
	case want:
		_, _ = io.WriteString(w, mouseFollowSeq)
		a.mouse.setFollowed(true)
	default:
		_, _ = io.WriteString(w, mouseUnfollowSeq)
		a.mouse.setFollowed(false)
	}
}

// rowOfZone is the row of the list that a zone belongs to, or empty.
func rowOfZone(z render.HitZone) string {
	if z.Scope == "shell" && z.Kind == "tab" {
		if id, ok := strings.CutPrefix(z.ID, "custom:"); ok {
			return "page:" + id
		}
		return z.ID
	}
	if isSideZone(z) && strings.HasPrefix(z.ID, groupTarget) {
		return z.ID
	}
	return ""
}

// grabSideRow takes the row under the pointer, to move it or to open it.
func (a *App) grabSideRow(hits []render.HitZone, y int) bool {
	if a.ui.hasOverlay() || !a.ui.ownPageOrder() || !a.ui.sideTabsOn() || len(hits) == 0 || rowOfZone(hits[0]) == "" || !slices.ContainsFunc(hits, isSideZone) {
		return false
	}
	a.saveMove()
	a.sideTabs.Grab(hits[0], y)
	return true
}

// pullSideRow moves the row that is held to the line under the pointer.
func (a *App) pullSideRow(x, y int) {
	held, ok := a.sideTabs.Pull(y)
	hits := a.screen.HitsAt(x, y)
	if !ok || len(hits) == 0 {
		return
	}
	row, found := a.sideRowOf(rowOfZone(held))
	over, there := a.sideRowOf(rowOfZone(hits[0]))
	name, to := orderedName(row), orderedName(over)
	if !found || !there || name == "" || to == "" || name == to {
		return
	}
	view, listed := a.pageOrderView(), a.listedPages()
	order := view.Order()
	order.Fill(order.Lay(listed))
	l := order.Lay(listed)
	from := l.Place(name)
	if from > l.Place(to) {
		if group := order.GroupHolding(to); row.head && group != "" && group != domain.PagesMain {
			to = domain.HeadName(group)
		}
		to = order.Before(to)
	}
	if moved, err := order.Move(name, to); err != nil || len(moved) == 0 {
		return
	}
	a.moves.move(name, order.Text(), from, time.Time{})
	a.ui.setStatus(a.whereItIs(name)+". esc puts it back", false)
}

// dropSideRow is the button that goes up: a row that was moved stays there, any other opens.
func (a *App) dropSideRow() {
	if !a.sideTabs.Dragging() {
		return
	}
	z, pulled := a.sideTabs.LetGo()
	switch {
	case pulled:
		a.saveMove()
	case isSideZone(z):
		a.clickSideTab(z)
	default:
		a.cancelSideTabs()
		a.clickTopBarTab(z)
	}
}

// putSideRowBack is esc while a row is held.
func (a *App) putSideRowBack() bool {
	if !a.sideTabs.Dragging() {
		return false
	}
	a.sideTabs.LetGo()
	a.moves.drop()
	a.ui.setStatus("Nothing was moved", false)
	return true
}
