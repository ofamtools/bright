package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// dispatchCommit answers questions about ranges of commits. It only reads.
func (d *Dispatcher) dispatchCommit(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, fmt.Errorf("%s: store is nil", actionID)
	}
	w, err := d.workplaceOf(ctx, args, false)
	if err != nil {
		return Result{}, err
	}
	graph, err := d.graphs.Read(ctx, w.repoRecord().ID)
	if err != nil {
		return Result{}, err
	}
	if actionID == "commit.compare" {
		return d.compareBranch(ctx, actionID, args, graph, w.folder())
	}
	branch := graph.Folder(w.folder()).Branch
	head, err := graph.Resolve("HEAD", w.folder())
	if err != nil {
		return Result{}, err
	}
	to, err := graph.Point(cmp.Or(strArg(args, "to"), "HEAD"), branch, head, w.folder())
	if err != nil {
		return Result{}, err
	}
	// The fork point and the remote belong to the branch at the other end.
	if name := strArg(args, "to"); name != "" && name != "HEAD" {
		branch = name
	}
	from, err := graph.Point(cmp.Or(strArg(args, "from"), domain.PointFork), branch, to, w.folder())
	if err != nil {
		return Result{}, err
	}
	r := graph.Range(from, to)
	limit := 200
	if _, ok := args["limit"]; ok {
		limit = intArg(args, "limit")
	}
	list := graph.List(r, limit)
	message := fmt.Sprintf("%d commits, from %s to %s", list.Count, graph.Commit(from).Short(), graph.Commit(to).Short())
	return Result{ActionID: actionID, Message: message, Data: commitRange{CommitList: list, From: graph.Commit(from), To: graph.Commit(to), Other: r.Other}}, nil
}

// commitRange is the answer of commit.list.
type commitRange struct {
	From  domain.Commit `json:"from"` // not in the list
	To    domain.Commit `json:"to"`
	Other int           `json:"otherSide"` // how many commits From has and To lacks
	domain.CommitList
}

// Table is the answer for reading.
func (c commitRange) Table() string {
	now := time.Now()
	rows := make([][]string, len(c.Commits))
	for i, commit := range c.Commits {
		where := ""
		if commit.OnlyHere {
			where = "only on this Mac"
		}
		rows[i] = []string{commit.Short(), short(commit.Subject, 72), commit.Author, domain.ShortAge(now.Sub(commit.At)), where, strings.Join(commit.Names, " ")}
	}
	out := columns(rows)
	if c.Other > 0 {
		out += fmt.Sprintf("The other side has %d commits that are not here.\n", c.Other)
	}
	for _, left := range c.LeftOut {
		out += "Not complete: " + left + "\n"
	}
	return out + "Files: " + c.Source + "\n"
}

// branchCompared is the answer of commit.compare.
type branchCompared struct {
	Branch  string          `json:"branch,omitempty"`
	Head    domain.Commit   `json:"head"`
	Rows    []comparisonRow `json:"comparisons"`
	LeftOut []string        `json:"leftOut,omitempty"`
}

type comparisonRow struct {
	Name    string        `json:"name"`
	Point   domain.Commit `json:"point"`
	Commits int           `json:"commits"`
	Source  string        `json:"source"` // for commit.list and changed_file.list
}

// Table is the answer for reading.
func (c branchCompared) Table() string {
	rows := make([][]string, len(c.Rows))
	for i, r := range c.Rows {
		rows[i] = []string{r.Name, strconv.Itoa(r.Commits), r.Point.Short(), short(r.Point.Subject, 60)}
	}
	return columns(rows)
}

func (d *Dispatcher) compareBranch(ctx context.Context, actionID string, args map[string]any, graph *domain.CommitGraph, folder string) (Result, error) {
	branch := cmp.Or(strArg(args, "branch"), graph.Folder(folder).Branch)
	head, err := graph.Resolve(cmp.Or(branch, "HEAD"), folder)
	if err != nil {
		return Result{}, err
	}
	setting := ""
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.BranchesComparisonsSetting}); err == nil {
		setting = rec.StringProp("value")
	}
	out := branchCompared{Branch: branch, Head: graph.Commit(head), LeftOut: graph.LeftOut()}
	for _, c := range domain.ParseComparisons(setting) {
		r, ok := graph.Compare(c, branch, head)
		if !ok {
			continue // for example a repo without a remote
		}
		point := r.From
		if c.Other {
			point = r.To
		}
		out.Rows = append(out.Rows, comparisonRow{Name: c.Name(), Point: graph.Commit(point), Commits: len(r.Commits), Source: graph.SourceOf(r)})
	}
	return Result{ActionID: actionID, Message: cmp.Or(branch, "HEAD") + " at " + out.Head.Short(), Data: out}, nil
}
