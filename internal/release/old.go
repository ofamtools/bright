package release

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/gitwork"
	"bright/internal/store"
)

var isVersion = regexp.MustCompile(`^\D{0,20}\d+\.\d+\.\d+$`)

// inOneGo is how many old releases are written before somebody else gets a turn.
const inOneGo = 10

// TakeOver writes down the releases of before, from what the runs, the tags and the program still know.
// What is not known stays empty. Doing it again changes only what is still missing, and brings back what
// was deleted. It says how many releases there are.
func (b *Book) TakeOver(ctx context.Context) (int, error) {
	ctx = store.Automatic(ctx)
	if !b.on(ctx) {
		return 0, errors.New("the records of releases are turned off, with the setting \"Releases: Keep a Record of Each\"")
	}
	if err := b.holding(ctx, b.oldTries); err != nil {
		return 0, err
	}
	if err := b.oldVersions(ctx, true); err != nil {
		return 0, err
	}
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true})
	return len(all), err
}

// oldVersions does what is not about tries: the tags, the copy in the program, and the links. again also
// brings back what somebody deleted.
func (b *Book) oldVersions(ctx context.Context, again bool) error {
	repos, own, err := b.reposWithReleases(ctx)
	if err != nil {
		return err
	}
	for _, repoID := range repos {
		if err := b.fromTags(ctx, repoID, again); err != nil {
			return err
		}
	}
	if err := b.fromProgram(ctx, own, again); err != nil {
		return err
	}
	if err := b.holding(ctx, b.linkParts); err != nil {
		return err
	}
	return b.holding(ctx, b.linkWhatIsThere)
}

// reposWithReleases are the repos of the queues that give out versions. own is the one of Bright, if it
// is among them.
func (b *Book) reposWithReleases(ctx context.Context) (ids []string, own string, err error) {
	queues, err := b.queuesWithReleases(ctx)
	if err != nil {
		return nil, "", err
	}
	for _, q := range queues {
		id := q.StringProp("repoId")
		if slices.Contains(ids, id) {
			continue
		}
		ids = append(ids, id)
		if repo, err := b.store.Get(ctx, domain.Ref{Kind: "repo", ID: id}); err == nil && isOwn(repo) {
			own = id
		}
	}
	return ids, own, nil
}

// isOwn is true for the repo of Bright itself.
func isOwn(repo domain.Record) bool {
	return sameRemote(repo.StringProp("remote"), buildinfo.Current().RepoURL)
}

// sameRemote compares git@host:owner/name.git with https://host/owner/name.
func sameRemote(a, b string) bool {
	plain := func(url string) string {
		if _, rest, ok := strings.Cut(url, "://"); ok {
			url = rest
		}
		if _, rest, ok := strings.Cut(url, "@"); ok {
			url = rest
		}
		return strings.ToLower(strings.TrimSuffix(strings.Replace(url, ":", "/", 1), ".git"))
	}
	return a != "" && plain(a) == plain(b)
}

// tagsOf are the version tags of a repo by name. readable is false when git could not be asked.
func (b *Book) tagsOf(ctx context.Context, repoID string) (tags map[string]gitwork.Tag, readable bool, err error) {
	git, err := b.gitOf(ctx, repoID)
	if err != nil || git == nil {
		return nil, false, err
	}
	all, err := git.VersionTags(ctx)
	if err != nil {
		return nil, false, err
	}
	tags = map[string]gitwork.Tag{}
	for _, t := range all {
		tags[t.Name] = t
	}
	return tags, true, nil
}

// known are the releases of a repo by their tag, or by their version while they have none. Those that
// belong to no repo yet count for the repo of Bright.
func (b *Book) known(ctx context.Context, repoID string, alsoWithout bool) (map[string]domain.Record, error) {
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true})
	if err != nil {
		return nil, err
	}
	out := map[string]domain.Record{}
	for _, rel := range all {
		of := rel.StringProp("repoId")
		if rel.StringProp("state") == domain.ReleaseOut && (of == repoID || of == "" && alsoWithout) {
			out[cmp.Or(rel.StringProp("tag"), rel.StringProp("version"))] = rel
		}
	}
	return out, nil
}

