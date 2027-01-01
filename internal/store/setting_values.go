package store

import (
	"encoding/json"
	"maps"

	"ofam.dev/mabuchii/internal/providerusage"
)

// describeSettingValues adds to each setting what its value is, where the type alone does not
// say so. The stored values keep their form: a list stays a text with commas.
func describeSettingValues(all map[string]map[string]any) {
	var rows map[string]map[string]any
	if err := json.Unmarshal([]byte(settingValues), &rows); err != nil {
		panic(err)
	}
	for id, props := range rows {
		if setting, ok := all[id]; ok {
			maps.Copy(setting, props)
		}
	}
	all["usage.providers_enabled"]["suggestions"] = providerusage.KnownProviders()
}

const settingValues = `{
  "ui.pinned_pages":               {"listOf": "page"},
  "usage.providers_enabled":       {"listOf": "provider"},
  "ui.dot_excluded_kinds":         {"listOf": "noun"},
  "ui.relate_top_nouns":           {"listOf": "noun"},
  "ui.ref_link_kinds":             {"listOf": "noun"},
  "summary.ignored_types":         {"listOf": "noun"},
  "ui.dot_props":                  {"listOf": "reference"},
  "git.ignore_paths":              {"listOf": "folder"},
  "summary.ignored_sources":       {"listOf": "record"},

  "topics.harness":                {"valueOf": "program", "suggestions": ["auto", "claude", "codex", "antigravity", "omp", "pi"]},
  "agent.message_checker_harness": {"valueOf": "program", "suggestions": ["auto", "claude", "codex", "antigravity", "omp", "pi"]},
  "agent_tasks.harness":           {"valueOf": "program", "suggestions": ["auto", "claude", "codex", "gemini", "antigravity", "omp", "pi"]},
  "helpers.programs":              {"listOf": "program", "suggestions": ["claude", "codex", "gemini", "antigravity", "omp", "pi"]},
  "topics.model":                  {"valueOf": "model", "suggestions": ["haiku", "sonnet", "opus"]},
  "agent.message_checker_model":   {"valueOf": "model", "suggestions": ["haiku", "sonnet", "opus"]},
  "agent_tasks.model":             {"valueOf": "model", "suggestions": ["haiku", "sonnet", "opus"]},
  "summary.model":                 {"valueOf": "model", "suggestions": ["haiku", "sonnet", "opus", "flash"]},

  "feed.summary_debounce_sec":     {"unit": "seconds"},
  "input.chord_timeout_ms":        {"unit": "ms"},
  "ui.input_command_timeout_sec":  {"min": 1, "unit": "seconds"},
  "pane.shell_message_minutes":    {"unit": "minutes"},
  "pipeline.worktree_cleanup_delay_sec": {"unit": "seconds"},
  "summary.timeout_sec":           {"unit": "seconds"},
  "helpers.keep_text_days":       {"min": 0, "unit": "days"},
  "topics.calls_per_hour":         {"unit": "per hour"},
  "history.step_days":             {"min": 0, "unit": "days"},
  "summary.calls_per_hour":        {"unit": "per hour"},
  "signals.turn_quiet_minutes":    {"min": 0, "unit": "minutes"},
  "summary.again_per_turn":        {"min": 0, "unit": "times"},
  "ui.dot_max":                    {"min": 1, "max": 24},
  "ui.subagent_done_seconds":      {"min": 0, "unit": "seconds"},
  "ui.subagent_quiet_minutes":     {"min": 0, "unit": "minutes"},
  "ui.expand_modal_height_pct":    {"min": 40, "max": 95, "unit": "%"},
  "ui.expand_modal_width_pct":     {"min": 40, "max": 95, "unit": "%"},
  "ui.fps_cap":                    {"unit": "per second"},
  "ui.modal_height_pct":           {"min": 30, "max": 95, "unit": "%"},
  "ui.modal_width_pct":            {"min": 30, "max": 95, "unit": "%"},
  "ui.pane_safe_archive_sec":      {"unit": "seconds"},
  "branches.lines":                {"min": 1, "max": 100, "unit": "lines"},
  "ui.scrolloff":                  {"unit": "rows"},
  "ui.sys_stats_error_pct":        {"unit": "%"},
  "system.keep_paths":            {"listOf": "folder"},
  "system.system_paths":          {"listOf": "folder"},
  "system.leftover_paths":        {"listOf": "folder"},
  "system.measure_seconds":       {"unit": "seconds"},
  "system.stop_wait_seconds":     {"unit": "seconds"},
  "system.quiet_minutes":         {"unit": "minutes"},
  "system.leftover_minutes":      {"unit": "minutes"},
  "ui.sys_stats_warn_pct":         {"unit": "%"},
  "ui.tasks_active_done_minutes":  {"unit": "minutes"},
  "ui.tasks_drawer_width_pct":     {"min": 25, "max": 70, "unit": "%"},
  "ui.tasks_expand_max_lines":     {"unit": "lines"},
  "ui.tasks_modal_height_pct":     {"min": 50, "max": 95, "unit": "%"},
  "ui.tasks_modal_width_pct":      {"min": 50, "max": 95, "unit": "%"},
  "ui.page_tabs_keep_minutes":    {"unit": "minutes"},
  "usage.refresh_interval_minutes": {"min": 0, "unit": "minutes"},
  "whatsnew.new_versions":        {"unit": "versions"}
}`
