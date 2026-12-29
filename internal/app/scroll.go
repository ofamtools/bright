package app

import "ofam.dev/mabuchii/internal/page/list"

// scrolloff returns the configured Vim-style vertical scrolloff margin from setting
// "ui.scrolloff" (default 3; 0 opts out; negative values clamp to 0).
func (u *uiState) scrolloff() int {
	return max(0, u.settingInt("ui.scrolloff", list.DefaultScrolloff))
}