// fromTags makes a release of each tag that has none.
func (b *Book) fromTags(ctx context.Context, repoID string, again bool) error {
	byName, readable, err := b.tagsOf(ctx, repoID)
	if err != nil || !readable {
		return err
	}
	repo, err := b.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID})
	if err != nil {
		return err
	}
	have, err := b.known(ctx, repoID, isOwn(repo))
	if err != nil {
		return err
	}
	mark := "release-tags-" + repoID
	last, ever, err := b.done(ctx, mark)
	if err != nil {
		return err
	}
	before, _ := time.Parse(time.RFC3339, last.StringProp("version")) // the newest tag of the last time
	var missing []gitwork.Tag
	var newest gitwork.Tag
	for name, t := range byName {
		rel, ok := have[name]
		if !ok && (again || !ever || t.Date.After(before)) || ok && rel.StringProp("repoId") == "" {
			missing = append(missing, t)
		}
		if t.Date.After(newest.Date) {
			newest = t
		}
	}
	if len(missing) == 0 {
		return b.marked(ctx, mark, "The Old Releases from the Tags of "+repo.Title(), stamp(newest.Date))
	}
	slices.SortFunc(missing, func(a, b gitwork.Tag) int { return a.Date.Compare(b.Date) })
	git, err := b.gitOf(ctx, repoID)
	if err != nil || git == nil {
		return err
	}
	merged, err := git.MergedFor(ctx, newest.Name)
	if err != nil {
		return err
	}
	trees, err := b.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true})
	if err != nil {
		return err
	}
	for some := range slices.Chunk(missing, inOneGo) {
		if err := b.holding(ctx, func(ctx context.Context) error {
			for _, t := range some {
				_, there, err := b.ofTag(ctx, repoID, t.Name, t.Commit)
				if err != nil {
					return err
				}
				if !there { // else it keeps the parts that it has
					// The parts come first: a release that is there counts as done.
					id := idOf(kindRelease, repoID, t.Name)
					for _, m := range merged[t.Name] {
						if err := b.mergedPart(ctx, id, t, m, trees); err != nil {
							return err
						}
					}
				}
				if _, err := b.takeTag(ctx, repoID, t.Name, t.Commit, t.Title, "tag", t.Date); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return b.marked(ctx, mark, "The Old Releases from the Tags of "+repo.Title(), stamp(newest.Date))
}

// mergedPart is a branch of which only the merge is known. Its worktree is linked when it stood at that
// very commit: names of branches are used again.
func (b *Book) mergedPart(ctx context.Context, releaseID string, t gitwork.Tag, m gitwork.Merge, trees []domain.Record) error {
	props := map[string]any{"title": m.Branch, "releaseId": releaseID, "try": 1, "outcome": domain.PartWentOut, "branch": m.Branch, "commit": m.Commit}
	if i := slices.IndexFunc(trees, func(wt domain.Record) bool {
		return wt.StringProp("branch") == m.Branch && wt.StringProp("headCommit") == m.Commit
	}); i >= 0 {
		props["worktreeId"] = trees[i].ID
	}
	_, err := b.make(ctx, kindPart, mergedID(releaseID, m.Branch, m.Commit), props, t.Date)
	return err
}

func mergedID(releaseID, branch, commit string) string {
	return idOf(kindPart, releaseID, branch, commit)
}

// dropMerged takes away what mergedPart made of a branch, if it did.
func (b *Book) dropMerged(ctx context.Context, releaseID, branch, commit string) error {
	err := b.store.Delete(ctx, domain.Ref{Kind: kindPart, ID: mergedID(releaseID, branch, commit)})
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// ofTag is the release that a tag belongs to: the one that is out with it, or the open one that was to
// be pushed with it at this very commit, which then is out too.
func (b *Book) ofTag(ctx context.Context, repoID, tag, commit string) (domain.Record, bool, error) {
	repo, err := b.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return domain.Record{}, false, err
	}
	out, err := b.known(ctx, repoID, isOwn(repo))
	if err != nil {
		return domain.Record{}, false, err
	}
	if rel, ok := out[tag]; ok {
		return rel, true, nil
	}
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"repoId": repoID}})
	i := slices.IndexFunc(all, func(rel domain.Record) bool {
		return domain.ReleaseOpen(rel) && rel.StringProp("tag") == tag && wasToPush(rel, commit)
	})
	if err != nil || i < 0 {
		return domain.Record{}, false, err
	}
	return all[i], true, nil
}

