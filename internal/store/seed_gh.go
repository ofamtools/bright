package store

import "bright/internal/domain"

func ghSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.GHBinSetting: {
			"title": "GitHub CLI (gh) Path", "value": "", "valueType": "string", "category": "git",
			"description": "Path to the gh executable or folder containing gh. Empty: find gh on PATH.",
		},
		domain.GHCwdSetting: {
			"title": "GitHub CLI Working Folder", "value": "", "valueType": "string", "category": "git",
			"description": "Working folder to run gh commands from (used for Pull request reads, diff, and approve, and as fallback when a PR, task, or worktree has no folder). Empty: use the record's folder or current folder.",
		},
		domain.GHConfigDirSetting: {
			"title": "GitHub CLI Config Folder", "value": "", "valueType": "string", "category": "git",
			"description": "Folder with gh's hosts.yml and auth config (sets GH_CONFIG_DIR when Bright runs gh). Empty: inherit GH_CONFIG_DIR, XDG_CONFIG_HOME/gh, or ~/.config/gh.",
		},
		domain.GHHostSetting: {
			"title": "GitHub CLI Host", "value": "", "valueType": "string", "category": "git",
			"description": "GitHub hostname for gh commands and Pull request reads (sets GH_HOST, for example a GitHub Enterprise host). Empty: inherit GH_HOST or use github.com.",
		},
	}
}
