package domain

// TrustWorktreesSetting lets Bright write a worktree to the list of trusted folders of the
// program that starts in it.
const TrustWorktreesSetting = "agent.trust_worktrees"

// TrustedFolderKind is the noun of what Bright wrote to such a list.
const TrustedFolderKind = "trusted_folder"

// The states of such an entry.
const (
	TrustAdded    = "added"
	TrustNotAdded = "not_added"
	TrustStuck    = "not_taken_off" // the worktree is gone, and the entry could not be taken off yet
	TrustTakenOff = "taken_off"
)

func TrustStates() []string {
	return []string{TrustAdded, TrustNotAdded, TrustStuck, TrustTakenOff}
}

// What a list said of a folder before Bright wrote it.
const (
	TrustNoEntry  = "no_entry"
	TrustNoAnswer = "no_answer" // an entry without a word on trust
	TrustNotYet   = "not_trusted"
)

func TrustBefore() []string { return []string{TrustNoEntry, TrustNoAnswer, TrustNotYet} }
