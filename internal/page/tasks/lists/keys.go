package lists

import "ofam.dev/mabuchii/internal/page"

// PageKeys returns the page-local keybindings for the full Tasks page.
func PageKeys() []page.Key {
	return []page.Key{
		// Normal mode: Hub focused
		{Name: "tab", Mode: "normal", When: "hubFocus", EndsCount: true, Intent: page.Command{Name: "hub_tab", N: 1}},
		{Name: "backtab", Mode: "normal", When: "hubFocus", EndsCount: true, Intent: page.Command{Name: "hub_tab", N: -1}},
		{Name: "enter", Mode: "normal", When: "hubFocus", Intent: page.Command{Name: "hub_activate"}},
		{Name: "space", Mode: "normal", When: "hubFocus && !paneFilterFocus", Intent: page.Command{Name: "hub_expand"}},
		{Name: "k", Mode: "normal", When: "hubFocus && threads && hubAtTop && !paneFilterFocus && containerFocus && !counting", Intent: page.Command{Name: "focus_pane_filter"}},
		{Name: "up", Mode: "normal", When: "hubFocus && threads && hubAtTop && !paneFilterFocus && containerFocus && !counting", Intent: page.Command{Name: "focus_pane_filter"}},
		{Name: "j", Mode: "normal", When: "hubFocus && paneFilterFocus", Intent: page.Command{Name: "leave_pane_filter"}},
		{Name: "down", Mode: "normal", When: "hubFocus && paneFilterFocus", Intent: page.Command{Name: "leave_pane_filter"}},

		{Name: "P", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "bound", Arg: "record.toggle_pin"}},
		{Name: ">", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page", Arg: "next"}},
		{Name: "<", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page", Arg: "prev"}},
		{Name: "=", Mode: "normal", When: "hubFocus && paged", Intent: page.Command{Name: "task.hub_page"}},
		{Name: "f", Mode: "normal", When: "threads && !dockFocus && !onCard", Intent: page.Command{Name: "task.hub_filter_threads"}},
		{Name: "f", Mode: "normal", When: "artifacts && !dockFocus", Intent: page.Command{Name: "task.hub_filter_artifacts", Arg: "next"}},
		{Name: "F", Mode: "normal", When: "artifacts && !dockFocus", Intent: page.Command{Name: "task.hub_filter_artifacts", Arg: "prev"}},
		{Name: "v", Mode: "normal", When: "hubFocus && lanes && !dockFocus", Intent: page.Command{Name: "task.hub_cycle_lane_scope"}},
		{Name: "t g", Mode: "normal", When: "hubFocus && lanes && !dockFocus", Intent: page.Command{Name: "task.hub_cycle_tag"}},

		// Normal mode: Active Panes dock focused
		{Name: "enter", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_activate"}},
		{Name: "v", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_open_live"}},
		{Name: "z", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},
		{Name: "c", Mode: "normal", When: "dockFocus", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},
		{Name: "space", Mode: "normal", When: "dockFocus && dockCollapsed", EndsCount: true, Intent: page.Command{Name: "dock_toggle_collapse"}},

		// Normal mode: Lists sidebar focused
		{Name: "enter", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "lists_enter_tree"}},
		{Name: "tab", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "lists_enter_tree"}},
		{Name: "n", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_new"}},
		{Name: "N", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_new"}},
		{Name: "r", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_rename_prompt"}},
		{Name: "p", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_toggle_pin"}},
		{Name: "S", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_states_prompt"}},
		{Name: "e", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "list_edit"}},
		{Name: "d", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "bound", Arg: "record.delete"}},

		// Normal mode: Outliner focused
		{Name: "i", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "i"}},
		{Name: "A", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "A"}},
		{Name: "enter", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus && !lanesLayout", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "enter"}},
		{Name: "enter", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus && lanesLayout", EndsCount: true, Intent: page.Command{Name: "drawer_enter"}},
		{Name: "o", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "insert_below"}},
		{Name: "O", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "insert_above"}},
		{Name: "tab", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "normal", When: "!hubFocus && !dockFocus && !listsFocus", EndsCount: true, Intent: page.Command{Name: "outdent"}},

		// Normal mode: Page-wide
		{Name: "Y", Mode: "normal", Intent: page.Command{Name: "toggle_today"}},
		{Name: "E", Mode: "normal", Intent: page.Command{Name: "toggle_expand"}},
		{Name: "-", Mode: "normal", When: "split", EndsCount: true, Intent: page.Command{Name: "drawer_shrink"}},
		{Name: "+", Mode: "normal", When: "split", EndsCount: true, Intent: page.Command{Name: "drawer_grow"}},

		// Insert mode: page number
		{Name: "esc", Mode: "insert", When: "jumping", Intent: page.Command{Name: "jump_stop"}},
		{Name: "enter", Mode: "insert", When: "jumping", Intent: page.Command{Name: "jump_go"}},

		// Insert mode: Hub composer
		{Name: "esc", Mode: "insert", When: "composing", Intent: page.Command{Name: "hub_stop"}},
		{Name: "enter", Mode: "insert", When: "composing && pasting", Intent: page.Command{Name: "hub_newline"}},
		{Name: "enter", Mode: "insert", When: "composing && !pasting", Intent: page.Command{Name: "hub_send"}},
		{Name: "ctrl+s", Mode: "insert", When: "composing && pasting", Intent: page.Command{Name: "hub_newline"}},
		{Name: "ctrl+s", Mode: "insert", When: "composing && !pasting", Intent: page.Command{Name: "hub_send"}},

		// Insert mode: Outliner inline task editing
		{Name: "esc", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "commit"}},
		{Name: "enter", Mode: "insert", When: "taskEditing && pasting", Intent: page.Command{Name: "edit_space"}},
		{Name: "enter", Mode: "insert", When: "taskEditing && !pasting", Intent: page.Command{Name: "commit_and_new"}},
		{Name: "tab", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "insert", When: "taskEditing", Intent: page.Command{Name: "outdent"}},
	}
}

// ModalKeys returns the page-local keybindings for the Tasks / unified Checklist modal.
func ModalKeys() []page.Key {
	return []page.Key{
		// Normal mode inside modal
		{Name: "esc", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "q", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "T", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "alt+c", Mode: "normal", When: "checklistModal", Intent: page.Command{Name: "close"}},
		{Name: "i", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "i"}},
		{Name: "A", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "A"}},
		{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit", Arg: "enter"}},
		{Name: "o", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "insert_below"}},
		{Name: "O", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "insert_above"}},
		{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "outdent"}},
		{Name: "e", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.set"}},
		{Name: "d", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.delete"}},
		{Name: "*", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "record.toggle_star"}},
		{Name: ";", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.actions.open"}},
		{Name: ":", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.palette.open"}},
		{Name: "!", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "pane.run_shell"}},
		{Name: "?", Mode: "normal", Intent: page.Command{Name: "bound", Arg: "ui.help.open"}},

		// Insert mode inside modal
		{Name: "esc", Mode: "insert", Intent: page.Command{Name: "commit"}},
		{Name: "enter", Mode: "insert", When: "pasting", Intent: page.Command{Name: "edit_space"}},
		{Name: "enter", Mode: "insert", When: "!pasting", Intent: page.Command{Name: "commit_and_new"}},
		{Name: "tab", Mode: "insert", Intent: page.Command{Name: "indent"}},
		{Name: "backtab", Mode: "insert", Intent: page.Command{Name: "outdent"}},
	}
}
