package release

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// doing is for somebody who asks for a change of the records and gets the error.
func (b *Book) doing(ctx context.Context, do func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, writeLimit)
	defer cancel()
	return b.holding(ctx, do)
}

// Open makes a release that nobody works on yet. The next run of the queue goes on with it.
func (b *Book) Open(ctx context.Context, repoID, queueID, version, summary string) (rel domain.Record, err error) {
	err = b.doing(ctx, func(ctx context.Context) error {
		if queueID != "" {
			q, err := b.store.Get(ctx, domain.Ref{Kind: "queue", ID: queueID})
			if err != nil {
				return err
			}
			if repoID == "" {
				repoID = q.StringProp("repoId")
			}
		}
		if repoID == "" {
			return errors.New("say for which repo, or for which queue of a repo")
		}
		all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"repoId": repoID}})
		if err != nil {
			return err
		}
		for _, other := range all {
			if queueID != "" && domain.ReleaseOpen(other) && other.StringProp("queueId") == queueID {
				return fmt.Errorf("%q of this queue is not out yet, and a queue makes one release after the other", other.Title())
			}
			if version != "" && other.StringProp("version") == version && other.StringProp("state") != domain.ReleaseGivenUp {
				return fmt.Errorf("there is a release %s of this repo already", version)
			}
		}
		props := words{version: version, summary: summary}.wrote()
		props["state"], props["repoId"], props["queueId"], props["tries"], props["madeBy"] = domain.ReleasePlanned, repoID, queueID, 0, "by_hand"
		rel, err = b.store.Create(ctx, kindRelease, "", withoutEmpty(props))
		return err
	})
	return rel, err
}

// AddPart puts a branch, or an entry of a queue, into a try of a release. links are the properties of
// the part that link to a record.
func (b *Book) AddPart(ctx context.Context, releaseID, entryID, branch, commit string, try int, links map[string]string) (part domain.Record, err error) {
	err = b.doing(ctx, func(ctx context.Context) error {
		rel, err := b.release(ctx, releaseID)
		if err != nil {
			return err
		}
		props := map[string]any{"title": branch, "branch": branch, "commit": commit, "outcome": domain.PartTaken, "releaseId": rel.ID}
		if entryID != "" {
			e, err := b.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: entryID})
			if err != nil {
				return err
			}
			props["entryId"], props["title"] = e.ID, e.Title()
			for name, from := range map[string]string{"branch": "branch", "commit": "readyCommit", "taskId": "taskId", "laneId": "laneId", "paneId": "paneId"} {
				if props[name] == nil || props[name] == "" {
					props[name] = e.StringProp(from)
				}
			}
		}
		for name, id := range links {
			if id != "" {
				props[name] = id
			}
		}
		if props["branch"] == "" && entryID == "" && len(withoutEmpty(asAny(links))) == 0 {
			return errors.New("say what goes in: a branch, an entry of a queue, or a record it is about")
		}
		if try <= 0 {
			try = max(1, rel.IntProp("tries"))
		}
		props["try"] = try
		if err := b.linkNew(ctx, props); err != nil {
			return err
		}
		part, err = b.store.Create(ctx, kindPart, "", withoutEmpty(props))
		return err
	})
	return part, err
}

func asAny(in map[string]string) map[string]any {
	out := map[string]any{}
	for name, value := range in {
		out[name] = value
	}
	return out
}

// DropPart takes a part out of its release.
func (b *Book) DropPart(ctx context.Context, partID string) error {
	return b.doing(ctx, func(ctx context.Context) error {
		return b.store.Delete(ctx, domain.Ref{Kind: kindPart, ID: partID})
	})
}

// SetOutcome says what became of a part.
func (b *Book) SetOutcome(ctx context.Context, partID, outcome, reason string) (part domain.Record, err error) {
	if !slices.Contains(domain.PartOutcomes(), outcome) {
		return part, fmt.Errorf("an outcome is one of %s", strings.Join(domain.PartOutcomes(), ", "))
	}
	err = b.doing(ctx, func(ctx context.Context) error {
		part, err = b.store.Patch(ctx, domain.Ref{Kind: kindPart, ID: partID}, map[string]any{"outcome": outcome, "reason": reason})
		return err
	})
	return part, err
}