// wasToPush is true when a release was about to be pushed at a commit.
func wasToPush(rel domain.Record, commit string) bool {
	was := rel.StringProp("commit")
	return len(was) >= 7 && strings.HasPrefix(commit, was)
}

// takeTag makes the release of a tag, or gives the one that has it. A release that is not out yet and
// wanted this number gets another one.
func (b *Book) takeTag(ctx context.Context, repoID, tag, commit, message, madeBy string, at time.Time) (domain.Record, error) {
	rel, there, err := b.ofTag(ctx, repoID, tag, commit)
	switch {
	case err != nil:
		return rel, err
	case there && domain.ReleaseOpen(rel):
		if err := b.isOut(ctx, rel, tag, commit, message, at); err != nil {
			return rel, err
		}
		return b.release(ctx, rel.ID)
	case there && rel.StringProp("repoId") == "": // it was made from the program, before the repo was here
		return b.patch(ctx, rel, map[string]any{"repoId": repoID, "tag": tag, "commit": commit})
	case there:
		return rel, nil
	}
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"repoId": repoID}})
	if err != nil {
		return domain.Record{}, err
	}
	for _, rel := range all {
		if !domain.ReleaseOpen(rel) || rel.StringProp("tag") != tag && rel.StringProp("version") != tag {
			continue
		}
		free := map[string]any{"version": nil, "tag": nil, "commit": nil}
		if rel.Title() == wordsOf(rel).title() {
			free["title"] = words{}.title()
			free["copySum"] = words{}.sum(words{}.title())
		}
		if _, err := b.patch(ctx, rel, free); err != nil {
			return rel, err
		}
	}
	props := words{version: tag, summary: aboutIn(message, tag)}.wrote()
	props["state"], props["repoId"], props["madeBy"], props["tag"], props["commit"] = domain.ReleaseOut, repoID, madeBy, tag, commit
	props["releasedAt"] = stamp(at)
	return b.make(ctx, kindRelease, idOf(kindRelease, repoID, tag), props, at)
}

