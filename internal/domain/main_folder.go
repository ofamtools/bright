package domain

// MainFolderNoticeSetting lets Mabuchii ask the owner when the main folder of a repo cannot be moved on.
const MainFolderNoticeSetting = "git.main_folder_notice"

// What the owner can choose for a main folder that cannot be moved on.
const (
	MainFolderSaves = "Save that work on a new branch and move the folder on"
	MainFolderStays = "Leave it for now"
)
