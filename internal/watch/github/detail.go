package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/watch"
)

const (
	filePages   = 3   // of 100 files each
	patchMost   = 400 // lines of one file's patch that are kept
	commentMost = 4000
)

const detailQuery = `query($url: URI!) {
	rateLimit { cost remaining limit }
	resource(url: $url) { ... on PullRequest {
		body changedFiles baseRefName headRefName
		all: commits(last: 100) { totalCount nodes { commit { oid messageHeadline committedDate parents { totalCount }
			authors(first: 1) { nodes { name user { login } } } } } }
		last: commits(last: 1) { nodes { commit { statusCheckRollup { contexts(first: 100) { nodes {
			__typename ... on CheckRun { name status conclusion detailsUrl } ... on StatusContext { context state targetUrl } } } } } } }
		reviews(last: 40) { nodes { state body submittedAt author { login } } }
		comments(last: 40) { nodes { body createdAt author { login } } }
		reviewThreads(first: 60) { nodes { isResolved path line comments(first: 30) { totalCount nodes { body createdAt author { login } } } } }
	} }
}`

type said struct {
	Body, CreatedAt, SubmittedAt, State string
	Author                              struct{ Login string }
}

type detailData struct {
	Resource *struct {
		Body         string
		ChangedFiles int
		All          struct {
			TotalCount int
			Nodes      []struct {
				Commit struct {
					Oid, MessageHeadline, CommittedDate string
					Parents                             struct{ TotalCount int }
					Authors                             struct {
						Nodes []struct {
							Name string
							User *struct{ Login string }
						}
					}
				}
			}
		}
		Last struct {
			Nodes []struct {
				Commit struct {
					StatusCheckRollup *struct {
						Contexts struct {
							Nodes []struct {
								Typename                                 string `json:"__typename"`
								Name, Context, Status, Conclusion, State string
								DetailsURL                               string `json:"detailsUrl"`
								TargetURL                                string `json:"targetUrl"`
							}
						}
					}
				}
			}
		}
		Reviews, Comments struct{ Nodes []said }
		ReviewThreads     struct {
			Nodes []struct {
				IsResolved bool
				Path       string
				Line       int
				Comments   struct {
					TotalCount int
					Nodes      []said
				}
			}
		}
	}
}

// Detail reads one pull request for the page that shows it: its files with their changes, its
// commits, checks and comments. With #<hash> after the address it reads the files of that one
// commit. It only reads. The answer is a domain.PullDetail as JSON.
func (s *Source) Detail(ctx context.Context, login, address string) ([]byte, watch.Result, error) {
	var res watch.Result
	address, commit, _ := strings.Cut(address, "#")
	path, ok := pullPath(address)
	if !ok || strings.ContainsAny(commit, "/?& ") {
		return nil, res, errors.New("that is no address of a pull request on GitHub")
	}
	token, err := s.token(ctx, login)
	if err != nil {
		return nil, res, err
	}
	if commit != "" {
		return s.commit(ctx, token, address, path, commit)
	}
	var data detailData
	if err := s.call(ctx, token, detailQuery, map[string]any{"url": address}, &data, &res); err != nil {
		return nil, res, err
	}
	if data.Resource == nil {
		return nil, res, errors.New("GitHub does not show this pull request to this login")
	}
	r := data.Resource
	d := domain.PullDetail{URL: address, Text: r.Body, Patches: map[string]string{}}
	var commits []domain.Commit
	for i := len(r.All.Nodes) - 1; i >= 0; i-- { // the newest first
		c := r.All.Nodes[i].Commit
		one := domain.Commit{Hash: c.Oid, Subject: domain.OthersText(c.MessageHeadline), Merge: c.Parents.TotalCount > 1}
		one.At, _ = time.Parse(time.RFC3339, c.CommittedDate)
		if len(c.Authors.Nodes) > 0 {
			one.Author = domain.OthersText(c.Authors.Nodes[0].Name)
			if u := c.Authors.Nodes[0].User; u != nil && u.Login != "" {
				one.Author = u.Login
			}
		}
		commits = append(commits, one)
	}
	var left []string
	if r.All.TotalCount > len(commits) {
		left = append(left, fmt.Sprintf("the newest %d of %d commits", len(commits), r.All.TotalCount))
	}
	source := domain.FileSource{Kind: domain.FilesPull, ID: address}
	d.Commits = domain.NewCommitList(source.Name(), commits, r.All.TotalCount, left)
	if len(r.Last.Nodes) > 0 && r.Last.Nodes[0].Commit.StatusCheckRollup != nil {
		for _, c := range r.Last.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes {
			check := domain.PullCheck{Name: domain.OthersText(c.Name + c.Context), URL: c.DetailsURL + c.TargetURL}
			check.State, check.Note = checkState(c.Typename == "CheckRun", c.Status, c.Conclusion, c.State)
			d.Checks = append(d.Checks, check)
		}
	}
	d.Comments = comments(r.Reviews.Nodes, r.Comments.Nodes)
	for _, t := range r.ReviewThreads.Nodes {
		if len(t.Comments.Nodes) == 0 {
			continue
		}
		first := t.Comments.Nodes[0]
		c := domain.PullComment{Who: first.Author.Login, Kind: "line", Path: t.Path, Line: t.Line, Text: cut(first.Body), Replies: t.Comments.TotalCount - 1, Resolved: t.IsResolved}
		c.At, _ = time.Parse(time.RFC3339, first.CreatedAt)
		d.Comments = append(d.Comments, c)
	}
	files, more, err := s.files(ctx, token, path, d.Patches)
	if err != nil {
		return nil, res, err
	}
	res.Used += more
	left = nil
	if r.ChangedFiles > len(files) {
		left = append(left, fmt.Sprintf("the first %d of %d files", len(files), r.ChangedFiles))
	}
	d.Files = domain.NewFileList(source, files, r.ChangedFiles, left)
	body, err := json.Marshal(d)
	return body, res, err
}

