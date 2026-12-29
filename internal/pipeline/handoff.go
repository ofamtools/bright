package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// TaskManifest captures full task info, properties, subtasks, and related context
// in the run manifest so every stage has zero-ambiguity task details on disk.
type TaskManifest struct {
	ID           string             `json:"id"`
	Title        string             `json:"title"`
	Status       string             `json:"status,omitempty"`
	Priority     string             `json:"priority,omitempty"`
	Level        int                `json:"level,omitempty"`
	Order        int                `json:"order,omitempty"`
	ParentID     string             `json:"parentId,omitempty"`
	ParentTitle  string             `json:"parentTitle,omitempty"`
	Harness      string             `json:"harness,omitempty"`
	Cwd          string             `json:"cwd,omitempty"`
	Notes        string             `json:"notes,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	Starred      bool               `json:"starred,omitempty"`
	CreatedAt    string             `json:"createdAt,omitempty"`
	UpdatedAt    string             `json:"updatedAt,omitempty"`
	Props        map[string]any     `json:"props,omitempty"`
	Subtasks     []TaskSubtaskEntry `json:"subtasks,omitempty"`
	SubtaskTotal int                `json:"subtaskTotal,omitempty"`
	SubtaskDone  int                `json:"subtaskDone,omitempty"`
	Related      []TaskRelatedEntry `json:"related,omitempty"`
}

// TaskSubtaskEntry captures one descendant subtask in depth-first tree order.
type TaskSubtaskEntry struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Status    string         `json:"status,omitempty"`
	Priority  string         `json:"priority,omitempty"`
	Level     int            `json:"level,omitempty"`
	Order     int            `json:"order,omitempty"`
	ParentID  string         `json:"parentId,omitempty"`
	Harness   string         `json:"harness,omitempty"`
	Cwd       string         `json:"cwd,omitempty"`
	Notes     string         `json:"notes,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
	Starred   bool           `json:"starred,omitempty"`
	CreatedAt string         `json:"createdAt,omitempty"`
	UpdatedAt string         `json:"updatedAt,omitempty"`
	Props     map[string]any `json:"props,omitempty"`
}

// TaskRelatedEntry captures one directly connected record around the root task.
type TaskRelatedEntry struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Edge      string `json:"edge"`
	Direction string `json:"direction"` // "out" or "in"
	Status    string `json:"status,omitempty"`
	Path      string `json:"path,omitempty"`
	URL       string `json:"url,omitempty"`
}

func taskTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func taskEntry(r domain.Record) TaskSubtaskEntry {
	title := r.TaskBody()
	if title == "" {
		title = r.Title()
	}
	return TaskSubtaskEntry{
		ID: r.ID, Title: title, Status: r.StringProp("status"), Priority: r.StringProp("priority"),
		Level: r.IntProp("level"), Order: r.IntProp("order"), ParentID: r.StringProp("parentId"),
		Harness: r.StringProp("harness"), Cwd: r.StringProp("cwd"), Notes: r.StringProp("notes"),
		Tags: r.Tags(), Starred: r.BoolProp("starred"), CreatedAt: taskTime(r.CreatedAt),
		UpdatedAt: taskTime(r.UpdatedAt), Props: r.Clone().Props,
	}
}

// BuildTaskManifest snapshots the task tree and its immediate context.
func BuildTaskManifest(ctx context.Context, st *store.Store, taskID string) *TaskManifest {
	if st == nil || strings.TrimSpace(taskID) == "" {
		return nil
	}
	tree, err := st.TaskTree(ctx, taskID)
	if err != nil || len(tree) == 0 {
		return nil
	}
	r := taskEntry(tree[0])
	t := &TaskManifest{
		ID: r.ID, Title: r.Title, Status: r.Status, Priority: r.Priority, Level: r.Level, Order: r.Order,
		ParentID: r.ParentID, Harness: r.Harness, Cwd: r.Cwd, Notes: r.Notes, Tags: r.Tags,
		Starred: r.Starred, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, Props: r.Props,
		SubtaskTotal: len(tree) - 1,
	}
	if r.ParentID != "" {
		if p, err := st.Get(ctx, domain.Ref{Kind: "task", ID: r.ParentID}); err == nil {
			t.ParentTitle = p.Title()
		}
	}
	descendants := make(map[string]bool)
	for _, sub := range tree[1:] {
		entry := taskEntry(sub)
		descendants[sub.ID] = true
		t.Subtasks = append(t.Subtasks, entry)
		if entry.Status == "done" {
			t.SubtaskDone++
		}
	}
	graph, err := st.ConnectedGraph(ctx, tree[0].Ref(), 1)
	if err != nil {
		return t
	}
	for _, node := range graph.Direct {
		rec := node.Record
		if rec.Kind == "run" || (rec.Kind == "task" && descendants[rec.ID]) {
			continue
		}
		t.Related = append(t.Related, TaskRelatedEntry{
			Kind: rec.Kind, ID: rec.ID, Title: rec.Title(), Edge: node.Edge, Direction: node.Direction,
			Status: cmp.Or(rec.StringProp("status"), rec.StringProp("laneStatus"), rec.StringProp("runStatus")),
			Path:   rec.StringProp("path"), URL: rec.StringProp("url"),
		})
	}
	slices.SortFunc(t.Related, func(a, b TaskRelatedEntry) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Edge, b.Edge), cmp.Compare(a.Direction, b.Direction))
	})
	return t
}

