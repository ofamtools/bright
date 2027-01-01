package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"

	"github.com/mattn/go-runewidth"
)

func writeWarnings(w io.Writer, warnings []string) {
	for _, msg := range warnings {
		if strings.TrimSpace(msg) != "" {
			fmt.Fprintf(w, "warning: %s\n", msg)
		}
	}
}

func writeResult(w io.Writer, res dispatch.Result, asJSON bool) error {
	if asJSON {
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}
	if recs, ok := res.Data.([]domain.Record); ok {
		for _, rec := range recs {
			fmt.Fprintf(w, "%-16s %-14s %-12s %s\n", rec.ID, rec.Kind, cmp.Or(rec.StringProp("status"), rec.StringProp("state")), rec.Title())
		}
		fmt.Fprintf(w, "\n%s\n", res.Message)
		writeWarnings(w, res.Warnings)
		return nil
	}
	if rec, ok := res.Data.(domain.Record); ok {
		fmt.Fprintf(w, "%s  %s\n", rec.Ref(), rec.Title())
		writeWarnings(w, res.Warnings)
		return nil
	}
	if table, ok := res.Data.(interface{ Table() string }); ok {
		fmt.Fprintln(w, table.Table())
	} else if table, ok := formatDataTable(res.Data); ok && table != "" {
		fmt.Fprintln(w, table)
	}
	if _, err := fmt.Fprintln(w, res.Message); err != nil {
		return err
	}
	writeWarnings(w, res.Warnings)
	return nil
}

func formatDataTable(data any) (string, bool) {
	switch v := data.(type) {
	case []catalog.ActionSpec:
		return formatActionSpecs(v), true
	case []catalog.DefaultBinding:
		return formatBindings(v), true
	case []domain.NounSchema:
		return formatNounSchemas(v), true
	case []domain.Relation:
		return formatRelations(v), true
	case []mux.PaneInfo:
		return formatPaneInfos(v), true
	case []domain.Subagent:
		return formatSubagents(v), true
	case []domain.DotSpec:
		return formatDotSpecs(v), true
	case []domain.PageRow:
		return formatPageRows(v), true
	case domain.AudioView:
		return formatAudioView(v), true
	case store.ConnectedGraph:
		return formatConnectedGraph(v), true
	case *store.ConnectedGraph:
		if v == nil {
			return "", true
		}
		return formatConnectedGraph(*v), true
	case []map[string]any:
		return formatMapSlice(v), true
	case map[string]any:
		if dots, ok := v["dots"].([]domain.DotSpec); ok {
			return formatDotSpecs(dots), true
		}
		if tasks, ok := v["tasks"].([]domain.Record); ok {
			return formatTaskTree(tasks), true
		}
		return "", false
	}
	if rows, ok := extractPageRows(data); ok {
		return formatPageRows(rows), true
	}
	return "", false
}

func formatColumns(rows [][]string) string {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], runewidth.StringWidth(cell))
		}
	}
	var b strings.Builder
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			if i == len(row)-1 {
				line.WriteString(cell)
			} else {
				line.WriteString(runewidth.FillRight(cell, widths[i]))
				line.WriteString("  ")
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

func formatActionSpecs(specs []catalog.ActionSpec) string {
	if len(specs) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(specs)+1)
	rows = append(rows, []string{"ID", "COMMAND", "KEY", "MODE", "TITLE"})
	for _, spec := range specs {
		cmd := strings.TrimSpace(spec.Noun + " " + spec.Verb)
		rows = append(rows, []string{
			spec.ID,
			cmp.Or(cmd, "-"),
			cmp.Or(spec.DefaultKey, "-"),
			cmp.Or(spec.Mode, "-"),
			spec.Title,
		})
	}
	return formatColumns(rows)
}

func formatBindings(bindings []catalog.DefaultBinding) string {
	if len(bindings) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(bindings)+1)
	rows = append(rows, []string{"KEY", "MODE", "ACTION", "WHEN", "LABEL"})
	for _, b := range bindings {
		rows = append(rows, []string{
			b.Key,
			cmp.Or(b.Mode, "-"),
			b.Action,
			cmp.Or(b.When, "-"),
			b.Label,
		})
	}
	return formatColumns(rows)
}

func formatNounSchemas(schemas []domain.NounSchema) string {
	if len(schemas) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(schemas)+1)
	rows = append(rows, []string{"KIND", "ICON", "PLURAL", "PROPS", "DESCRIPTION"})
	for _, s := range schemas {
		rows = append(rows, []string{
			s.Kind,
			cmp.Or(s.Icon, "-"),
			cmp.Or(s.Plural, "-"),
			strconv.Itoa(len(s.Properties)),
			s.Description,
		})
	}
	return formatColumns(rows)
}

