package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

const oneAnswer = `{"data":{"rateLimit":{"cost":1,"remaining":4980,"limit":5000},"resource":{
	"body":"Tries once more.\u001b[31m","changedFiles":2,
	"all":{"totalCount":2,"nodes":[
		{"commit":{"oid":"aaaaaaa1111","messageHeadline":"Retry once","committedDate":"2026-03-01T08:00:00Z","parents":{"totalCount":1},"authors":{"nodes":[{"name":"Jo","user":{"login":"jo-work"}}]}}},
		{"commit":{"oid":"bbbbbbb2222","messageHeadline":"Fix the test","committedDate":"2026-03-01T09:00:00Z","parents":{"totalCount":1},"authors":{"nodes":[{"name":"Tomas","user":null}]}}}]},
	"last":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[
		{"__typename":"CheckRun","name":"unit","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://example.test/run/1"},
		{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"TIMED_OUT"},
		{"__typename":"CheckRun","name":"build","status":"IN_PROGRESS"},
		{"__typename":"StatusContext","context":"deploy","state":"PENDING"}]}}}}]},
	"reviews":{"nodes":[{"state":"CHANGES_REQUESTED","body":"Please cap it.","submittedAt":"2026-03-01T09:30:00Z","author":{"login":"mira"}},
		{"state":"COMMENTED","body":"","submittedAt":"2026-03-01T09:31:00Z","author":{"login":"mira"}}]},
	"comments":{"nodes":[{"body":"Thanks","createdAt":"2026-03-01T09:40:00Z","author":{"login":"anja"}}]},
	"reviewThreads":{"nodes":[{"isResolved":false,"path":"tax/lookup.go","line":12,"comments":{"totalCount":3,"nodes":[{"body":"Why twice?","createdAt":"2026-03-01T09:32:00Z","author":{"login":"mira"}}]}}]}
}}}`

const oneFiles = `[{"filename":"tax/lookup.go","status":"modified","additions":2,"deletions":1,"patch":"@@ -10,3 +10,4 @@ func Lookup() {\n \ta := 1\n-\tb := 2\n+\tb := 3\n+\tc := 4\n"},
	{"filename":"logo.png","status":"added","additions":0,"deletions":0}]`

func TestOnePullRequestIsReadWithFilesCommitsChecksAndComments(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer sekret" || strings.Contains(r.URL.String(), "sekret") {
			t.Errorf("the token is in the header and nowhere else")
		}
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(oneAnswer))
			return
		}
		if strings.Contains(r.URL.Path, "/commits/") {
			_, _ = w.Write([]byte(`{"files":` + oneFiles + `}`))
			return
		}
		_, _ = w.Write([]byte(oneFiles))
	}))
	defer srv.Close()
	src := NewWith(srv.URL+"/graphql", nil, func(context.Context, string) (string, error) { return "sekret", nil })
	body, res, err := src.Detail(t.Context(), "jo-work", "https://github.com/acme/shop/pull/412")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ", ") != "POST /graphql, GET /repos/acme/shop/pulls/412/files" || res.Used != 2 {
		t.Fatalf("asked %v, used %d: it only reads, in two calls", asked, res.Used)
	}
	var d domain.PullDetail
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Files.Files) != 2 || d.Files.Added != 2 || d.Files.Removed != 1 || d.Files.Files[1].Letter != domain.LetterAdded || d.Patches["tax/lookup.go"] == "" {
		t.Errorf("files: %+v", d.Files)
	}
	if len(d.Commits.Commits) != 2 || d.Commits.Commits[0].Subject != "Fix the test" || d.Commits.Commits[0].Author != "Tomas" || d.Commits.Commits[1].Author != "jo-work" {
		t.Errorf("commits, the newest first: %+v", d.Commits)
	}
	states := ""
	for _, c := range d.Checks {
		states += c.Name + "=" + c.State + " "
	}
	if states != "unit=passed lint=failed build=running deploy=running " || d.Checks[1].Note != "timed out" {
		t.Errorf("checks: %s %+v", states, d.Checks)
	}
	if len(d.Comments) != 3 || d.Comments[0].State != "changes asked" || d.Comments[2].Path != "tax/lookup.go" || d.Comments[2].Replies != 2 {
		t.Errorf("a review that says something, a comment, and the talk about a line: %+v", d.Comments)
	}
	body, _, err = src.Detail(t.Context(), "jo-work", "https://github.com/acme/shop/pull/412#bbbbbbb2222")
	if err != nil || asked[len(asked)-1] != "GET /repos/acme/shop/commits/bbbbbbb2222" {
		t.Fatalf("one commit is one more read: %v %v", err, asked)
	}
	if _, _, err := src.Detail(t.Context(), "jo-work", "https://github.com/acme/shop/issues/3"); err == nil {
		t.Error("an address that is no pull request is refused before any call")
	}
}