func refreshManifest(ctx context.Context, st *store.Store, m RunManifest, cwd string) RunManifest {
	if run, err := st.Get(ctx, domain.Ref{Kind: "run", ID: m.RunID}); err == nil {
		if id := run.StringProp("taskId"); id != "" && id != m.TaskID {
			m.TaskID, m.TaskTitle = id, run.StringProp("taskTitle")
		}
		m.RepoID = run.StringProp("repoId")
		m.WorktreeID = run.StringProp("worktreeId")
		m.WorktreePath = run.StringProp("worktreePath")
		m.Branch = run.StringProp("branch")
		m.AllArtifacts = ParseArtifactPaths(run.Props["artifacts"])
	}
	m.Cwd = cmp.Or(m.WorktreePath, cwd)
	m.Task = BuildTaskManifest(ctx, st, m.TaskID)
	if m.Task != nil {
		m.TaskTitle = m.Task.Title
		m.Cwd = cmp.Or(m.Cwd, m.Task.Cwd)
	}
	return m
}

func firstLineCompact(s string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return truncate(strings.TrimSpace(line), limit)
}

func writeTaskDetails(b *strings.Builder, t *TaskManifest) {
	fmt.Fprintf(b, "\n- Task: %s (%s)", t.Title, t.ID)
	var meta []string
	if t.Status != "" {
		meta = append(meta, "status: "+t.Status)
	}
	if t.Priority != "" {
		meta = append(meta, "priority: "+t.Priority)
	}
	if len(meta) > 0 {
		fmt.Fprintf(b, " [%s]", strings.Join(meta, " · "))
	}
	if t.ParentID != "" {
		parent := t.ParentID
		if t.ParentTitle != "" {
			parent = fmt.Sprintf("%s (%s)", t.ParentTitle, parent)
		}
		b.WriteString("\n- Parent task: " + parent)
	}
	if t.Cwd != "" {
		b.WriteString("\n- Task cwd: " + t.Cwd)
	}
	if t.Harness != "" {
		b.WriteString("\n- Task harness: " + t.Harness)
	}
	if len(t.Tags) > 0 {
		b.WriteString("\n- Task tags: " + strings.Join(t.Tags, ", "))
	}
	if notes := strings.TrimSpace(t.Notes); notes != "" {
		b.WriteString("\n- Task notes: " + truncate(notes, 600))
	}
	if t.SubtaskTotal > 0 {
		fmt.Fprintf(b, "\n- Subtasks (%d/%d done):", t.SubtaskDone, t.SubtaskTotal)
		for _, sub := range t.Subtasks {
			indent := strings.Repeat("  ", max(1, sub.Level-max(1, t.Level)))
			box := "[ ]"
			switch sub.Status {
			case "done":
				box = "[x]"
			case "in_progress":
				box = "[~]"
			}
			fmt.Fprintf(b, "\n%s- %s (%s) %s", indent, box, sub.ID, sub.Title)
			if sub.Priority != "" {
				fmt.Fprintf(b, " [%s]", sub.Priority)
			}
			if note := firstLineCompact(sub.Notes, 120); note != "" {
				b.WriteString(" — " + note)
			}
		}
	}
	if n := len(t.Related); n > 0 {
		fmt.Fprintf(b, "\n- Task context (%d):", n)
		for _, r := range t.Related[:min(n, 8)] {
			fmt.Fprintf(b, "\n  - [%s] %s (%s) via %s", r.Kind, r.Title, r.ID, r.Edge)
			if r.Path != "" {
				b.WriteString(" · " + r.Path)
			}
			if r.URL != "" {
				b.WriteString(" · " + r.URL)
			}
		}
		if n > 8 {
			fmt.Fprintf(b, "\n  - … +%d more in manifest.json", n-8)
		}
	}
}

// FormatHandoffPrompt renders the same snapshot supplied to the manifest writer.
func FormatHandoffPrompt(m RunManifest, manifestPath string, stepIndex int) string {
	mp := cmp.Or(manifestPath, m.ManifestPath)
	if m.Task == nil && m.TaskID == "" && m.WorktreePath == "" && len(m.AllArtifacts) == 0 && mp == "" && m.ArtifactsDir == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Prior Stage Handoff & Disk Artifacts:")
	switch {
	case m.Task != nil:
		writeTaskDetails(&b, m.Task)
	case m.TaskID != "":
		b.WriteString("\n- Task: ")
		if m.TaskTitle != "" {
			b.WriteString(m.TaskTitle + " ")
		}
		fmt.Fprintf(&b, "(%s) (task record unavailable in store)", m.TaskID)
	default:
		b.WriteString("\n- Task: (none bound)")
	}
	if m.WorktreePath != "" {
		fmt.Fprintf(&b, "\n- Active worktree: %s (branch: %s)", m.WorktreePath, m.Branch)
	}
	if mp != "" {
		b.WriteString("\n- Run manifest: " + mp)
	}
	if m.ArtifactsDir != "" {
		b.WriteString("\n- Save new artifacts in: " + m.ArtifactsDir)
	}
	for _, st := range m.Steps[:max(0, min(stepIndex, len(m.Steps)))] {
		sum := firstLineCompact(st.Summary, 160)
		if st.Status == "pending" || (st.OutputPath == "" && sum == "") {
			continue
		}
		fmt.Fprintf(&b, "\n- Prior stage %d (%s) [%s]: %s", st.Index, st.Name, st.Status, st.OutputPath)
		if st.OutputPath != "" && sum != "" {
			b.WriteString(" — ")
		}
		b.WriteString(sum)
	}
	for _, p := range m.AllArtifacts {
		b.WriteString("\n- Artifact: " + p)
	}
	return b.String()
}
