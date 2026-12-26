package store

import "bright/internal/domain"

func trustedFolderSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.TrustWorktreesSetting: {
			"title": "Trust the Worktrees of Trusted Repos", "value": true, "valueType": "bool", "category": "agents",
			"description": "Before Claude Code, Codex or Antigravity starts in a worktree, write that folder to the program's own list of trusted folders, so that it does not stop to ask. Only when the program trusts the main folder of the repo already. Trusted Folders lists what was written; it is taken off again when Bright removes the worktree. Off: nothing is written, and the program asks.",
		},
	}
}

// trustedFolderNoun is what Bright wrote to the lists of trusted folders of other programs.
func trustedFolderNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind: domain.TrustedFolderKind, LabelProp: "title", Plural: "Trusted Folders", Icon: "⚿", Color: "emerald",
		Description: "Folders that Bright wrote to the list of trusted folders of a program, so that it does not ask there. What the owner trusted is not here.",
		Columns:     []string{"title", "state", "program", "folder"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "state", Type: domain.PropEnum, Options: domain.TrustStates(), Default: domain.TrustAdded},
			{Name: "note", Type: domain.PropText, Description: "Why it could not be written or taken off"},
			{Name: "program", Type: domain.PropRef, TargetKind: "harness"},
			{Name: "folder", Type: domain.PropPath},
			{Name: "file", Label: "Written To", Type: domain.PropPath, Description: "The file in which the program keeps its list"},
			{Name: "repoFolder", Label: "Main Folder", Type: domain.PropPath, Description: "The program trusts this folder already"},
			{Name: "worktreePath", Label: "Worktree Folder", Type: domain.PropPath, Description: "When Bright removes it, the folder is taken off the list"},
			{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
			{Name: "before", Label: "There Before", Type: domain.PropEnum, Options: domain.TrustBefore(), Default: domain.TrustNoEntry, Description: "What the list said of this folder before. Taking it off brings that back"},
			{Name: "addedAt", Label: "Added", Type: domain.PropDateTime},
			{Name: "takenOffAt", Label: "Taken Off", Type: domain.PropDateTime},
		},
	}
}