// fromProgram brings in what the program says about the versions of Bright, and links the changes to
// them. Without the repo, as on another machine, the releases are made from it.
func (b *Book) fromProgram(ctx context.Context, repoID string, again bool) error {
	log := buildinfo.Changelog()
	tags, readable, err := b.tagsOf(ctx, repoID)
	if err != nil {
		return err
	}
	have, err := b.known(ctx, repoID, true)
	if err != nil {
		return err
	}
	changes, err := b.store.List(ctx, domain.Query{Kind: "change", IncludeArchived: true})
	if err != nil {
		return err
	}
	const mark = "release-copy"
	last, ever, err := b.done(ctx, mark)
	if err != nil {
		return err
	}
	of := map[string][]domain.Record{}
	for _, c := range changes {
		if c.StringProp("releaseId") == "" {
			of[c.StringProp("version")] = append(of[c.StringProp("version")], c)
		}
	}
	for some := range slices.Chunk(log, inOneGo) {
		if err := b.holding(ctx, func(ctx context.Context) error {
			for _, entry := range some {
				if _, tagged := tags[entry.Version]; readable && !tagged {
					continue // the program has news of a version that is not out
				}
				rel, ok := have[entry.Version]
				if !ok && ever && !again && (readable || !buildinfo.Newer(entry.Version, last.StringProp("version"))) {
					continue // somebody deleted it
				}
				if !ok {
					at, _ := time.Parse(time.DateOnly, entry.Date)
					props := inProgram(entry).wrote()
					props["state"], props["madeBy"], props["releasedAt"], props["repoId"] = domain.ReleaseOut, "copy", stamp(at), repoID
					made, err := b.make(ctx, kindRelease, idOf(kindRelease, "", entry.Version), props, at)
					if err != nil {
						return err
					}
					rel = made
				}
				if err := b.fill(ctx, rel, inProgram(entry)); err != nil {
					return err
				}
				for _, c := range of[entry.Version] {
					if err := b.link(ctx, c.Ref(), rel.ID); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if len(log) == 0 {
		return nil
	}
	return b.marked(ctx, mark, "The Old Releases from the Program", log[0].Version)
}

// fill writes better words on a release, and leaves its date as it is.
func (b *Book) fill(ctx context.Context, rel domain.Record, w words) error {
	rel, err := b.release(ctx, rel.ID)
	if err != nil {
		return err
	}
	props := w.over(rel)
	if len(props) > 0 {
		props["updatedAt"] = rel.UpdatedAt.Add(1)
	}
	_, err = b.patch(ctx, rel, props)
	return err
}

const bringsEdge = "brings"

// linkWhatIsThere links releases to the settings, keys and nouns that they brought, now that these are
// here. A link never goes to something that is not.
func (b *Book) linkWhatIsThere(ctx context.Context) error {
	there := map[domain.Ref]bool{}
	for _, kind := range []string{"setting", "binding", "noun"} {
		all, err := b.store.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
		if err != nil {
			return err
		}
		for _, rec := range all {
			there[rec.Ref()] = true
		}
	}
	releases, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true})
	if err != nil {
		return err
	}
	_, own, err := b.reposWithReleases(ctx)
	if err != nil {
		return err
	}
	for _, rel := range releases {
		if err := ctx.Err(); err != nil {
			return err
		}
		if of := rel.StringProp("repoId"); of != own && of != "" || rel.StringProp("state") != domain.ReleaseOut {
			continue // the settings of another program are not these
		}
		if rel.StringProp("brings") == "" {
			continue
		}
		have := map[domain.Ref]bool{}
		links, err := b.store.Related(ctx, rel.Ref(), bringsEdge)
		if err != nil {
			return err
		}
		for _, link := range links {
			have[link.To] = true
		}
		for line := range strings.Lines(rel.StringProp("brings")) {
			one, ok := domain.ReadReleaseThing(strings.TrimSpace(line))
			ref, isRecord := refOf(one)
			if !ok || !isRecord || !there[ref] || have[ref] {
				continue
			}
			have[ref] = true
			if _, err := b.store.Relate(ctx, rel.Ref(), bringsEdge, ref, nil); err != nil {
				return err
			}
		}
	}
	return b.endBrokenLinks(ctx, there)
}

// runsHere says since when the version of this program runs here. The daemon says it of itself.
func (b *Book) runsHere(ctx context.Context) error {
	version := buildinfo.Current().Release()
	_, own, err := b.reposWithReleases(ctx)
	if err != nil || version == "" {
		return err
	}
	have, err := b.known(ctx, own, true)
	if rel, ok := have[version]; err == nil && ok && rel.StringProp("runsSince") == "" {
		_, err = b.patch(ctx, rel, map[string]any{"runsSince": stamp(time.Now())})
	}
	return err
}

// endBrokenLinks takes a setting off a change when there is no such setting. The text of the change
// still says what it said.
func (b *Book) endBrokenLinks(ctx context.Context, there map[domain.Ref]bool) error {
	changes, err := b.store.List(ctx, domain.Query{Kind: "change", IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, c := range changes {
		if id := c.StringProp("setting"); id != "" && !there[domain.Ref{Kind: "setting", ID: id}] {
			if _, err := b.patch(ctx, c, map[string]any{"setting": nil, "updatedAt": c.UpdatedAt.Add(1)}); err != nil {
				return err
			}
		}
	}
	return nil
}
