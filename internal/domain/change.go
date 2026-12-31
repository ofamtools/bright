package domain

import (
	"strconv"
	"strings"
)

// A change is one line of a release, shown on the What's new page.
const (
	ChangeNew    = "new"
	ChangeSeen   = "seen"
	ChangeWorks  = "works"
	ChangeBroken = "broken"
)

// Settings of the What's new page.
const (
	WhatsNewPageSetting     = "ui.whatsnew_page"      // in the page picker and the pins
	WhatsNewOwnPageSetting  = "ui.whatsnew_own_page"  // off: a tab of Work, as before
	WhatsNewCountSetting    = "ui.whatsnew_count"     // count of new entries in the top bar
	WhatsNewStripSetting    = "ui.whatsnew_strip"     // steps stay on screen after "take me there"
	WhatsNewHereSetting     = "ui.whatsnew_here"      // where the version of this window is in the list
	WhatsNewIncomingSetting = "ui.whatsnew_incoming"  // a look of its own for what the next update brings
	WhatsNewReleaseSetting  = "ui.whatsnew_release"   // a page for each release
	WhatsNewVersionsSetting = "whatsnew.new_versions" // how many of the last versions start as new
)

// ChangeStates are the states in the order people move through them.
func ChangeStates() []string { return []string{ChangeNew, ChangeSeen, ChangeWorks, ChangeBroken} }

// ChangeID names the record of line i (from 0) of a version.
func ChangeID(version string, i int) string { return version + "-" + strconv.Itoa(i+1) }

// ChangePlace returns the 1-based line number encoded at the end of a ChangeID, or 0 if absent.
func ChangePlace(id string) int {
	i := strings.LastIndexByte(id, '-')
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(id[i+1:])
	return n
}

// ChangeStep is one key to press and what happens then. Without a key it is done by hand.
type ChangeStep struct {
	Key  string
	Does string
}

const changeStepSep = " => "

// ChangeSteps reads the steps property: one step per line, "key => what happens".
func ChangeSteps(text string) []ChangeStep {
	var out []ChangeStep
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if key, does, ok := strings.Cut(line, changeStepSep); ok {
			out = append(out, ChangeStep{Key: strings.TrimSpace(key), Does: strings.TrimSpace(does)})
		} else {
			out = append(out, ChangeStep{Does: line})
		}
	}
	return out
}

// ChangeStepsText writes steps as the steps property holds them.
func ChangeStepsText(steps []ChangeStep) string {
	lines := make([]string, 0, len(steps))
	for _, s := range steps {
		if s.Key == "" {
			lines = append(lines, s.Does)
		} else {
			lines = append(lines, s.Key+changeStepSep+s.Does)
		}
	}
	return strings.Join(lines, "\n")
}

// Keys are the key rows that tick the step: one row per way to do it, each a sequence.
// "j or k" is two ways of one key, "g 4" one way of two keys.
func (s ChangeStep) Keys() [][]string {
	var out [][]string
	for _, way := range strings.Split(s.Key, " or ") {
		if seq := strings.Fields(way); len(seq) > 0 {
			out = append(out, seq)
		}
	}
	return out
}
