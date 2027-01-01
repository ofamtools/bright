package store

import (
	"cmp"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// What the owner takes out of a pipeline that came with Mabuchii, or deletes, is not there again
// after the next start.
func TestWhatTheOwnerTookOutStaysOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bright.db")
	s := startMabuchii(t, path)
	seven, quick := domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"}, domain.Ref{Kind: "pipeline", ID: "pipe-delegate"}
	last, gone, loose := domain.Ref{Kind: "step", ID: "step-tdd-s7-land"}, domain.Ref{Kind: "step", ID: "step-tdd-s6-review"}, domain.Ref{Kind: "step", ID: "step-pr-create"}
	if n := len(linkedSteps(t, s, seven)); n != 7 {
		t.Fatalf("it comes with %d steps", n)
	}
	for _, err := range []error{
		s.Unrelate(ctx, seven, "has_step", last), s.Delete(ctx, gone), s.Delete(ctx, quick), s.Delete(ctx, loose),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = startMabuchii(t, path)
	if steps := linkedSteps(t, s, seven); len(steps) != 5 {
		t.Errorf("two of seven steps were taken out, and after a start it has %v", steps)
	}
	for _, ref := range []domain.Ref{gone, quick, loose} {
		if _, err := s.Get(ctx, ref); err == nil {
			t.Errorf("%s was deleted, and is back", ref)
		}
	}
	if _, err := s.Get(ctx, last); err != nil {
		t.Errorf("a step that was only taken out is still there: %v", err)
	}
}

func TestSeedReviewerPromptsEnforceConstitutionalLawsAndOwnership(t *testing.T) {
	ctx := context.Background()
	s := startMabuchii(t, filepath.Join(t.TempDir(), "reviewer-prompts.db"))
	reviewSteps := []string{
		"step-tdd-s6-review",
		"step-bug-fix-verdict",
		"step-pr-review-findings",
		"step-pr-review-feedback",
		"step-feature-spec-review",
		"step-arena-reviewers",
		"step-arena-synthesis",
	}
	for _, id := range reviewSteps {
		rec, err := s.Get(ctx, domain.Ref{Kind: "step", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		prompt := rec.StringProp("prompt")
		for _, want := range []string{"Constitutional Law", "3-Bucket", "o-family", "REVISE"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("step %s prompt missing %q:\n%s", id, want, prompt)
			}
		}
	}
}

// A database of v0.3.122, made with that program. Its owner changed a prompt, moved a step up, took
// one out, deleted a pipeline and a loose step for good, and did not start Mabuchii again. Of the
// own pipeline "mine" the step "two" was linked and taken out, and "three" only names it in pipelineId.
func TestAnOldDatabaseKeepsWhatIsInIt(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "bright.db")
	packed, err := os.Open("testdata/bright-v0.3.122.db.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer packed.Close()
	unpacked, err := gzip.NewReader(packed)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(unpacked)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seven, mine := domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"}, domain.Ref{Kind: "pipeline", ID: "mine"}
	before, sevenBefore := allRecords(t, s), linkedSteps(t, s, seven)
	s.Close()
	// Only these newer pipelines and their steps should appear. In particular,
	// the deleted starter pipeline and loose step must stay deleted.
	additions := map[string][]string{
		"pipe-bug-fix":      {"step-bug-fix-repro", "step-bug-fix-cause", "step-bug-fix-fix", "step-bug-fix-tests", "step-bug-fix-verdict"},
		"pipe-pr-review":    {"step-pr-review-scope", "step-pr-review-findings", "step-pr-review-feedback"},
		"pipe-feature-spec": {"step-feature-spec-research", "step-feature-spec-spec", "step-feature-spec-review"},
		"pipe-hygiene":      {"step-hygiene-inventory", "step-hygiene-violations", "step-hygiene-remediation"},
		"pipe-arena":        {"step-arena-reviewers", "step-arena-synthesis"},
		"pipe-docs":         {"step-docs-changes", "step-docs-edits", "step-docs-verification"},
	}
	builtin := map[string]string{}
	for _, v := range catalog.BuiltinViews() {
		builtin[v.ID] = v.Mark()
	}
	builtinBindings := allBuiltinBindings()
	builtinModes := allBuiltinModes()
	var afterStart1 map[domain.Ref]domain.Record
	var eventSeqStart1 int64
	for start := 1; start <= 2; start++ {
		s = startMabuchii(t, path)
		after := allRecords(t, s)
		latestEvents, err := s.Events(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		var latestSeq int64
		if len(latestEvents) > 0 {
			latestSeq = latestEvents[0].Seq
		}
		if start == 1 {
			afterStart1 = after
			eventSeqStart1 = latestSeq
		} else {
			if latestSeq != eventSeqStart1 {
				t.Errorf("start 2 was not idempotent: latest event seq %d != start 1 seq %d", latestSeq, eventSeqStart1)
			}
			if len(after) != len(afterStart1) {
				t.Errorf("start 2 record count %d != start 1 count %d", len(after), len(afterStart1))
			}
			for ref, rec1 := range afterStart1 {
				if rec2, ok := after[ref]; !ok || rec1.Epoch != rec2.Epoch || !reflect.DeepEqual(rec1.Props, rec2.Props) {
					t.Errorf("start 2 changed %s (epoch %d -> %d)", ref, rec1.Epoch, rec2.Epoch)
				}
			}
		}
		expected := map[domain.Ref]bool{
			{Kind: "tag", ID: "tag-agy"}:         true,
			{Kind: "tag", ID: "tag-neon"}:        true,
			{Kind: "tag", ID: "tag-ask"}:         true,
			{Kind: "tag", ID: "tag-ask-small"}:   true,
			{Kind: "tag", ID: "tag-ask-medium"}:  true,
			{Kind: "tag", ID: "tag-ask-large"}:   true,
			{Kind: "tag", ID: "tag-agent"}:       true,
			{Kind: "tag", ID: "tag-task"}:        true,
			{Kind: "tag", ID: "tag-handoff"}:     true,
			{Kind: "tag", ID: "tag-config"}:      true,
			{Kind: "tag", ID: "tag-edit"}:        true,
			{Kind: "tag", ID: "tag-idle"}:        true,
			{Kind: "tag", ID: "tag-queue-idle"}:  true,
			{Kind: "tag", ID: "tag-ready"}:       true,
			{Kind: "tag", ID: "tag-queue-ready"}: true,
			{Kind: "queue", ID: "queue-idle"}:    true,
			{Kind: "queue", ID: "queue-ready"}:   true,
		}
		for id, want := range additions {
			pipe := domain.Ref{Kind: "pipeline", ID: id}
			if got := linkedSteps(t, s, pipe); !slices.Equal(got, want) {
				t.Errorf("start %d: %s has steps %v, want %v", start, pipe, got, want)
			}
			expected[pipe] = true
			for _, step := range want {
				expected[domain.Ref{Kind: "step", ID: step}] = true
			}
		}
		for ref := range expected {
			if _, ok := after[ref]; !ok {
				t.Errorf("start %d: missing %s", start, ref)
			}
		}
		for ref, old := range before {
			now, there := after[ref]
			if ref.Kind == "noun" { // a new version adds fields to nouns
				continue
			}
			// A view that nobody edited gets the parts that a new version adds to it.
			if ref.Kind == "view" && there && catalog.ViewMark(old.Props) == old.StringProp("seeded") {
				continue
			}
			if ref.Kind == "setting" && ref.ID == "ui.dot_scroll_margin" {
				if there {
					t.Errorf("start %d: legacy setting %s should be removed", start, ref)
				}
				continue
			}
			// A new version says more about a program, and explains a setting in other words. What stood there stays.
			if ref.Kind == "harness" || ref.Kind == "setting" {
				for name, was := range old.Props {
					if ref.Kind == "setting" && name == "category" && now.Props[name] == allSettings()[ref.ID][name] {
						continue // it went to its place in the ten groups
					}
					if !reflect.DeepEqual(was, now.Props[name]) && (ref.Kind != "setting" || name != "description") {
						t.Errorf("start %d: %s has another %s", start, ref, name)
					}
				}
				continue
			}
			// A view that came with Mabuchii and that nobody edited follows the new version (see seedViews).
			if ref.Kind == "view" && old.BoolProp("builtin") && catalog.ViewMark(old.Props) == old.StringProp("seeded") {
				if want := builtin[ref.ID]; want != "" && want != old.StringProp("seeded") {
					if now.StringProp("seeded") != want || catalog.ViewMark(now.Props) != want {
						t.Errorf("start %d: %s is not the one of this version", start, ref)
					}
					continue
				}
			}
			// What the model is told about a turn is new too, where nobody wrote another text.
			if ref.ID == "prompt-summary-turn" && old.StringProp("body") == turnPromptTextOld && now.StringProp("body") == turnPromptText {
				continue
			}
			// An untouched built-in binding upgrades to this version's catalog default with a
			// matching `seeded` mark, and a retired untouched built-in binding is removed.
			if ref.Kind == "binding" && old.BoolProp("builtin") {
				if def, ok := builtinBindings[ref.ID]; ok {
					if !there || !now.BoolProp("builtin") || now.StringProp("seeded") != def.Mark() || catalog.BindingMark(now.Props) != def.Mark() {
						t.Errorf("start %d: %s did not upgrade to catalog default (there=%v seeded=%q mark=%q want=%q)", start, ref, there, now.StringProp("seeded"), catalog.BindingMark(now.Props), def.Mark())
					}
				} else if there {
					t.Errorf("start %d: retired built-in %s should be removed", start, ref)
				}
				continue
			}
			// An untouched built-in mode upgrades to this version's default with `builtin: true`
			// and a matching `seeded` mark.
			if ref.Kind == "mode" {
				if defProps, ok := builtinModes[ref.ID]; ok {
					wantMark := ModeMark(defProps)
					if !there || !now.BoolProp("builtin") || now.StringProp("seeded") != wantMark || ModeMark(now.Props) != wantMark {
						t.Errorf("start %d: %s did not upgrade to built-in default (there=%v seeded=%q mark=%q want=%q)", start, ref, there, now.StringProp("seeded"), ModeMark(now.Props), wantMark)
					}
					continue
				}
			}
			if !there || !reflect.DeepEqual(old.Props, now.Props) || !old.UpdatedAt.Equal(now.UpdatedAt) {
				t.Errorf("start %d: %s was changed or is gone", start, ref)
			}
		}
		for ref := range after {
			if _, was := before[ref]; !was && !expected[ref] && slices.Contains([]string{"pipeline", "step", "tag", "queue"}, ref.Kind) {
				t.Errorf("start %d: %s is new, or back", start, ref)
			}
		}
		if steps := linkedSteps(t, s, seven); len(steps) != 6 || !slices.Equal(steps, sevenBefore) {
			t.Errorf("start %d: the pipeline has %v, before %v", start, steps, sevenBefore)
		}
		if steps := linkedSteps(t, s, mine); !slices.Equal(steps, []string{"one", "three"}) {
			t.Errorf("start %d: mine has %v", start, steps)
		}
		s.Close()
	}
}

// A step that names its pipeline is in it at once, and one that was taken out does not come back
// when something else about it changes, or with the next start.
func TestAStepIsLinkedByTheWriteThatNamesItsPipeline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bright.db")
	s := startMabuchii(t, path)
	laundry, dry := domain.Ref{Kind: "pipeline", ID: "laundry"}, domain.Ref{Kind: "step", ID: "dry"}
	if _, err := s.Create(ctx, "step", "wash", map[string]any{"name": "Wash", "pipelineId": laundry.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "step", dry.ID, map[string]any{"name": "Dry"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Patch(ctx, dry, map[string]any{"pipelineId": laundry.ID}); err != nil {
		t.Fatal(err)
	}
	if steps := linkedSteps(t, s, laundry); !slices.Equal(steps, []string{"wash", "dry"}) {
		t.Fatalf("after the writes: %v", steps)
	}
	if err := s.Unrelate(ctx, laundry, "has_step", dry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Patch(ctx, dry, map[string]any{"name": "Dry it"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = startMabuchii(t, path)
	if steps := linkedSteps(t, s, laundry); !slices.Equal(steps, []string{"wash"}) {
		t.Errorf("dry was taken out, and there is %v", steps)
	}
}

func TestAPipelineFileSaysWhatIsWrong(t *testing.T) {
	for raw, want := range map[string]string{
		`{"pipelines": [{"title": "Laundry"}]}`: `pipeline "Laundry" has no id`,
		`{"steps": [{"id": "wash", "name": "Wash"}], "pipelines": [{"id": "p", "steps": [{"id": "wash", "name": "Rinse"}]}]}`: `"wash" is described twice`,
		`{"pipelines": [{"id": "p", "steps": [{"id": "wash", "name": "Wash"}, {"id": "wash"}]}]}`:                             `"wash" is in "p" twice`,
		`{"pipelines": [{"id": "p"}, {"id": "p"}]}`:                                                                           `pipeline "p" is there twice`,
		`{"pipeline": []}`: `unknown field "pipeline"`,
		`{"nouns": [{"id": "sock"}], "pipelines": [{"id": "p", "steps": [{"id": "wash"}]}]}`: `"wash" is not described in the file`,
	} {
		s, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		f, err := ParsePipelineFile([]byte(raw))
		if err == nil {
			_, _, err = s.AddPipelineFile(context.Background(), f)
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %s", raw, err, want)
		}
		if n := len(allRecords(t, s)); n != 0 {
			t.Errorf("%s: %d records were made all the same", raw, n)
		}
		s.Close()
	}
}

func startMabuchii(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := SeedDefaults(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s
}

func allRecords(t *testing.T, s *Store) map[domain.Ref]domain.Record {
	t.Helper()
	recs, err := s.List(context.Background(), domain.Query{IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	out := map[domain.Ref]domain.Record{}
	for _, rec := range recs {
		out[rec.Ref()] = rec
	}
	return out
}

// linkedSteps is the IDs of the steps of a pipeline, in their order.
func linkedSteps(t *testing.T, s *Store, pipe domain.Ref) []string {
	t.Helper()
	rels, err := s.Related(context.Background(), pipe, "has_step")
	if err != nil {
		t.Fatal(err)
	}
	order := func(r domain.Relation) float64 { n, _ := r.Meta["order"].(float64); return n }
	slices.SortFunc(rels, func(a, b domain.Relation) int { return cmp.Compare(order(a), order(b)) })
	var out []string
	for _, r := range rels {
		if r.From == pipe {
			out = append(out, r.To.ID)
		}
	}
	return out
}
