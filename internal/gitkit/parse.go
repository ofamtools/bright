package gitkit

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// StatusEntry is one path reported by NUL-delimited git status output.
type StatusEntry struct {
	XY, Path, OrigPath                    string
	Staged, Unstaged, Untracked, Conflict bool
}

// TreeStatus summarizes a worktree's branch, upstream, and change counts.
type TreeStatus struct {
	Branch, Head, Upstream                 string
	Detached, Gone                         bool
	Ahead, Behind                          int
	Staged, Unstaged, Untracked, Conflicts int
}

func (s TreeStatus) Changed() int { return s.Staged + s.Unstaged + s.Untracked + s.Conflicts }
func (s TreeStatus) Dirty() bool  { return s.Changed() > 0 }

// SplitNUL splits NUL-delimited git output into non-empty entries while preserving whitespace.
func SplitNUL(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	return slices.DeleteFunc(strings.Split(string(data), "\x00"), func(s string) bool { return s == "" })
}

// ParseDiffNamesZ parses `git diff --name-only -z` output.
func ParseDiffNamesZ(data []byte) []string { return SplitNUL(data) }

// ParseStatusZ parses `git status --porcelain -z` (v1) output safely, including renames and spaces.
func ParseStatusZ(data []byte) ([]StatusEntry, error) {
	fields := strings.Split(string(data), "\x00")
	var out []StatusEntry
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if rec == "" || strings.HasPrefix(rec, "## ") {
			continue
		}
		if len(rec) < 4 || rec[2] != ' ' {
			return nil, fmt.Errorf("git status -z: malformed record %q", rec)
		}
		xy := rec[:2]
		e := StatusEntry{
			XY: xy, Path: rec[3:], Untracked: xy == "??",
			Conflict: strings.Contains(xy, "U") || xy == "AA" || xy == "DD",
			Staged:   xy[0] != ' ' && xy[0] != '?' && xy[0] != '!',
			Unstaged: xy[1] != ' ' && xy[1] != '?' && xy[1] != '!',
		}
		if strings.ContainsAny(xy, "RC") && i+1 < len(fields) {
			i++
			e.OrigPath = fields[i]
		}
		out = append(out, e)
	}
	return out, nil
}

// ParseStatusV2Z parses `git status --porcelain=v2 -z --branch` output into TreeStatus and entries.
func ParseStatusV2Z(data []byte) (TreeStatus, []StatusEntry, error) {
	var s TreeStatus
	var entries []StatusEntry
	upstream, fields := false, strings.Split(string(data), "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if rec == "" {
			continue
		}
		if h, ok := strings.CutPrefix(rec, "# "); ok {
			key, val, _ := strings.Cut(h, " ")
			switch key {
			case "branch.oid":
				if val != "(initial)" {
					s.Head = val[:min(len(val), 12)]
				}
			case "branch.head":
				if s.Detached = val == "(detached)"; !s.Detached {
					s.Branch = val
				}
			case "branch.upstream":
				s.Upstream, upstream = val, true
			case "branch.ab":
				a, b, _ := strings.Cut(val, " ")
				s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(a, "+"))
				s.Behind, _ = strconv.Atoi(strings.TrimPrefix(b, "-"))
				upstream = false
			}
			continue
		}
		switch rec[0] {
		case '?':
			if len(rec) < 3 {
				return s, nil, fmt.Errorf("git status v2: short record %q", rec)
			}
			s.Untracked++
			entries = append(entries, StatusEntry{XY: "??", Path: rec[2:], Untracked: true})
		case '!':
		case 'u':
			parts := strings.SplitN(rec, " ", 11)
			if len(parts) < 11 {
				return s, nil, fmt.Errorf("git status v2: short conflict %q", rec)
			}
			s.Conflicts++
			entries = append(entries, StatusEntry{XY: parts[1], Path: parts[10], Conflict: true})
		case '1', '2':
			need := 9 + int(rec[0]-'1')
			parts := strings.SplitN(rec, " ", need)
			if len(parts) < need || len(parts[1]) < 2 {
				return s, nil, fmt.Errorf("git status v2: short record %q", rec)
			}
			e := StatusEntry{XY: parts[1], Path: parts[need-1], Staged: parts[1][0] != '.', Unstaged: parts[1][1] != '.'}
			if e.Staged {
				s.Staged++
			}
			if e.Unstaged {
				s.Unstaged++
			}
			if rec[0] == '2' && i+1 < len(fields) {
				i++
				e.OrigPath = fields[i]
			}
			entries = append(entries, e)
		default:
			return s, nil, fmt.Errorf("git status v2: unknown record %q", rec)
		}
	}
	s.Gone = upstream
	return s, entries, nil
}

// StatusZ runs `git status --porcelain -z` with optional extra flags and parses the entries.
func (r *Runner) StatusZ(ctx context.Context, dir string, extraArgs ...string) ([]StatusEntry, error) {
	res, err := r.Run(ctx, dir, append([]string{"status", "--porcelain", "-z"}, extraArgs...)...)
	if err != nil {
		return nil, err
	}
	return ParseStatusZ(res.Stdout)
}

// DiffNamesZ runs `git diff --name-only -z` with optional extra flags/revisions and parses paths.
func (r *Runner) DiffNamesZ(ctx context.Context, dir string, extraArgs ...string) ([]string, error) {
	res, err := r.Run(ctx, dir, append([]string{"diff", "--name-only", "-z"}, extraArgs...)...)
	return ParseDiffNamesZ(res.Stdout), err
}
