package domain

import "strings"

// ProjectSlugID is the record ID of a project made from a name, or "" for a name without letters.
func ProjectSlugID(name string) string {
	var b strings.Builder
	b.WriteString("proj-")
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "proj" {
		return ""
	}
	return slug
}