func formatRelations(rels []domain.Relation) string {
	if len(rels) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(rels)+1)
	rows = append(rows, []string{"FROM", "EDGE", "TO"})
	for _, rel := range rels {
		rows = append(rows, []string{
			rel.From.String(),
			cmp.Or(rel.Edge, "-"),
			rel.To.String(),
		})
	}
	return formatColumns(rows)
}

func formatPaneInfos(panes []mux.PaneInfo) string {
	if len(panes) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(panes)+1)
	rows = append(rows, []string{"ID", "STATUS", "HARNESS", "TASK", "TITLE"})
	for _, p := range panes {
		rows = append(rows, []string{
			p.ID,
			cmp.Or(p.Status, "-"),
			cmp.Or(p.Harness, "-"),
			cmp.Or(p.TaskID, "-"),
			cmp.Or(p.Title, p.Command, "-"),
		})
	}
	return formatColumns(rows)
}

func formatSubagents(list []domain.Subagent) string {
	if len(list) == 0 {
		return ""
	}
	rows := [][]string{{"PANE", "NAME", "STATE", "SINCE", "SOURCE"}}
	for _, s := range list {
		since := "-"
		if !s.Since.IsZero() {
			since = s.Since.Local().Format("2006-01-02 15:04:05")
		}
		rows = append(rows, []string{s.PaneID, cmp.Or(s.Name, s.ID), cmp.Or(string(s.State), "-"), since, cmp.Or(s.Source, "-")})
	}
	return formatColumns(rows)
}

func formatDotSpecs(dots []domain.DotSpec) string {
	if len(dots) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(dots)+1)
	rows = append(rows, []string{"REF", "EDGE", "STATUS", "LABEL"})
	for _, d := range dots {
		rows = append(rows, []string{
			d.Ref.String(),
			cmp.Or(d.Edge, "-"),
			cmp.Or(d.Status, "-"),
			cmp.Or(d.Label, "-"),
		})
	}
	return formatColumns(rows)
}

func formatPageRows(pageRows []domain.PageRow) string {
	if len(pageRows) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(pageRows)+1)
	rows = append(rows, []string{"GROUP", "ID", "KIND", "KEY", "STATE", "TITLE"})
	for _, r := range pageRows {
		var parts []string
		if r.Sign != "" {
			parts = append(parts, r.Sign)
		}
		if r.Working > 0 {
			parts = append(parts, fmt.Sprintf("%d working", r.Working))
		}
		if r.Waiting > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting", r.Waiting))
		}
		if r.New > 0 {
			parts = append(parts, fmt.Sprintf("%d new", r.New))
		}
		state := "-"
		if len(parts) > 0 {
			state = strings.Join(parts, ", ")
		}
		rows = append(rows, []string{
			cmp.Or(r.Group, "-"),
			r.ID,
			cmp.Or(r.Kind, "-"),
			cmp.Or(r.Key, "-"),
			state,
			r.Title,
		})
	}
	return formatColumns(rows)
}

func extractPageRows(data any) ([]domain.PageRow, bool) {
	if data == nil {
		return nil, false
	}
	v := reflect.ValueOf(data)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	f := v.FieldByName("Tabs")
	if !f.IsValid() || !f.CanInterface() {
		return nil, false
	}
	rows, ok := f.Interface().([]domain.PageRow)
	return rows, ok
}

func formatConnectedGraph(g store.ConnectedGraph) string {
	total := len(g.Direct) + len(g.Indirect)
	if total == 0 {
		return ""
	}
	hasIndirect := len(g.Indirect) > 0
	rows := make([][]string, 0, total+1)
	if hasIndirect {
		rows = append(rows, []string{"DEPTH", "DIR", "EDGE", "REF", "VIA", "TITLE"})
	} else {
		rows = append(rows, []string{"DEPTH", "DIR", "EDGE", "REF", "TITLE"})
	}
	appendNodes := func(depthLabel string, nodes []store.ConnectedNode) {
		for _, n := range nodes {
			if hasIndirect {
				via := "-"
				if n.ViaLabel != "" {
					via = n.ViaLabel
				} else if !n.ViaRef.IsZero() {
					via = n.ViaRef.String()
				}
				rows = append(rows, []string{
					depthLabel,
					cmp.Or(n.Direction, "-"),
					cmp.Or(n.Edge, "-"),
					n.Record.Ref().String(),
					via,
					n.Record.Title(),
				})
			} else {
				rows = append(rows, []string{
					depthLabel,
					cmp.Or(n.Direction, "-"),
					cmp.Or(n.Edge, "-"),
					n.Record.Ref().String(),
					n.Record.Title(),
				})
			}
		}
	}
	appendNodes("direct", g.Direct)
	appendNodes("indirect", g.Indirect)
	return formatColumns(rows)
}

