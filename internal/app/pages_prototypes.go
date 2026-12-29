package app

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
)

const pagePrototypes pageID = "prototypes"

// prototypesWorkFirstSetting puts the Work pages tab first and opens the page on it.
const prototypesWorkFirstSetting = "ui.prototypes_work_pages_first"

// prototypeLive reports whether the component on stage has the keyboard.
func (a *App) prototypeLive() bool {
	return a.ui.onPage(pagePrototypes) && !a.ui.hasOverlay() && a.prototypes.isLive()
}

func (a *App) prototypeFullStage() bool {
	return a.ui.onPage(pagePrototypes) && a.prototypes.isFull()
}

func (a *App) prototypeTarget(body int) motionTarget {
	return motionTarget{
		get:  a.prototypes.position,
		set:  a.prototypes.pick,
		size: len(a.prototypes.rows()),
		rows: max(1, body-6),
		cols: 1,
	}
}

func (a *App) moveGroup(step int) {
	if a.ui.onPage(pagePrototypes) && !a.ui.hasOverlay() {
		a.prototypes.stepModel(step)
	}
}

// handlePrototypeKey gives every key to the component except "live" mode bindings.
func (a *App) handlePrototypeKey(k keymap.Key) {
	for _, b := range a.keymap.ActiveBindings(a.currentFacts()) {
		if b.Mode == "live" && b.Key == k.Name {
			a.executeBoundAction(b.Action, b.Args)
			return
		}
	}
	// A pasted newline is text, not a submit.
	if a.ui.isPasting() && (k.Name == "enter" || k.Name == "ctrl+j") {
		k = keymap.Key{Name: "space", Rune: ' ', Raw: []byte{' '}}
	}
	a.prototypes.handle(k)
	if !a.prototypes.isLive() {
		a.ui.setStatus("Browsing prototypes", false)
	}
}

// tickPrototypes advances the component on stage. Other pages cost nothing.
func (a *App) tickPrototypes(now time.Time) bool {
	return a.ui.onPage(pagePrototypes) && a.prototypes.tick(now)
}

func (a *App) handlePrototypeAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	p := a.prototypes
	if actionID == "ui.prototype.show" {
		if err := p.show(domain.FormatValue(args["model"]), domain.FormatValue(args["skill"]), domain.FormatValue(args["component"])); err != nil {
			return dispatch.Result{}, true, err
		}
		a.ui.standOn(pagePrototypes)
		return dispatch.Result{Message: "Prototypes -> " + p.label()}, true, nil
	}
	if !a.ui.onPage(pagePrototypes) {
		return dispatch.Result{}, true, fmt.Errorf("open the Prototypes page first (%s)", a.wayToPage(pagePrototypes))
	}
	message := ""
	switch actionID {
	case "ui.prototype.live":
		on := domain.FormatValue(args["live"]) != "false"
		if err := p.setLive(on); err != nil {
			return dispatch.Result{}, true, err
		}
		message = "Browsing prototypes"
		if on {
			a.resetPrefixes()
			if a.ui.tasksModalOpen() {
				a.closeTasksModal()
			}
			message = "Keys go to the prototype"
		}
	case "ui.prototype.reset":
		if err := p.reset(); err != nil {
			return dispatch.Result{}, true, err
		}
		message = "Prototype reset"
	case "ui.prototype.full":
		p.toggleFull()
		message = fmt.Sprintf("Full stage=%v", p.isFull())
	}
	return dispatch.Result{Message: message}, true, nil
}

// prototypesLeadTab is the tab that goes first on the Prototypes page: the Work pages,
// unless ui.prototypes_work_pages_first is off.
func (u *uiState) prototypesLeadTab() string {
	if u.settingBool(prototypesWorkFirstSetting, true) {
		return "work"
	}
	return ""
}

func (a *App) drawPrototypesPage(r render.Rect, pal render.Palette) {
	rich := a.ui.settingBool("ui.prototypes_rich_theme", true)
	a.prototypes.setLead(a.ui.prototypesLeadTab())
	a.prototypes.draw(a.screen, r, pal, a.prototypeLive(), !a.ui.tasksModalOpen(), rich)
}

// topTabLabel drops the names of inactive tabs when all names do not fit.
func (u *uiState) topTabLabel(num, label string, active bool, sw int) string {
	need := 10 + 28
	for _, p := range u.standardMainPages() {
		need += len(p.label) + 6
	}
	if num == "" {
		if !active && sw < need {
			return "·"
		}
		return label
	}
	if !active && sw < need {
		return num
	}
	return "[" + num + "] " + label
}