// commit reads the files that one commit of a pull request changed.
func (s *Source) commit(ctx context.Context, token, address, path, hash string) ([]byte, watch.Result, error) {
	res := watch.Result{Used: 1}
	var got struct{ Files []changedFile }
	repo := path[:strings.Index(path, "/pulls/")]
	if err := s.get(ctx, token, repo+"/commits/"+url.PathEscape(hash), &got); err != nil {
		return nil, res, err
	}
	d := domain.PullDetail{URL: address + "#" + hash, Patches: map[string]string{}}
	var files []domain.ChangedFile
	for _, f := range got.Files {
		files = append(files, f.file(d.Patches))
	}
	d.Files = domain.NewFileList(domain.FileSource{Kind: domain.FilesCommit, ID: hash}, files, len(files), nil)
	body, err := json.Marshal(d)
	return body, res, err
}

// pullPath is the part of GitHub's own address of a pull request that its other door takes.
func pullPath(address string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil {
		return "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" {
		return "", false
	}
	return "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/pulls/" + url.PathEscape(parts[3]), true
}

func checkState(run bool, status, conclusion, state string) (string, string) {
	if run && status != "COMPLETED" {
		return domain.CheckRunning, ""
	}
	switch conclusion + state {
	case "SUCCESS":
		return domain.CheckPassed, ""
	case "SKIPPED", "NEUTRAL":
		return domain.CheckSkipped, ""
	case "PENDING", "EXPECTED":
		return domain.CheckRunning, ""
	}
	return domain.CheckFailed, strings.ToLower(strings.ReplaceAll(conclusion+state, "_", " "))
}

// comments are the reviews that say something and the comments below the pull request.
func comments(reviews, below []said) (out []domain.PullComment) {
	for _, r := range reviews {
		state := map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "changes asked"}[r.State]
		if state == "" && strings.TrimSpace(r.Body) == "" {
			continue // only the frame of comments on lines
		}
		c := domain.PullComment{Who: r.Author.Login, Kind: "review", State: state, Text: cut(r.Body)}
		c.At, _ = time.Parse(time.RFC3339, r.SubmittedAt)
		out = append(out, c)
	}
	for _, b := range below {
		c := domain.PullComment{Who: b.Author.Login, Kind: "comment", Text: cut(b.Body)}
		c.At, _ = time.Parse(time.RFC3339, b.CreatedAt)
		out = append(out, c)
	}
	return out
}

func cut(text string) string {
	if len(text) > commentMost {
		text = strings.ToValidUTF8(text[:commentMost], "") + " …"
	}
	return text
}

// files reads the files of a pull request with their changes. It returns how many calls it made.
func (s *Source) files(ctx context.Context, token, path string, patches map[string]string) (out []domain.ChangedFile, calls int, err error) {
	for page := 1; page <= filePages; page++ {
		var got []changedFile
		calls++
		if err := s.get(ctx, token, fmt.Sprintf("%s/files?per_page=100&page=%d", path, page), &got); err != nil {
			return nil, calls, err
		}
		for _, f := range got {
			out = append(out, f.file(patches))
		}
		if len(got) < 100 {
			break
		}
	}
	return out, calls, nil
}

// changedFile is a file as GitHub's other door gives it.
type changedFile struct {
	Filename, Status, Patch string
	Previous                string `json:"previous_filename"`
	Additions, Deletions    int
}

// file is the file as every list shows it. Its patch goes to patches, cut when it is long.
func (f changedFile) file(patches map[string]string) domain.ChangedFile {
	file := domain.ChangedFile{Path: f.Filename, Added: f.Additions, Removed: f.Deletions, Letter: domain.LetterModified}
	switch f.Status {
	case "added":
		file.Letter = domain.LetterAdded
	case "removed":
		file.Letter = domain.LetterDeleted
	case "renamed":
		file.Letter, file.OldPath = domain.LetterRenamed, f.Previous
	}
	if f.Patch == "" && f.Additions+f.Deletions == 0 && f.Status != "renamed" {
		file.Uncounted = "binary"
	}
	if lines := strings.SplitAfter(f.Patch, "\n"); len(lines) > patchMost {
		f.Patch = strings.Join(lines[:patchMost], "")
	}
	if f.Patch != "" {
		patches[f.Filename] = f.Patch
	}
	return file
}

// get asks GitHub's other door for one page. The token is only in the header of this request.
func (s *Source) get(ctx context.Context, token, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.restBaseURL(ctx)+path, nil)
	if err != nil {
		return errors.New("could not ask GitHub")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "bright")
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("GitHub did not answer in time")
		}
		return errors.New("GitHub could not be reached: no network, or it is down")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return watch.Refusal("GitHub does not take this login any more (gh auth login)")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return errors.New("over GitHub's limit of calls: it reads again when the limit is back")
	case resp.StatusCode == http.StatusNotFound:
		return errors.New("GitHub does not show this pull request to this login")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub answered with an error (%d)", resp.StatusCode)
	}
	if json.NewDecoder(resp.Body).Decode(into) != nil {
		return errors.New("GitHub's answer could not be read")
	}
	return nil
}
