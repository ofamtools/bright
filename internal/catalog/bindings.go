package catalog

import (
	"cmp"
	"fmt"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/defs"
)

// DefaultBinding describes a binding shared by the catalog, resolver and store.
type DefaultBinding struct {
	ID       string         `json:"id"`
	Key      string         `json:"key"`
	Mode     string         `json:"mode"`
	Action   string         `json:"action"`
	Label    string         `json:"label"`
	When     string         `json:"when,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Priority int            `json:"priority,omitempty"`
}

// RegisterBinding adds or replaces a binding by its stable record ID.
func (c *Catalog) RegisterBinding(b DefaultBinding) error {
	if b.ID == "" || b.Key == "" || b.Action == "" {
		return fmt.Errorf("binding id, key and action are required")
	}
	b.Args = maps.Clone(b.Args)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, old := range c.bindings {
		if b.ID == old.ID {
			c.bindings[i] = b
			return nil
		}
	}
	c.bindings = append(c.bindings, b)
	return nil
}

// DefaultBindings returns an independent snapshot of the registered defaults.
func (c *Catalog) DefaultBindings() []DefaultBinding {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]DefaultBinding, len(c.bindings))
	for i, b := range c.bindings {
		b.Args = maps.Clone(b.Args)
		out[i] = b
	}
	return out
}

// Binding is the default key of an action, as the binding that is saved for it.
func (s ActionSpec) Binding() (DefaultBinding, bool) {
	if strings.TrimSpace(s.DefaultKey) == "" {
		return DefaultBinding{}, false
	}
	b := DefaultBinding{ID: "spec." + s.ID, Key: s.DefaultKey, Mode: cmp.Or(s.Mode, "normal"), Action: s.ID, Label: cmp.Or(s.ShortLabel, s.Title), When: s.When, Priority: 10}
	if strings.HasPrefix(b.Mode, "minor.page.") {
		b.Priority = 50
	} else if strings.HasPrefix(b.Mode, "minor.") {
		b.Priority = 60
	}
	return b, true
}

// Props are the properties of the saved binding. Without args it takes away those that were there.
func (b DefaultBinding) Props() map[string]any {
	props := map[string]any{
		"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When, "label": b.Label,
		"args": nil, "priority": b.Priority, "enabled": true, "builtin": true,
	}
	if len(b.Args) > 0 {
		props["args"] = maps.Clone(b.Args)
	}
	return props
}

// DefaultBinding is the binding with this record ID as it comes with the catalog.
func (c *Catalog) DefaultBinding(id string) (DefaultBinding, bool) {
	if c == nil {
		return DefaultBinding{}, false
	}
	for _, b := range c.DefaultBindings() {
		if b.ID == id {
			return b, true
		}
	}
	spec, ok := c.Get(strings.TrimPrefix(id, "spec."))
	if !ok || !strings.HasPrefix(id, "spec.") {
		return DefaultBinding{}, false
	}
	return spec.Binding()
}

// BuiltinBindings decodes the default binding records shared with SQLite.
func BuiltinBindings() []DefaultBinding {
	rows, probs := defs.DecodeStrict[[]DefaultBinding]("bindings.go", []byte(bindingJSON))
	if len(probs) > 0 {
		panic(probs[0].Message)
	}
	return rows
}

const bindingJSON = `[
  {"id":"bind.global.open.enter","key":"enter","mode":"normal","action":"record.open","label":"open","when":"hasFocused && !dotFocused","priority":5},
  {"id":"bind.dot.open.enter","key":"enter","mode":"normal","action":"dot.open","label":"open dot","when":"dotFocused","priority":80},
  {"id":"bind.motion.normal.down","key":"j","mode":"normal","action":"ui.motion","label":"down","args":{"unit":"row","delta":1},"priority":5},
  {"id":"bind.motion.normal.down_arrow","key":"down","mode":"normal","action":"ui.motion","label":"down","args":{"unit":"row","delta":1},"priority":5},
  {"id":"bind.motion.normal.up","key":"k","mode":"normal","action":"ui.motion","label":"up","args":{"unit":"row","delta":-1},"priority":5},
  {"id":"bind.motion.normal.up_arrow","key":"up","mode":"normal","action":"ui.motion","label":"up","args":{"unit":"row","delta":-1},"priority":5},
  {"id":"bind.motion.normal.first","key":"g g","mode":"normal","action":"ui.motion","label":"top","args":{"unit":"first","delta":1},"priority":5},
  {"id":"bind.motion.normal.last","key":"G","mode":"normal","action":"ui.motion","label":"bottom","args":{"unit":"last","delta":1},"priority":5},
  {"id":"bind.motion.normal.half_down","key":"ctrl+d","mode":"normal","action":"ui.motion","label":"half down","args":{"unit":"half","delta":1},"priority":5},
  {"id":"bind.motion.normal.pgdn","key":"pgdn","mode":"normal","action":"ui.motion","label":"half down","args":{"unit":"half","delta":1},"priority":5},
  {"id":"bind.motion.normal.half_up","key":"ctrl+u","mode":"normal","action":"ui.motion","label":"half up","args":{"unit":"half","delta":-1},"priority":5},
  {"id":"bind.motion.normal.pgup","key":"pgup","mode":"normal","action":"ui.motion","label":"half up","args":{"unit":"half","delta":-1},"priority":5},
  {"id":"bind.motion.normal.screen_down","key":"ctrl+f","mode":"normal","action":"ui.motion","label":"page down","args":{"unit":"screen","delta":1},"priority":5},
  {"id":"bind.motion.normal.screen_up","key":"ctrl+b","mode":"normal","action":"ui.motion","label":"page up","args":{"unit":"screen","delta":-1},"priority":5},
  {"id":"bind.motion.normal.start","key":"0","mode":"normal","action":"ui.motion","label":"start","args":{"unit":"start","delta":1},"priority":5},
  {"id":"bind.motion.normal.start_caret","key":"^","mode":"normal","action":"ui.motion","label":"start","args":{"unit":"start","delta":1,"firstNonBlank":true},"priority":5},
  {"id":"bind.motion.normal.end","key":"$","mode":"normal","action":"ui.motion","label":"end","args":{"unit":"end","delta":1},"priority":5},
  {"id":"bind.motion.normal.left","key":"h","mode":"normal","action":"ui.motion","label":"left","args":{"unit":"column","delta":-1},"priority":5},
  {"id":"bind.motion.normal.left_arrow","key":"left","mode":"normal","action":"ui.motion","label":"left","args":{"unit":"column","delta":-1},"priority":5},
  {"id":"bind.motion.normal.right","key":"l","mode":"normal","action":"ui.motion","label":"right","args":{"unit":"column","delta":1},"priority":5},
  {"id":"bind.motion.normal.right_arrow","key":"right","mode":"normal","action":"ui.motion","label":"right","args":{"unit":"column","delta":1},"priority":5},
  {"id":"bind.motion.normal.vtop","key":"H","mode":"normal","action":"ui.motion","label":"view top","args":{"unit":"viewport_top","delta":1},"priority":5},
  {"id":"bind.motion.normal.vmid","key":"M","mode":"normal","action":"ui.motion","label":"view mid","args":{"unit":"viewport_mid","delta":1},"priority":5},
  {"id":"bind.motion.normal.vbot","key":"L","mode":"normal","action":"ui.motion","label":"view bottom","args":{"unit":"viewport_bottom","delta":1},"priority":5},
  {"id":"bind.motion.normal.root_prev","key":"{","mode":"normal","action":"ui.motion","label":"prev root","args":{"unit":"root","delta":-1},"priority":5},
  {"id":"bind.motion.normal.root_next","key":"}","mode":"normal","action":"ui.motion","label":"next root","args":{"unit":"root","delta":1},"priority":5},
  {"id":"bind.motion.normal.rl_next","key":"ctrl+n","mode":"normal","action":"ui.motion","label":"next (readline)","args":{"unit":"row","delta":1,"wrap":true},"priority":5},
  {"id":"bind.motion.normal.rl_prev","key":"ctrl+p","mode":"normal","action":"ui.motion","label":"prev (readline)","args":{"unit":"row","delta":-1,"wrap":true},"priority":5},
  {"id":"bind.motion.picker.left","key":"h","mode":"picker","action":"ui.motion","label":"left","args":{"unit":"column","delta":-1},"priority":10},
  {"id":"bind.motion.picker.left_arrow","key":"left","mode":"picker","action":"ui.motion","label":"left","args":{"unit":"column","delta":-1},"priority":10},
  {"id":"bind.motion.picker.right","key":"l","mode":"picker","action":"ui.motion","label":"right","args":{"unit":"column","delta":1},"priority":10},
  {"id":"bind.motion.picker.right_arrow","key":"right","mode":"picker","action":"ui.motion","label":"right","args":{"unit":"column","delta":1},"priority":10},
  {"id":"bind.motion.picker.down","key":"j","mode":"picker","action":"ui.motion","label":"down","args":{"unit":"row","delta":1},"priority":10},
  {"id":"bind.motion.picker.down_arrow","key":"down","mode":"picker","action":"ui.motion","label":"down","args":{"unit":"row","delta":1},"priority":10},
  {"id":"bind.motion.picker.up","key":"k","mode":"picker","action":"ui.motion","label":"up","args":{"unit":"row","delta":-1},"priority":10},
  {"id":"bind.motion.picker.up_arrow","key":"up","mode":"picker","action":"ui.motion","label":"up","args":{"unit":"row","delta":-1},"priority":10},
  {"id":"bind.motion.picker.first","key":"g g","mode":"picker","action":"ui.motion","label":"top","args":{"unit":"first","delta":1},"priority":10},
  {"id":"bind.motion.picker.last","key":"G","mode":"picker","action":"ui.motion","label":"bottom","args":{"unit":"last","delta":1},"priority":10},
  {"id":"bind.motion.picker.half_down","key":"ctrl+d","mode":"picker","action":"ui.motion","label":"half down","args":{"unit":"half","delta":1},"priority":10},
  {"id":"bind.motion.picker.pgdn","key":"pgdn","mode":"picker","action":"ui.motion","label":"half down","args":{"unit":"half","delta":1},"priority":10},
  {"id":"bind.motion.picker.half_up","key":"ctrl+u","mode":"picker","action":"ui.motion","label":"half up","args":{"unit":"half","delta":-1},"priority":10},
  {"id":"bind.motion.picker.pgup","key":"pgup","mode":"picker","action":"ui.motion","label":"half up","args":{"unit":"half","delta":-1},"priority":10},
  {"id":"bind.motion.picker.screen_down","key":"ctrl+f","mode":"picker","action":"ui.motion","label":"page down","args":{"unit":"screen","delta":1},"priority":10},
  {"id":"bind.motion.picker.screen_up","key":"ctrl+b","mode":"picker","action":"ui.motion","label":"page up","args":{"unit":"screen","delta":-1},"priority":10},
  {"id":"bind.motion.picker.start","key":"0","mode":"picker","action":"ui.motion","label":"start","args":{"unit":"start","delta":1},"priority":10},
  {"id":"bind.motion.picker.start_caret","key":"^","mode":"picker","action":"ui.motion","label":"start","args":{"unit":"start","delta":1,"firstNonBlank":true},"priority":10},
  {"id":"bind.motion.picker.end","key":"$","mode":"picker","action":"ui.motion","label":"end","args":{"unit":"end","delta":1},"priority":10},
  {"id":"bind.motion.picker.vtop","key":"H","mode":"picker","action":"ui.motion","label":"view top","args":{"unit":"viewport_top","delta":1},"priority":10},
  {"id":"bind.motion.picker.vmid","key":"M","mode":"picker","action":"ui.motion","label":"view mid","args":{"unit":"viewport_mid","delta":1},"priority":10},
  {"id":"bind.motion.picker.vbot","key":"L","mode":"picker","action":"ui.motion","label":"view bottom","args":{"unit":"viewport_bottom","delta":1},"priority":10},
  {"id":"bind.motion.picker.root_prev","key":"{","mode":"picker","action":"ui.motion","label":"prev root","args":{"unit":"root","delta":-1},"priority":10},
  {"id":"bind.motion.picker.root_next","key":"}","mode":"picker","action":"ui.motion","label":"next root","args":{"unit":"root","delta":1},"priority":10},
  {"id":"bind.motion.picker.rl_next","key":"ctrl+n","mode":"picker","action":"ui.motion","label":"next (readline)","args":{"unit":"row","delta":1,"wrap":true},"priority":10},
  {"id":"bind.motion.picker.rl_prev","key":"ctrl+p","mode":"picker","action":"ui.motion","label":"prev (readline)","args":{"unit":"row","delta":-1,"wrap":true},"priority":10},
  {"id":"bind.rl.start","key":"ctrl+a","mode":"insert","action":"ui.readline","label":"line start","args":{"operation":"start"},"priority":10},
  {"id":"bind.rl.home","key":"home","mode":"insert","action":"ui.readline","label":"line start","args":{"operation":"start"},"priority":10},
  {"id":"bind.rl.end","key":"ctrl+e","mode":"insert","action":"ui.readline","label":"line end","args":{"operation":"end"},"priority":10},
  {"id":"bind.rl.end_key","key":"end","mode":"insert","action":"ui.readline","label":"line end","args":{"operation":"end"},"priority":10},
  {"id":"bind.rl.left","key":"ctrl+b","mode":"insert","action":"ui.readline","label":"char left","args":{"operation":"left"},"priority":10},
  {"id":"bind.rl.left_arrow","key":"left","mode":"insert","action":"ui.readline","label":"char left","args":{"operation":"left"},"priority":10},
  {"id":"bind.rl.right","key":"ctrl+f","mode":"insert","action":"ui.readline","label":"char right","args":{"operation":"right"},"priority":10},
  {"id":"bind.rl.right_arrow","key":"right","mode":"insert","action":"ui.readline","label":"char right","args":{"operation":"right"},"priority":10},
  {"id":"bind.rl.word_left","key":"alt+b","mode":"insert","action":"ui.readline","label":"word left","args":{"operation":"word-left"},"priority":10},
  {"id":"bind.rl.word_left_alt","key":"alt+left","mode":"insert","action":"ui.readline","label":"word left","args":{"operation":"word-left"},"priority":10},
  {"id":"bind.rl.word_left_ctrl","key":"ctrl+left","mode":"insert","action":"ui.readline","label":"word left","args":{"operation":"word-left"},"priority":10},
  {"id":"bind.rl.word_right","key":"alt+f","mode":"insert","action":"ui.readline","label":"word right","args":{"operation":"word-right"},"priority":10},
  {"id":"bind.rl.word_right_alt","key":"alt+right","mode":"insert","action":"ui.readline","label":"word right","args":{"operation":"word-right"},"priority":10},
  {"id":"bind.rl.word_right_ctrl","key":"ctrl+right","mode":"insert","action":"ui.readline","label":"word right","args":{"operation":"word-right"},"priority":10},
  {"id":"bind.rl.backspace","key":"backspace","mode":"insert","action":"ui.readline","label":"backspace","args":{"operation":"backspace"},"priority":10},
  {"id":"bind.rl.backspace_ctrl","key":"ctrl+h","mode":"insert","action":"ui.readline","label":"backspace","args":{"operation":"backspace"},"priority":10},
  {"id":"bind.rl.delete","key":"delete","mode":"insert","action":"ui.readline","label":"delete","args":{"operation":"delete"},"priority":10},
  {"id":"bind.rl.delete_ctrl","key":"ctrl+d","mode":"insert","action":"ui.readline","label":"delete","args":{"operation":"delete"},"priority":10},
  {"id":"bind.rl.kill_word","key":"ctrl+w","mode":"insert","action":"ui.readline","label":"kill word","args":{"operation":"kill-word"},"priority":10},
  {"id":"bind.rl.kill_word_alt","key":"alt+backspace","mode":"insert","action":"ui.readline","label":"kill word","args":{"operation":"kill-word"},"priority":10},
  {"id":"bind.rl.kill_word_ctrl","key":"ctrl+backspace","mode":"insert","action":"ui.readline","label":"kill word","args":{"operation":"kill-word"},"priority":10},
  {"id":"bind.rl.kill_next","key":"alt+d","mode":"insert","action":"ui.readline","label":"kill next","args":{"operation":"kill-next"},"priority":10},
  {"id":"bind.rl.kill_next_ctrl","key":"ctrl+delete","mode":"insert","action":"ui.readline","label":"kill next","args":{"operation":"kill-next"},"priority":10},
  {"id":"bind.rl.kill_next_alt","key":"alt+delete","mode":"insert","action":"ui.readline","label":"kill next","args":{"operation":"kill-next"},"priority":10},
  {"id":"bind.rl.kill_start","key":"ctrl+u","mode":"insert","action":"ui.readline","label":"kill start","args":{"operation":"kill-start"},"priority":10},
  {"id":"bind.rl.kill_end","key":"ctrl+k","mode":"insert","action":"ui.readline","label":"kill end","args":{"operation":"kill-end"},"priority":10},
  {"id":"bind.rl.yank","key":"ctrl+y","mode":"insert","action":"ui.readline","label":"yank","args":{"operation":"yank"},"priority":10},
  {"id":"bind.rl.transpose","key":"ctrl+t","mode":"insert","action":"ui.readline","label":"transpose","args":{"operation":"transpose"},"priority":10},
  {"id":"bind.rl.undo","key":"ctrl+_","mode":"insert","action":"ui.readline","label":"undo","args":{"operation":"undo"},"priority":10},
  {"id":"bind.rl.prev","key":"ctrl+p","mode":"insert","action":"ui.readline","label":"previous","args":{"operation":"previous"},"priority":10},
  {"id":"bind.rl.prev_arrow","key":"up","mode":"insert","action":"ui.readline","label":"previous","args":{"operation":"previous"},"priority":10},
  {"id":"bind.rl.next","key":"ctrl+n","mode":"insert","action":"ui.readline","label":"next","args":{"operation":"next"},"priority":10},
  {"id":"bind.rl.next_arrow","key":"down","mode":"insert","action":"ui.readline","label":"next","args":{"operation":"next"},"priority":10},
  {"id":"bind.rl.newline_alt","key":"alt+enter","mode":"insert","action":"ui.readline","label":"newline","args":{"operation":"newline"},"priority":10},
  {"id":"bind.rl.newline_shift","key":"shift+enter","mode":"insert","action":"ui.readline","label":"newline","args":{"operation":"newline"},"priority":10},
  {"id":"bind.rl.newline_ctrl_j","key":"ctrl+j","mode":"insert","action":"ui.readline","label":"newline","args":{"operation":"newline"},"priority":10},
  {"id":"bind.page.g1","key":"g 1","mode":"normal","action":"ui.page.place","label":"page 1","args":{"place":"1"},"priority":10},
  {"id":"bind.page.alt1","key":"alt+1","mode":"normal","action":"ui.page.place","label":"page 1","args":{"place":"1"},"priority":10},
  {"id":"bind.page.g2","key":"g 2","mode":"normal","action":"ui.page.place","label":"page 2","args":{"place":"2"},"priority":10},
  {"id":"bind.page.alt2","key":"alt+2","mode":"normal","action":"ui.page.place","label":"page 2","args":{"place":"2"},"priority":10},
  {"id":"bind.page.g3","key":"g 3","mode":"normal","action":"ui.page.place","label":"page 3","args":{"place":"3"},"priority":10},
  {"id":"bind.page.alt3","key":"alt+3","mode":"normal","action":"ui.page.place","label":"page 3","args":{"place":"3"},"priority":10},
  {"id":"bind.page.g4","key":"g 4","mode":"normal","action":"ui.page.place","label":"page 4","args":{"place":"4"},"priority":10},
  {"id":"bind.page.alt4","key":"alt+4","mode":"normal","action":"ui.page.place","label":"page 4","args":{"place":"4"},"priority":10},
  {"id":"bind.page.g5","key":"g 5","mode":"normal","action":"ui.page.place","label":"page 5","args":{"place":"5"},"priority":10},
  {"id":"bind.page.alt5","key":"alt+5","mode":"normal","action":"ui.page.place","label":"page 5","args":{"place":"5"},"priority":10},
  {"id":"bind.page.g6","key":"g 6","mode":"normal","action":"ui.page.place","label":"page 6","args":{"place":"6"},"priority":10},
  {"id":"bind.page.alt6","key":"alt+6","mode":"normal","action":"ui.page.place","label":"page 6","args":{"place":"6"},"priority":10},
  {"id":"bind.page.g7","key":"g 7","mode":"normal","action":"ui.page.place","label":"page 7","args":{"place":"7"},"priority":10},
  {"id":"bind.page.alt7","key":"alt+7","mode":"normal","action":"ui.page.place","label":"page 7","args":{"place":"7"},"priority":10},
  {"id":"bind.page.g8","key":"g 8","mode":"normal","action":"ui.page.place","label":"page 8","args":{"place":"8"},"priority":10},
  {"id":"bind.page.alt8","key":"alt+8","mode":"normal","action":"ui.page.place","label":"page 8","args":{"place":"8"},"priority":10},
  {"id":"bind.page.gq","key":"g q","mode":"normal","action":"ui.page.goto","label":"decisions","args":{"page":"questions"},"priority":10},
  {"id":"bind.page.gQ","key":"g Q","mode":"normal","action":"ui.page.goto","label":"my questions","args":{"page":"my_questions"},"priority":10},
  {"id":"bind.page.g9","key":"g 9","mode":"normal","action":"ui.page.place","label":"page 9","args":{"place":"9"},"priority":10},
  {"id":"bind.page.alt9","key":"alt+9","mode":"normal","action":"ui.page.place","label":"page 9","args":{"place":"9"},"priority":10},
  {"id":"bind.page.gm","key":"g m","mode":"normal","action":"ui.page.goto","label":"prototypes","args":{"page":"prototypes"},"priority":10},
  {"id":"bind.page.checklists","key":"g O","mode":"normal","action":"ui.page.goto","label":"checklists","args":{"page":"checklists"},"priority":10},
  {"id":"bind.nav.jump_unread","key":"g ]","mode":"normal","action":"ui.nav.jump_unread","label":"next unread"},
  {"id":"bind.tabs.hide","key":"d","mode":"minor.side_tabs","action":"ui.tabs.hide","label":"hide","when":"tabsRow==page"},
  {"id":"bind.tabs.move_down","key":"J","mode":"minor.side_tabs","action":"ui.tabs.move","label":"move down","when":"tabsAt!=top && ownOrder","args":{"delta":1}},
  {"id":"bind.tabs.move_up","key":"K","mode":"minor.side_tabs","action":"ui.tabs.move","label":"move up","when":"tabsAt!=top && ownOrder","args":{"delta":-1}},
  {"id":"bind.tabs.move_right","key":"L","mode":"minor.side_tabs","action":"ui.tabs.move","label":"move right","when":"tabsAt==top && ownOrder","args":{"delta":1}},
  {"id":"bind.tabs.move_left","key":"H","mode":"minor.side_tabs","action":"ui.tabs.move","label":"move left","when":"tabsAt==top && ownOrder","args":{"delta":-1}},
  {"id":"bind.page.topics","key":"g I","mode":"normal","action":"ui.page.topics","label":"topics","priority":10},
  {"id":"bind.prototype.model_prev","key":"H","mode":"minor.page.prototypes","action":"ui.motion","label":"prev model","when":"page==prototypes && !hasFocus","args":{"unit":"group","delta":-1},"priority":50},
  {"id":"bind.prototype.model_next","key":"L","mode":"minor.page.prototypes","action":"ui.motion","label":"next model","when":"page==prototypes && !hasFocus","args":{"unit":"group","delta":1},"priority":50},
  {"id":"bind.prototype.leave","key":"ctrl+g","mode":"live","action":"ui.prototype.live","label":"back to browsing","args":{"live":false},"priority":10},
  {"id":"bind.pane.attach_i","key":"i","mode":"minor.pane","action":"pane.attach","label":"attach","when":"focusedKind==pane && !dotFocused","priority":60},
  {"id":"bind.pane.attach_a","key":"a","mode":"minor.pane","action":"pane.attach","label":"attach","when":"focusedKind==pane && !dotFocused","priority":60},
  {"id":"bind.pane.live.zoom","key":"ctrl+a z","mode":"minor.pane.live","action":"pane.zoom","label":"zoom/unzoom","when":"liveAttach","priority":75},
  {"id":"bind.pane.live.detach","key":"ctrl+a d","mode":"minor.pane.live","action":"pane.detach","label":"detach","when":"liveAttach","priority":75},
  {"id":"bind.pane.live.detach_f14","key":"f14","mode":"minor.pane.live","action":"pane.detach","label":"detach","when":"liveAttach","priority":75},
  {"id":"bind.pane.live.copy_mode","key":"ctrl+a [","mode":"minor.pane.live","action":"pane.copy_mode","label":"copy mode","when":"liveAttach","priority":75},
  {"id":"bind.pane.live.dictate","key":"ctrl+a '","mode":"minor.pane.live","action":"dictation.open","label":"dictate","when":"liveAttach","priority":75},
  {"id":"bind.pane.live.prompt_send","key":"ctrl+a p","mode":"minor.pane.live","action":"prompt.send","label":"send prompt/dictation","when":"liveAttach","priority":75},
  {"id":"bind.cycle.page_next","key":"t t","mode":"normal","action":"ui.page.next","label":"next page","priority":10},
  {"id":"bind.cycle.page_back","key":"t T","mode":"normal","action":"ui.page.prev","label":"previous page","priority":10},
  {"id":"bind.cycle.subtab_next","key":"t s","mode":"normal","action":"ui.subtab.cycle","label":"next subtab","args":{"delta":1},"priority":10},
  {"id":"bind.cycle.subtab_back","key":"t S","mode":"normal","action":"ui.subtab.cycle","label":"previous subtab","args":{"delta":-1},"priority":10},
  {"id":"bind.cycle.view_next","key":"t v","mode":"normal","action":"ui.view.cycle","label":"next view","args":{"delta":1},"priority":10},
  {"id":"bind.cycle.view_back","key":"t V","mode":"normal","action":"ui.view.cycle","label":"previous view","args":{"delta":-1},"priority":10},
  {"id":"bind.cycle.card_next","key":"t f","mode":"normal","action":"ui.card.flip","label":"flip card","priority":10},
  {"id":"bind.cycle.card_back","key":"t F","mode":"normal","action":"ui.card.flip","label":"flip card","priority":10},
  {"id":"bind.feed.empty.pick_task","key":"K","mode":"minor.page.feed","action":"feed.pick_task","label":"pick task","when":"page==feed && !hasFocus","priority":50},
  {"id":"bind.feed.empty.pick_target","key":"t p","mode":"minor.page.feed","action":"feed.pick_target","label":"pick target","when":"page==feed && !hasFocus","priority":50},
  {"id":"bind.feed.empty.pick_profile","key":"m","mode":"minor.page.feed","action":"feed.pick_profile","label":"pick profile","when":"page==feed && !hasFocus","priority":50},
  {"id":"bind.feed.empty.pick_project","key":"t @","mode":"minor.page.feed","action":"feed.pick_project","label":"pick project","when":"page==feed && !hasFocus","priority":50},
  {"id":"bind.feed.empty.pick_cwd","key":"t w","mode":"minor.page.feed","action":"feed.pick_cwd","label":"pick directory","when":"page==feed && !hasFocus","priority":50},
  {"id":"bind.tasks.hub_overview","key":"g h o","mode":"minor.page.tasks","action":"task.hub_cycle_tab","label":"hub overview","when":"page==tasks","args":{"tab":"overview"},"priority":50},
  {"id":"bind.tasks.hub_lanes","key":"g h l","mode":"minor.page.tasks","action":"task.hub_cycle_tab","label":"hub lanes","when":"page==tasks","args":{"tab":"lanes"},"priority":50},
  {"id":"bind.tasks.hub_panes","key":"g h p","mode":"minor.page.tasks","action":"task.hub_cycle_tab","label":"hub panes","when":"page==tasks","args":{"tab":"panes"},"priority":50},
  {"id":"bind.tasks.hub_artifacts","key":"g h a","mode":"minor.page.tasks","action":"task.hub_cycle_tab","label":"hub artifacts","when":"page==tasks","args":{"tab":"artifacts"},"priority":50},
  {"id":"bind.tasks.hub_thread","key":"g h t","mode":"minor.page.tasks","action":"task.hub_cycle_tab","label":"hub thread","when":"page==tasks","args":{"tab":"thread"},"priority":50},
  {"id":"bind.tasks.list_open","key":"l","mode":"minor.page.tasks","action":"task.fold","label":"open task","when":"page==tasks && tasksList==roots && !dotFocused","args":{"state":"expand"},"priority":50},
  {"id":"bind.tasks.list_open_arrow","key":"right","mode":"minor.page.tasks","action":"task.fold","label":"open task","when":"page==tasks && tasksList==roots && !dotFocused","args":{"state":"expand"},"priority":50},
  {"id":"bind.tasks.list_unfold","key":"l","mode":"minor.page.tasks","action":"task.fold","label":"unfold","when":"page==tasks && tasksList==one && !dotFocused","args":{"state":"expand"},"priority":50},
  {"id":"bind.tasks.list_unfold_arrow","key":"right","mode":"minor.page.tasks","action":"task.fold","label":"unfold","when":"page==tasks && tasksList==one && !dotFocused","args":{"state":"expand"},"priority":50},
  {"id":"bind.tasks.list_fold","key":"h","mode":"minor.page.tasks","action":"task.fold","label":"fold","when":"page==tasks && tasksList==one && taskUnfolded==true && !dotFocused","args":{"state":"collapse"},"priority":50},
  {"id":"bind.tasks.list_fold_arrow","key":"left","mode":"minor.page.tasks","action":"task.fold","label":"fold","when":"page==tasks && tasksList==one && taskUnfolded==true && !dotFocused","args":{"state":"collapse"},"priority":50},
  {"id":"bind.tasks.list_back","key":"h","mode":"minor.page.tasks","action":"task.leave_list","label":"all tasks","when":"page==tasks && tasksList==one && taskUnfolded!=true && !dotFocused","priority":50},
  {"id":"bind.tasks.list_back_arrow","key":"left","mode":"minor.page.tasks","action":"task.leave_list","label":"all tasks","when":"page==tasks && tasksList==one && taskUnfolded!=true && !dotFocused","priority":50},
  {"id":"bind.tasks.list_back_now","key":"backspace","mode":"minor.page.tasks","action":"task.leave_list","label":"all tasks","when":"page==tasks && tasksList==one","priority":50},
  {"id":"bind.dashboard.reply","key":"r","mode":"minor.page.dashboard","action":"ui.dashboard.prompt_pane","label":"reply","when":"page==dashboard && rowPane==true && focusedKind!=turn && focusedKind!=pane","priority":50},
  {"id":"bind.dashboard.checklist_open","key":"l","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"open checklist","when":"page==dashboard && dashList==checklists && !dotFocused","args":{"list":"tasks","checklist":"focused"},"priority":50},
  {"id":"bind.dashboard.checklist_open_arrow","key":"right","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"open checklist","when":"page==dashboard && dashList==checklists && !dotFocused","args":{"list":"tasks","checklist":"focused"},"priority":50},
  {"id":"bind.dashboard.checklist_open_space","key":"space","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"open checklist","when":"page==dashboard && dashList==checklists && !dotFocused","args":{"list":"tasks","checklist":"focused"},"priority":50},
  {"id":"bind.dashboard.checklist_back","key":"h","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"all checklists","when":"page==dashboard && dashList==one && !dotFocused","args":{"list":"tasks","checklist":"all"},"priority":50},
  {"id":"bind.dashboard.checklist_back_arrow","key":"left","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"all checklists","when":"page==dashboard && dashList==one && !dotFocused","args":{"list":"tasks","checklist":"all"},"priority":50},
  {"id":"bind.dashboard.checklist_back_now","key":"backspace","mode":"minor.page.dashboard","action":"ui.dashboard.focus_list","label":"all checklists","when":"page==dashboard && dashList==one","args":{"list":"tasks","checklist":"all"},"priority":50},
  {"id":"bind.activity.enable","key":"enter","mode":"minor.page.activity","action":"record.open","label":"turn the page on","when":"page==activity && disabled==true","args":{"kind":"setting","id":"ui.activity_page"},"priority":50},
  {"id":"bind.activity.next","key":"tab","mode":"minor.page.activity","action":"ui.page.command","label":"next category","when":"page==activity","args":{"command":"step_category","step":1},"priority":50},
  {"id":"bind.activity.back","key":"backtab","mode":"minor.page.activity","action":"ui.page.command","label":"previous category","when":"page==activity","args":{"command":"step_category","step":-1},"priority":50},
  {"id":"bind.lanes.fold","key":"space","mode":"minor.page.lanes","action":"ui.page.command","label":"fold","when":"page==lanes && focusedKind==lane || page==lanes && !hasFocus","args":{"command":"toggle_lane"},"priority":50},
  {"id":"bind.lanes.fold_enter","key":"enter","mode":"minor.page.lanes","action":"ui.page.command","label":"fold","when":"page==lanes && laneHasChildren==true && !dotFocused","args":{"command":"toggle_lane"},"priority":50},
  {"id":"bind.schedules.edit","key":"enter","mode":"minor.page.schedules","action":"ui.page.command","label":"edit","when":"page==schedules && focusedKind!=pane && !dotFocused","args":{"command":"edit"},"priority":50},
  {"id":"bind.usage.refresh","key":"r","mode":"minor.page.usage","action":"ui.page.command","label":"refresh","when":"page==usage && focusedKind==provider_usage || page==usage && !hasFocus","args":{"command":"refresh_one"},"priority":50},
  {"id":"bind.usage.refresh_all","key":"R","mode":"minor.page.usage","action":"ui.page.command","label":"refresh all","when":"page==usage && focusedKind==provider_usage || page==usage && !hasFocus","args":{"command":"refresh_all"},"priority":50},
  {"id":"bind.usage.other_side","key":"tab","mode":"minor.page.usage","action":"ui.page.command","label":"cards or details","when":"page==usage","args":{"command":"toggle_pane"},"priority":50},
  {"id":"bind.usage.other_side_back","key":"backtab","mode":"minor.page.usage","action":"ui.page.command","label":"cards or details","when":"page==usage","args":{"command":"toggle_pane"},"priority":50},
  {"id":"bind.usage.status","key":"f","mode":"minor.page.usage","action":"ui.page.command","label":"filter status","when":"page==usage && focusedKind==provider_usage || page==usage && !hasFocus","args":{"command":"cycle_status"},"priority":50},
  {"id":"bind.usage.sort","key":"s","mode":"minor.page.usage","action":"ui.page.command","label":"sort","when":"page==usage && focusedKind==provider_usage || page==usage && !hasFocus","args":{"command":"cycle_sort"},"priority":50},
  {"id":"bind.writes.open","key":"enter","mode":"minor.page.writes","action":"ui.page.command","label":"open","when":"page==writes && !hasFocus","args":{"command":"open"},"priority":50},
  {"id":"bind.writes.retry","key":"r","mode":"minor.page.writes","action":"ui.page.command","label":"try again","when":"page==writes && !hasFocus","args":{"command":"retry"},"priority":50},
  {"id":"bind.writes.drop","key":"x","mode":"minor.page.writes","action":"ui.page.command","label":"drop","when":"page==writes && !hasFocus","args":{"command":"drop"},"priority":50},
  {"id":"bind.writes.show","key":"f","mode":"minor.page.writes","action":"ui.page.command","label":"filter","when":"page==writes && !hasFocus","args":{"command":"show"},"priority":50},
  {"id":"bind.writes.retry_all","key":"R","mode":"minor.page.writes","action":"ui.page.command","label":"try all again","when":"page==writes && !hasFocus","args":{"command":"retry_all"},"priority":50},
  {"id":"bind.noise.next","key":"tab","mode":"minor.page.noise","action":"ui.page.command","label":"next tab","when":"page==noise","args":{"command":"tab","step":1},"priority":50},
  {"id":"bind.noise.back","key":"backtab","mode":"minor.page.noise","action":"ui.page.command","label":"previous tab","when":"page==noise","args":{"command":"tab","step":-1},"priority":50},
  {"id":"bind.noise.open","key":"enter","mode":"minor.page.noise","action":"ui.page.command","label":"open","when":"page==noise && focusedKind==pr && !dotFocused || page==noise && !hasFocus && !dotFocused","args":{"command":"open"},"priority":50},
  {"id":"bind.noise.read","key":"R","mode":"minor.page.noise","action":"ui.page.command","label":"read now","when":"page==noise && focusedKind==pr || page==noise && !hasFocus","args":{"command":"read"},"priority":50},
  {"id":"bind.prompts.open_folder","key":"enter","mode":"minor.page.prompts","action":"ui.page.command","label":"open folder","when":"page==prompts && !hasFocus && !dotFocused","args":{"command":"activate"},"priority":50},
  {"id":"bind.prompts.drill","key":"space","mode":"minor.page.prompts","action":"ui.page.command","label":"open folder","when":"page==prompts && focusedKind==prompt || page==prompts && focusedKind==dictation || page==prompts && !hasFocus","args":{"command":"drill"},"priority":50},
  {"id":"bind.prompts.back","key":"backspace","mode":"minor.page.prompts","action":"ui.page.command","label":"back","when":"page==prompts","args":{"command":"back"},"priority":50},
  {"id":"bind.prompts.create","key":"a","mode":"minor.page.prompts","action":"ui.page.command","label":"new prompt","when":"page==prompts && focusedKind==prompt || page==prompts && focusedKind==dictation || page==prompts && !hasFocus","args":{"command":"create"},"priority":50},
  {"id":"bind.prompts.run","key":"r","mode":"minor.page.prompts","action":"ui.page.command","label":"run","when":"page==prompts && focusedKind==prompt || page==prompts && focusedKind==dictation || page==prompts && !hasFocus","args":{"command":"run"},"priority":50},
  {"id":"bind.prompts.preview_down","key":"J","mode":"minor.page.prompts","action":"ui.page.command","label":"preview down","when":"page==prompts && focusedKind==prompt || page==prompts && focusedKind==dictation || page==prompts && !hasFocus","args":{"command":"preview_down"},"priority":50},
  {"id":"bind.prompts.preview_up","key":"K","mode":"minor.page.prompts","action":"ui.page.command","label":"preview up","when":"page==prompts && focusedKind==prompt || page==prompts && focusedKind==dictation || page==prompts && !hasFocus","args":{"command":"preview_up"},"priority":50},
  {"id":"bind.flat_branches.filter","key":"f","mode":"minor.page.flat_branches","action":"ui.page.command","label":"filter","when":"page==flat_branches && focusedKind==worktree || page==flat_branches && focusedKind==repo || page==flat_branches && !hasFocus","args":{"command":"filter","step":1},"priority":50},
  {"id":"bind.flat_branches.remote","key":"R","mode":"minor.page.flat_branches","action":"ui.page.command","label":"remote only","when":"page==flat_branches && focusedKind==worktree || page==flat_branches && focusedKind==repo || page==flat_branches && !hasFocus","args":{"command":"set_filter","arg":"remote"},"priority":50},
  {"id":"bind.flat_branches.both","key":"B","mode":"minor.page.flat_branches","action":"ui.page.command","label":"local and remote","when":"page==flat_branches && focusedKind==worktree || page==flat_branches && focusedKind==repo || page==flat_branches && !hasFocus","args":{"command":"set_filter","arg":"both"},"priority":50},
  {"id":"bind.flat_branches.next_repo","key":"tab","mode":"minor.page.flat_branches","action":"ui.page.command","label":"next repo","when":"page==flat_branches","args":{"command":"tab","step":1},"priority":50},
  {"id":"bind.flat_branches.previous_repo","key":"backtab","mode":"minor.page.flat_branches","action":"ui.page.command","label":"previous repo","when":"page==flat_branches","args":{"command":"tab","step":-1},"priority":50},
  {"id":"bind.flat_branches.compare","key":"enter","mode":"minor.page.flat_branches","action":"ui.page.command","label":"compare","when":"page==flat_branches && focusedKind==worktree && !dotFocused || page==flat_branches && focusedKind==repo && !dotFocused || page==flat_branches && !hasFocus && !dotFocused","args":{"command":"open"},"priority":50},
  {"id":"bind.agent_tasks.filter","key":"tab","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"next filter","when":"page==agent_tasks","args":{"command":"cycle_filter","step":1},"priority":50},
  {"id":"bind.agent_tasks.filter_back","key":"backtab","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"previous filter","when":"page==agent_tasks","args":{"command":"cycle_filter","step":-1},"priority":50},
  {"id":"bind.agent_tasks.quick_filter","key":"f","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"filter","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"cycle_filter","step":1},"priority":50},
  {"id":"bind.agent_tasks.sort","key":"s","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"sort","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"sort"},"priority":50},
  {"id":"bind.agent_tasks.reply","key":"r","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"reply","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"reply"},"priority":50},
  {"id":"bind.agent_tasks.read","key":"U","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"toggle read","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"read"},"priority":50},
  {"id":"bind.agent_tasks.open_pane","key":"v","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"open pane","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"open_pane"},"priority":50},
  {"id":"bind.agent_tasks.open_turn","key":"o","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"open turn","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"open_turn"},"priority":50},
  {"id":"bind.agent_tasks.scroll_down","key":"J","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"scroll down","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"scroll","step":3},"priority":50},
  {"id":"bind.agent_tasks.scroll_up","key":"K","mode":"minor.page.agent_tasks","action":"ui.page.command","label":"scroll up","when":"page==agent_tasks && focusedKind==agent_task || page==agent_tasks && !hasFocus","args":{"command":"scroll","step":-3},"priority":50},
  {"id":"bind.qa_review.open","key":"enter","mode":"minor.page.qa_review","action":"ui.page.command","label":"open screen","when":"page==qa_review && focusedKind==qa_review && !dotFocused || page==qa_review && !hasFocus && !dotFocused","args":{"command":"open_screen"},"priority":50},
  {"id":"bind.qa_review.open_o","key":"o","mode":"minor.page.qa_review","action":"ui.page.command","label":"open screen","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"open_screen"},"priority":50},
  {"id":"bind.qa_review.approve","key":"a","mode":"minor.page.qa_review","action":"ui.page.command","label":"approve","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"approve"},"priority":50},
  {"id":"bind.qa_review.reject","key":"x","mode":"minor.page.qa_review","action":"ui.page.command","label":"reject","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"reject"},"priority":50},
  {"id":"bind.qa_review.needs_changes","key":"c","mode":"minor.page.qa_review","action":"ui.page.command","label":"needs changes","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"needs_changes"},"priority":50},
  {"id":"bind.qa_review.reset","key":"r","mode":"minor.page.qa_review","action":"ui.page.command","label":"reset","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"reset"},"priority":50},
  {"id":"bind.qa_review.scroll_down","key":"J","mode":"minor.page.qa_review","action":"ui.page.command","label":"scroll down","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"scroll_down"},"priority":50},
  {"id":"bind.qa_review.scroll_up","key":"K","mode":"minor.page.qa_review","action":"ui.page.command","label":"scroll up","when":"page==qa_review && focusedKind==qa_review || page==qa_review && !hasFocus","args":{"command":"scroll_up"},"priority":50},
  {"id":"bind.qa_review.filter","key":"tab","mode":"minor.page.qa_review","action":"ui.page.command","label":"filter","when":"page==qa_review","args":{"command":"cycle_filter"},"priority":50},
  {"id":"bind.worktrees.next_view","key":"tab","mode":"minor.page.worktrees","action":"ui.page.command","label":"next view","when":"page==worktrees","args":{"command":"view","step":1},"priority":50},
  {"id":"bind.worktrees.previous_view","key":"backtab","mode":"minor.page.worktrees","action":"ui.page.command","label":"previous view","when":"page==worktrees","args":{"command":"view","step":-1},"priority":50},
  {"id":"bind.worktrees.agent","key":"a","mode":"minor.page.worktrees","action":"ui.page.command","label":"open its pane","when":"page==worktrees && focusedKind==worktree || page==worktrees && !hasFocus","args":{"command":"agent"},"priority":50},
  {"id":"bind.worktrees.task","key":"t k","mode":"minor.page.worktrees","action":"ui.page.command","label":"open its task","when":"page==worktrees","args":{"command":"task"},"priority":50},
  {"id":"bind.worktrees.lane","key":"v","mode":"minor.page.worktrees","action":"ui.page.command","label":"open its lane","when":"page==worktrees && focusedKind==worktree || page==worktrees && !hasFocus","args":{"command":"lane"},"priority":50},
  {"id":"bind.worktrees.all_removed","key":"o","mode":"minor.page.worktrees","action":"ui.page.command","label":"show all removed","when":"page==worktrees && focusedKind==worktree || page==worktrees && !hasFocus","args":{"command":"all_removed"},"priority":50},
  {"id":"bind.worktrees.refresh","key":"r","mode":"minor.page.worktrees","action":"ui.page.command","label":"read again","when":"page==worktrees && focusedKind==worktree || page==worktrees && !hasFocus","args":{"command":"refresh"},"priority":50},
  {"id":"bind.repos.next_repo","key":"tab","mode":"minor.page.repos","action":"ui.page.command","label":"next repo","when":"page==repos","args":{"command":"repo","step":1},"priority":50},
  {"id":"bind.repos.previous_repo","key":"backtab","mode":"minor.page.repos","action":"ui.page.command","label":"previous repo","when":"page==repos","args":{"command":"repo","step":-1},"priority":50},
  {"id":"bind.repos.fold","key":"space","mode":"minor.page.repos","action":"ui.page.command","label":"fold repo","when":"page==repos && focusedKind==repo || page==repos && focusedKind==worktree || page==repos && !hasFocus","args":{"command":"fold"},"priority":50},
  {"id":"bind.repos.agent","key":"a","mode":"minor.page.repos","action":"ui.page.command","label":"open its pane","when":"page==repos && focusedKind==repo || page==repos && focusedKind==worktree || page==repos && !hasFocus","args":{"command":"agent"},"priority":50},
  {"id":"bind.repos.task","key":"t k","mode":"minor.page.repos","action":"ui.page.command","label":"open its task","when":"page==repos","args":{"command":"task"},"priority":50},
  {"id":"bind.repos.lane","key":"v","mode":"minor.page.repos","action":"ui.page.command","label":"open its lane","when":"page==repos && focusedKind==repo || page==repos && focusedKind==worktree || page==repos && !hasFocus","args":{"command":"lane"},"priority":50},
  {"id":"bind.repos.all_removed","key":"o","mode":"minor.page.repos","action":"ui.page.command","label":"show all removed","when":"page==repos && focusedKind==repo || page==repos && focusedKind==worktree || page==repos && !hasFocus","args":{"command":"all_removed"},"priority":50},
  {"id":"bind.repos.refresh","key":"r","mode":"minor.page.repos","action":"ui.page.command","label":"read again","when":"page==repos && focusedKind==repo || page==repos && focusedKind==worktree || page==repos && !hasFocus","args":{"command":"refresh"},"priority":50},
  {"id":"bind.coordination.next_repo","key":"tab","mode":"minor.page.coordination","action":"ui.page.command","label":"next repo","when":"page==coordination","args":{"command":"step_repo","step":1},"priority":50},
  {"id":"bind.coordination.previous_repo","key":"backtab","mode":"minor.page.coordination","action":"ui.page.command","label":"previous repo","when":"page==coordination","args":{"command":"step_repo","step":-1},"priority":50},
  {"id":"bind.coordination.agent","key":"a","mode":"minor.page.coordination","action":"ui.page.command","label":"open its pane","when":"page==coordination && focusedKind==lane || page==coordination && focusedKind==stage_log || page==coordination && focusedKind==worktree || page==coordination && !hasFocus","args":{"command":"agent"},"priority":50},
  {"id":"bind.coordination.task","key":"t k","mode":"minor.page.coordination","action":"ui.page.command","label":"open its task","when":"page==coordination","args":{"command":"task"},"priority":50},
  {"id":"bind.coordination.all_done","key":"o","mode":"minor.page.coordination","action":"ui.page.command","label":"show all finished","when":"page==coordination && focusedKind==lane || page==coordination && focusedKind==stage_log || page==coordination && focusedKind==worktree || page==coordination && !hasFocus","args":{"command":"all_done"},"priority":50},
  {"id":"bind.coordination.refresh","key":"r","mode":"minor.page.coordination","action":"ui.page.command","label":"read again","when":"page==coordination && focusedKind==lane || page==coordination && focusedKind==stage_log || page==coordination && focusedKind==worktree || page==coordination && !hasFocus","args":{"command":"refresh"},"priority":50},
  {"id":"bind.config.next_tab","key":"tab","mode":"minor.page.config","action":"ui.page.command","label":"next tab","when":"page==config","args":{"command":"step_tab","step":1},"priority":50},
  {"id":"bind.config.activate","key":"enter","mode":"minor.page.config","action":"ui.page.command","label":"open or switch","when":"page==config && focusedKind!=pane && !dotFocused","args":{"command":"activate"},"priority":50},
  {"id":"bind.config.scope","key":"m","mode":"minor.page.config","action":"ui.page.command","label":"next scope","when":"page==config","args":{"command":"cycle_scope"},"priority":50},
  {"id":"bind.config.cell_left","key":"<","mode":"minor.page.config","action":"ui.page.command","label":"column left","when":"page==config && focusedKind!=task","args":{"command":"cell_left"},"priority":50},
  {"id":"bind.config.cell_right","key":">","mode":"minor.page.config","action":"ui.page.command","label":"column right","when":"page==config && focusedKind!=task","args":{"command":"cell_right"},"priority":50},
  {"id":"bind.config.edit_cell","key":"O","mode":"minor.page.config","action":"ui.page.command","label":"edit cell","when":"page==config && focusedKind!=dir && focusedKind!=file","args":{"command":"edit_cell"},"priority":50},
  {"id":"bind.config.edit_cell_ctrl","key":"ctrl+e","mode":"minor.page.config","action":"ui.page.command","label":"edit cell","when":"page==config","args":{"command":"edit_cell"},"priority":50},
  {"id":"bind.config.expand_column","key":"E","mode":"minor.page.config","action":"ui.page.command","label":"expand column","when":"page==config","args":{"command":"toggle_expand_col"},"priority":50},
  {"id":"bind.config.widen_column","key":"+","mode":"minor.page.config","action":"ui.page.command","label":"widen column","when":"page==config","args":{"command":"widen_col"},"priority":50},
  {"id":"bind.config.narrow_column","key":"-","mode":"minor.page.config","action":"ui.page.command","label":"narrow column","when":"page==config","args":{"command":"narrow_col"},"priority":50},
  {"id":"bind.config.reset_column","key":"=","mode":"minor.page.config","action":"ui.page.command","label":"reset column width","when":"page==config","args":{"command":"reset_col"},"priority":50},
  {"id":"bind.custom_page.open","key":"enter","mode":"minor.page.custom_page","action":"ui.page.command","label":"open","when":"page==custom_page && takesKeys==true && !dotFocused","args":{"command":"open"},"priority":50},
  {"id":"bind.custom_page.tick","key":"space","mode":"minor.page.custom_page","action":"ui.page.command","label":"tick or fold","when":"page==custom_page && takesKeys==true","args":{"command":"tick"},"priority":50},
  {"id":"bind.custom_page.next_tab","key":"tab","mode":"minor.page.custom_page","action":"ui.page.command","label":"next tab","when":"page==custom_page && takesKeys==true","args":{"command":"next_tab"},"priority":50},
  {"id":"bind.custom_page.previous_tab","key":"backtab","mode":"minor.page.custom_page","action":"ui.page.command","label":"previous tab","when":"page==custom_page && takesKeys==true","args":{"command":"previous_tab"},"priority":50},
  {"id":"bind.custom_page.next_place","key":"J","mode":"minor.page.custom_page","action":"ui.page.command","label":"next place","when":"page==custom_page && takesKeys==true","args":{"command":"next_place"},"priority":50},
  {"id":"bind.custom_page.previous_place","key":"K","mode":"minor.page.custom_page","action":"ui.page.command","label":"previous place","when":"page==custom_page && takesKeys==true","args":{"command":"previous_place"},"priority":50},
  {"id":"bind.whatsnew.open","key":"enter","mode":"minor.page.whatsnew","action":"ui.page.command","label":"open","when":"page==whatsnew && focusedKind!=pane && !dotFocused","args":{"command":"open"},"priority":50},
  {"id":"bind.whatsnew.try","key":"t y","mode":"minor.page.whatsnew","action":"ui.page.command","label":"try it","when":"page==whatsnew","args":{"command":"try"},"priority":50},
  {"id":"bind.whatsnew.setting","key":"S","mode":"minor.page.whatsnew","action":"ui.page.command","label":"its setting","when":"page==whatsnew && focusedKind==change || page==whatsnew && focusedKind==binding || page==whatsnew && focusedKind==setting || page==whatsnew && focusedKind==noun || page==whatsnew && !hasFocus","args":{"command":"setting"},"priority":50},
  {"id":"bind.whatsnew.filter","key":"tab","mode":"minor.page.whatsnew","action":"ui.page.command","label":"filter","when":"page==whatsnew","args":{"command":"filter"},"priority":50},
  {"id":"bind.whatsnew.down","key":"J","mode":"minor.page.whatsnew","action":"ui.page.command","label":"scroll down","when":"page==whatsnew && focusedKind!=task","args":{"command":"down"},"priority":50},
  {"id":"bind.whatsnew.up","key":"K","mode":"minor.page.whatsnew","action":"ui.page.command","label":"scroll up","when":"page==whatsnew && focusedKind!=task","args":{"command":"up"},"priority":50},
  {"id":"bind.whatsnew.mark","key":"space","mode":"minor.page.whatsnew","action":"ui.page.command","label":"tick","when":"page==whatsnew && release==open","args":{"command":"toggle"},"priority":50},
  {"id":"bind.whatsnew.run","key":"r","mode":"minor.page.whatsnew","action":"ui.page.command","label":"run","when":"page==whatsnew && release==open","args":{"command":"run"},"priority":50},
  {"id":"bind.data.to_table","key":"tab","mode":"minor.page.data","action":"ui.page.command","label":"to the table","when":"page==data && focus==nouns","args":{"command":"table"},"priority":50},
  {"id":"bind.data.to_nouns","key":"tab","mode":"minor.page.data","action":"ui.page.command","label":"to the nouns","when":"page==data && focus==table","args":{"command":"nouns"},"priority":50},
  {"id":"bind.data.scope","key":"m","mode":"minor.page.data","action":"ui.page.command","label":"next scope","when":"page==data && focus==table","args":{"command":"cycle_scope"},"priority":50},
  {"id":"bind.data.edit_cell","key":"ctrl+e","mode":"minor.page.data","action":"ui.page.command","label":"edit cell","when":"page==data && focus==table","args":{"command":"edit_cell"},"priority":50},
  {"id":"bind.data.expand_column","key":"E","mode":"minor.page.data","action":"ui.page.command","label":"expand column","when":"page==data && focus==table","args":{"command":"toggle_expand_col"},"priority":50},
  {"id":"bind.data.all_columns","key":"W","mode":"minor.page.data","action":"ui.page.command","label":"all columns","when":"page==data && focus==table","args":{"command":"toggle_all_cols"},"priority":50},
  {"id":"bind.data.widen_column","key":"+","mode":"minor.page.data","action":"ui.page.command","label":"widen column","when":"page==data && focus==table","args":{"command":"widen_col"},"priority":50},
  {"id":"bind.data.narrow_column","key":"-","mode":"minor.page.data","action":"ui.page.command","label":"narrow column","when":"page==data && focus==table","args":{"command":"narrow_col"},"priority":50},
  {"id":"bind.data.reset_column","key":"=","mode":"minor.page.data","action":"ui.page.command","label":"reset column width","when":"page==data && focus==table","args":{"command":"reset_col"},"priority":50},
  {"id":"bind.data.sort","key":"~","mode":"minor.page.data","action":"ui.page.command","label":"sort","when":"page==data && focus==table","args":{"command":"cycle_sort"},"priority":50},
  {"id":"bind.data.sort_alt","key":"alt+s","mode":"minor.page.data","action":"ui.page.command","label":"sort","when":"page==data && focus==table","args":{"command":"cycle_sort"},"priority":50},
  {"id":"bind.data.query","key":"q","mode":"minor.page.data","action":"ui.page.command","label":"query menu","when":"page==data && focus==table","args":{"command":"query_menu"},"priority":50},
  {"id":"bind.data.saved_queries","key":"Q","mode":"minor.page.data","action":"ui.page.command","label":"saved queries","when":"page==data && focus==table","args":{"command":"query_load_saved"},"priority":50},
  {"id":"bind.checklists.to_items","key":"tab","mode":"minor.page.checklists","action":"ui.page.command","label":"to the items","when":"page==checklists && listsFocus==true && hasList==true","args":{"command":"switch_panel"},"priority":50},
  {"id":"bind.checklists.to_lists","key":"tab","mode":"minor.page.checklists","action":"ui.page.command","label":"to the lists","when":"page==checklists && !listsFocus && hasList==true && !hasItem","args":{"command":"switch_panel"},"priority":50},
  {"id":"bind.checklists.rename","key":"r","mode":"minor.page.checklists","action":"ui.page.command","label":"rename list","when":"page==checklists && listsFocus==true && hasList==true","args":{"command":"rename_list","arg":"A"},"priority":50},
  {"id":"bind.checklists.rename_start","key":"i","mode":"minor.page.checklists","action":"ui.page.command","label":"rename from the start","when":"page==checklists && listsFocus==true && hasList==true","args":{"command":"rename_list","arg":"i"},"priority":50},
  {"id":"bind.checklists.rename_end","key":"A","mode":"minor.page.checklists","action":"ui.page.command","label":"rename list","when":"page==checklists && listsFocus==true && hasList==true","args":{"command":"rename_list","arg":"A"},"priority":50},
  {"id":"bind.checklists.open_items","key":"enter","mode":"minor.page.checklists","action":"ui.page.command","label":"open list","when":"page==checklists && listsFocus==true && hasList==true && !dotFocused","args":{"command":"focus_items"},"priority":50},
  {"id":"bind.helpers.open","key":"enter","mode":"minor.page.helpers","action":"ui.page.command","label":"open","when":"page==helpers && side==list && !dotFocused","args":{"command":"open"},"priority":50},
  {"id":"bind.helpers.open_l","key":"l","mode":"minor.page.helpers","action":"ui.page.command","label":"open","when":"page==helpers && side==list","args":{"command":"open"},"priority":50},
  {"id":"bind.helpers.open_arrow","key":"right","mode":"minor.page.helpers","action":"ui.page.command","label":"open","when":"page==helpers && side==list","args":{"command":"open"},"priority":50},
  {"id":"bind.helpers.fold","key":"space","mode":"minor.page.helpers","action":"ui.page.command","label":"fold","when":"page==helpers && side==list","args":{"command":"fold"},"priority":50},
  {"id":"bind.helpers.filter","key":"f","mode":"minor.page.helpers","action":"ui.page.command","label":"filter","when":"page==helpers && side==list","args":{"command":"show"},"priority":50},
  {"id":"bind.helpers.back","key":"h","mode":"minor.page.helpers","action":"ui.page.command","label":"back","when":"page==helpers && side==call","args":{"command":"back"},"priority":50},
  {"id":"bind.helpers.back_arrow","key":"left","mode":"minor.page.helpers","action":"ui.page.command","label":"back","when":"page==helpers && side==call","args":{"command":"back"},"priority":50},
  {"id":"bind.helpers.whole","key":"o","mode":"minor.page.helpers","action":"ui.page.command","label":"whole texts","when":"page==helpers && side==call","args":{"command":"whole"},"priority":50},
  {"id":"bind.helpers.whole_enter","key":"enter","mode":"minor.page.helpers","action":"ui.page.command","label":"whole texts","when":"page==helpers && side==call && !dotFocused","args":{"command":"whole"},"priority":50},
  {"id":"bind.helpers.stop","key":"x","mode":"minor.page.helpers","action":"ui.page.command","label":"stop","when":"page==helpers && !hasFocus","args":{"command":"stop"},"priority":50},
  {"id":"bind.helpers.about","key":"a","mode":"minor.page.helpers","action":"ui.page.command","label":"about it","when":"page==helpers && !hasFocus","args":{"command":"about"},"priority":50},
  {"id":"bind.task.fold_toggle","key":"z a","mode":"minor.task","action":"task.fold","label":"toggle fold","when":"focusedKind==task","args":{"state":"toggle"},"priority":10},
  {"id":"bind.task.fold_close","key":"z c","mode":"minor.task","action":"task.fold","label":"collapse tree","when":"focusedKind==task","args":{"state":"collapse"},"priority":10},
  {"id":"bind.task.fold_open","key":"z o","mode":"minor.task","action":"task.fold","label":"expand tree","when":"focusedKind==task","args":{"state":"expand"},"priority":10},
  {"id":"bind.task.fold_close_all","key":"z M","mode":"minor.task","action":"task.fold","label":"collapse all","when":"focusedKind==task","args":{"state":"collapse_all"},"priority":10},
  {"id":"bind.task.fold_open_all","key":"z R","mode":"minor.task","action":"task.fold","label":"expand all","when":"focusedKind==task","args":{"state":"expand_all"},"priority":10},
  {"id":"bind.checklist_item.fold_toggle","key":"z a","mode":"minor.checklist_item","action":"checklist_item.fold","label":"toggle fold","when":"focusedKind==checklist_item","args":{"state":"toggle"},"priority":10},
  {"id":"bind.checklist_item.fold_close","key":"z c","mode":"minor.checklist_item","action":"checklist_item.fold","label":"collapse tree","when":"focusedKind==checklist_item","args":{"state":"collapse"},"priority":10},
  {"id":"bind.checklist_item.fold_open","key":"z o","mode":"minor.checklist_item","action":"checklist_item.fold","label":"expand tree","when":"focusedKind==checklist_item","args":{"state":"expand"},"priority":10},
  {"id":"bind.checklist_item.fold_close_all","key":"z M","mode":"minor.checklist_item","action":"checklist_item.fold","label":"collapse all","when":"focusedKind==checklist_item","args":{"state":"collapse_all"},"priority":10},
  {"id":"bind.checklist_item.fold_open_all","key":"z R","mode":"minor.checklist_item","action":"checklist_item.fold","label":"expand all","when":"focusedKind==checklist_item","args":{"state":"expand_all"},"priority":10},
  {"id":"bind.modal.filter_mode.insert","key":"ctrl+m","mode":"insert","action":"ui.filter_mode.cycle","label":"filter mode","when":"filterByMode","priority":15},
  {"id":"bind.filter.mode.normal","key":"ctrl+m","mode":"normal","action":"ui.filter_mode.cycle","label":"filter mode","when":"filterByMode","priority":15},
  {"id":"bind.modal.filter_mode.picker","key":"ctrl+m","mode":"picker","action":"ui.filter_mode.cycle","label":"filter mode","when":"filterByMode","priority":15},
  {"id":"bind.modal.filter_mode.picker_m","key":"m","mode":"picker","action":"ui.filter_mode.cycle","label":"filter mode","when":"filterByMode","priority":15},
  {"id":"bind.search_style.insert","key":"alt+/","mode":"insert","action":"ui.search_style.toggle","label":"search or filter","when":"filterByMode","priority":15},
  {"id":"bind.search_style.normal","key":"alt+/","mode":"normal","action":"ui.search_style.toggle","label":"search or filter","when":"filterByMode","priority":15},
  {"id":"bind.search_style.picker","key":"alt+/","mode":"picker","action":"ui.search_style.toggle","label":"search or filter","when":"filterByMode","priority":15},
  {"id":"bind.search.next.normal","key":"n","mode":"normal","action":"ui.search.step","label":"next match","when":"finding","args":{"delta":1},"priority":15},
  {"id":"bind.search.previous.normal","key":"N","mode":"normal","action":"ui.search.step","label":"previous match","when":"finding","args":{"delta":-1},"priority":15},
  {"id":"bind.search.next.picker","key":"n","mode":"picker","action":"ui.search.step","label":"next match","when":"finding","args":{"delta":1},"priority":15},
  {"id":"bind.search.previous.picker","key":"N","mode":"picker","action":"ui.search.step","label":"previous match","when":"finding","args":{"delta":-1},"priority":15},
  {"id":"bind.register.insert","key":"ctrl+r","mode":"insert","action":"register.pick","label":"insert register","when":"!filterByMode","args":{"quick":true},"priority":14},
  {"id":"bind.input.submode.insert","key":"ctrl+x","mode":"insert","action":"input.submode","label":"insert actions","priority":20},
  {"id":"bind.input.submode.picker","key":"ctrl+x","mode":"picker","action":"input.submode","label":"modal actions","priority":20},
  {"id":"bind.register.pick.picker","key":"g \"","mode":"picker","action":"register.pick","label":"registers","priority":15},
  {"id":"bind.modal.copy.picker","key":"y y","mode":"picker","action":"record.copy","label":"copy","when":"overlayKind==input || overlayKind==form","priority":15},
  {"id":"bind.modal.paste.picker","key":"p","mode":"picker","action":"record.paste","label":"paste","when":"overlayKind==input || overlayKind==form || overlayKind==palette || overlayKind==actions","priority":15},
  {"id":"bind.picker.open","key":"g :","mode":"normal","action":"picker.open","label":"universal picker","args":{"id":"picker.nouns"},"priority":10},
  {"id":"bind.picker.open_alt","key":"alt+p","mode":"normal","action":"picker.open","label":"universal picker","args":{"id":"picker.nouns"},"priority":10},
  {"id":"bind.picker.start_mode.picker","key":"S","mode":"picker","action":"picker.cycle_start_mode","label":"starting mode","when":"overlayKind==picker || overlayKind==palette || overlayKind==actions || overlayKind==help","priority":15},
  {"id":"bind.picker.start_mode.picker_alt","key":"alt+s","mode":"picker","action":"picker.cycle_start_mode","label":"starting mode","when":"overlayKind==picker || overlayKind==palette || overlayKind==actions || overlayKind==help","priority":15},
  {"id":"bind.picker.start_mode.insert","key":"alt+s","mode":"insert","action":"picker.cycle_start_mode","label":"starting mode","when":"overlayKind==picker || overlayKind==palette || overlayKind==actions || overlayKind==help","priority":15},
  {"id":"bind.picker.start_mode.record","key":"S","mode":"minor.picker","action":"picker.cycle_start_mode","label":"starting mode","when":"focusedKind==picker","priority":60},
  {"id":"bind.picker.open.record","key":"o","mode":"minor.picker","action":"picker.open","label":"open picker","when":"focusedKind==picker","priority":60},
  {"id":"bind.picker.noun_view","key":"tab","mode":"picker","action":"picker.toggle_noun_view","label":"by noun","when":"overlayKind==palette || overlayKind==actions || overlayKind==help","priority":15}
]`