func formatTaskTree(tasks []domain.Record) string {
	if len(tasks) == 0 {
		return ""
	}
	baseLevel := tasks[0].IntProp("level")
	if baseLevel < 1 {
		baseLevel = 1
	}
	rows := make([][]string, 0, len(tasks)+1)
	rows = append(rows, []string{"ID", "STATUS", "PRIORITY", "TITLE"})
	for i, rec := range tasks {
		indent := ""
		if i > 0 {
			lvl := rec.IntProp("level") - baseLevel
			if lvl < 1 {
				lvl = 1
			}
			indent = strings.Repeat("  ", lvl)
		}
		rows = append(rows, []string{
			rec.ID,
			cmp.Or(rec.StringProp("status"), "-"),
			cmp.Or(rec.StringProp("priority"), "-"),
			indent + rec.Title(),
		})
	}
	return formatColumns(rows)
}

func formatMapSlice(items []map[string]any) string {
	if len(items) == 0 {
		return ""
	}
	keySet := map[string]bool{}
	for _, item := range items {
		for k := range item {
			keySet[k] = true
		}
	}
	preferred := []string{"id", "ref", "kind", "name", "title", "action", "status", "state", "message", "error"}
	keys := make([]string, 0, len(keySet))
	for _, k := range preferred {
		if keySet[k] {
			keys = append(keys, k)
			delete(keySet, k)
		}
	}
	keys = append(keys, slices.Sorted(maps.Keys(keySet))...)

	header := make([]string, len(keys))
	for i, k := range keys {
		header[i] = strings.ToUpper(k)
	}
	rows := make([][]string, 0, len(items)+1)
	rows = append(rows, header)
	for _, item := range items {
		row := make([]string, len(keys))
		for i, k := range keys {
			row[i] = cmp.Or(domain.FormatValue(item[k]), "-")
		}
		rows = append(rows, row)
	}
	return formatColumns(rows)
}

// formatAudioView shows volumes, media apps, devices and dictation readiness.
func formatAudioView(v domain.AudioView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "AUDIO & MEDIA (%s)\n", cmp.Or(v.Platform, "unknown"))
	if v.Volume.Known {
		outMute := "on"
		if v.Volume.OutputMuted {
			outMute = "muted"
		}
		inMute := "on"
		if v.Volume.InputMuted {
			inMute = "muted"
		}
		fmt.Fprintf(&b, "  Output volume: %3d%% (%s)   Input volume: %3d%% (%s)\n",
			v.Volume.OutputVolume, outMute, v.Volume.InputVolume, inMute)
	}
	fmt.Fprintf(&b, "\nNOW PLAYING (%d)\n", len(v.Media))
	if len(v.Media) == 0 {
		fmt.Fprintln(&b, "  (no active media apps)")
	}
	for _, m := range v.Media {
		fmt.Fprintf(&b, "  %-16s %-9s %s\n", m.App, m.State, m.TrackLabel())
	}
	fmt.Fprintf(&b, "\nOUTPUT DEVICES (%d)\n", len(v.Outputs))
	for _, d := range v.Outputs {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Fprintf(&b, "  %s %-30s %-10s %dch %dHz\n", mark, d.Name, cmp.Or(d.Transport, "-"), d.Channels, d.SampleRate)
	}
	fmt.Fprintf(&b, "\nINPUT DEVICES (%d)\n", len(v.Inputs))
	for _, d := range v.Inputs {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Fprintf(&b, "  %s %-30s %-10s %dch %dHz\n", mark, d.Name, cmp.Or(d.Transport, "-"), d.Channels, d.SampleRate)
	}
	fmt.Fprintf(&b, "\nDICTATION\n")
	if v.Dictation.Available {
		fmt.Fprintf(&b, "  Ready: recorder=%s stt=%s model=%s\n", v.Dictation.Recorder, v.Dictation.STTBackend, cmp.Or(v.Dictation.Model, "default"))
	} else {
		fmt.Fprintf(&b, "  Setup needed: %s\n", cmp.Or(v.Dictation.SetupHint, "no recorder or STT backend detected"))
	}
	return strings.TrimRight(b.String(), "\n")
}