// TakeTag makes the release of a tag that is there already, or gives the one that has it.
func (b *Book) TakeTag(ctx context.Context, repoID, tag string) (rel domain.Record, err error) {
	err = b.doing(ctx, func(ctx context.Context) error {
		tags, readable, err := b.tagsOf(ctx, repoID)
		if err != nil {
			return err
		}
		t, ok := tags[tag]
		if !readable || !ok {
			return fmt.Errorf("there is no tag %q in that repo that looks like a version", tag)
		}
		rel, err = b.takeTag(ctx, repoID, t.Name, t.Commit, t.Title, "tag", t.Date)
		return err
	})
	return rel, err
}

// GiveUp closes a release that does not come out. The next one can have its number.
func (b *Book) GiveUp(ctx context.Context, releaseID, reason string) (rel domain.Record, err error) {
	err = b.doing(ctx, func(ctx context.Context) error {
		rel, err = b.store.PatchIf(ctx, domain.Ref{Kind: kindRelease, ID: releaseID}, map[string]any{"state": domain.ReleaseGivenUp, "reason": reason}, func(now domain.Record) error {
			switch now.StringProp("state") {
			case domain.ReleaseOut:
				return fmt.Errorf("%q is out, so it cannot be given up", now.Title())
			case domain.ReleaseAtWork:
				return fmt.Errorf("a run is making %q: stop that first", now.Title())
			}
			return nil
		})
		return err
	})
	return rel, err
}

// Has is a release that has something, and what became of it in the last try with it.
type Has struct {
	Release string `json:"release"` // its title
	State   string `json:"state"`
	Try     int    `json:"try,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Reason  string `json:"reason,omitempty"`
	ID      string `json:"id"`
}

// partProps are the properties by which a part knows a record of a noun.
var partProps = map[string]string{
	"task": "taskId", "lane": "laneId", "pane": "paneId", "worktree": "worktreeId", "run": "runId", "queue_entry": "entryId",
}

// Which are the releases that a record was in, the newest first.
func (b *Book) Which(ctx context.Context, ref domain.Ref) ([]Has, error) {
	rec, err := b.store.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	found := map[string]domain.Record{} // the last part, by release
	if id := rec.StringProp("releaseId"); id != "" {
		found[id] = domain.Record{}
	}
	if prop := partProps[ref.Kind]; prop != "" {
		parts, err := b.store.List(ctx, domain.Query{Kind: kindPart, IncludeArchived: true, Filters: map[string]string{prop: ref.ID}})
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			if id := p.StringProp("releaseId"); p.IntProp("try") > found[id].IntProp("try") {
				found[id] = p
			}
		}
	}
	links, err := b.store.Related(ctx, ref, bringsEdge)
	if err != nil {
		return nil, err
	}
	for _, link := range links {
		if link.From.Kind == kindRelease {
			found[link.From.ID] = domain.Record{}
		}
	}
	var releases []domain.Record
	for id := range maps.Keys(found) {
		rel, err := b.release(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		releases = append(releases, rel)
	}
	slices.SortFunc(releases, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	var out []Has
	for _, rel := range releases {
		p := found[rel.ID]
		out = append(out, Has{rel.Title(), rel.StringProp("state"), p.IntProp("try"), p.StringProp("outcome"), p.StringProp("reason"), rel.ID})
	}
	return out, nil
}

// QueueOf is the queue that makes a release, or the only one that makes any.
func (b *Book) QueueOf(ctx context.Context, releaseID string) (string, error) {
	if releaseID != "" {
		rel, err := b.release(ctx, releaseID)
		if err != nil {
			return "", err
		}
		if id := rel.StringProp("queueId"); id != "" && domain.ReleaseOpen(rel) {
			return id, nil
		}
		return "", fmt.Errorf("no queue is going to make %q", rel.Title())
	}
	queues, err := b.queuesWithReleases(ctx)
	if err != nil {
		return "", err
	}
	if len(queues) != 1 {
		return "", fmt.Errorf("%d queues make releases: name one with queueId", len(queues))
	}
	return queues[0].ID, nil
}
