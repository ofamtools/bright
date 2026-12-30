package webauth

import (
	_ "embed"
	"html/template"
	"net/http"
	"strings"
)

//go:embed login.html
var loginHTML string

var loginTmpl = template.Must(template.New("login").Parse(loginHTML))

// WantsHTML reports whether r is a browser GET/HEAD navigation accepting text/html.
func WantsHTML(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

// ServeLoginPage writes the styled Mabu Web Login HTML page with a validated next path.
func ServeLoginPage(w http.ResponseWriter, status int, nextPath, errMsg string, hasPassword bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginTmpl.Execute(w, struct {
		Next        string
		Error       string
		HasPassword bool
	}{
		Next:        SafeNextPath(nextPath),
		Error:       errMsg,
		HasPassword: hasPassword,
	})
}
