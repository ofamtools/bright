package domain

// TrustWorktreesSetting lets Mabuchii write a worktree to the list of trusted folders of the
// program that starts in it.
const TrustWorktreesSetting = "agent.trust_worktrees"

// TrustFoldersSetting controls which folders Mabuchii pre-trusts in agent configs before spawn:
// "off", "worktrees" (linked worktrees of trusted repos only), "projects" (worktrees +
// configured Mabuchii project/dir/repo folders), or "all" (any non-home spawned folder).
const TrustFoldersSetting = "agent.trust_folders"

const (
	TrustFoldersOff       = "off"
	TrustFoldersWorktrees = "worktrees"
	TrustFoldersProjects  = "projects"
	TrustFoldersAll       = "all"
)

// TrustedFolderKind is the noun of what Mabuchii wrote to such a list.
const TrustedFolderKind = "trusted_folder"

// The states of such an entry.
const (
	TrustAdding   = "adding" // about to be written, and not Mabuchii's yet
	TrustAdded    = "added"
	TrustNotAdded = "not_added"
	TrustStuck    = "not_taken_off" // the worktree is gone, and the entry could not be taken off yet
	TrustTakenOff = "taken_off"
)

// What a list said of a folder before Mabuchii wrote it.
const (
	TrustNoEntry  = "no_entry"
	TrustNoAnswer = "no_answer" // an entry without a word on trust
	TrustNotYet   = "not_trusted"
)
