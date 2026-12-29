package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/app"
	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/store"
)

const releaseUsage = `Usage:
  bright release compare [--version vX.Y.Z] [--dir PATH]
                                         compare the keys, settings, actions, pages and nouns
                                         of this build with the release before, and store the
                                         result beside the changelog (run in the source tree;
                                         default version: the newest in the changelog)
  bright release changes [--after vX.Y.Z]
                                         the changelog of this program as JSON, or only what
                                         came after a version; it reads no database

The records of the releases are ordinary ones: bright release list, show, find, start, take_over_old
and more. bright actions release names them all.`

// aboutThisBuild is true for what is asked of the build itself. All else about releases is in the
// catalog, as for every noun.
func AboutThisBuild(args []string) bool {
	return len(args) == 0 || args[0] == "compare" || args[0] == "changes" || args[0] == "--help" || args[0] == "-h"
}

// runReleaseCommand needs no database: it compares what is built in.
func RunReleaseCommand(ctx context.Context, args []string) error {
	version, dir := "", filepath.Join("internal", "buildinfo")
	if entries := buildinfo.Changelog(); len(entries) > 0 {
		version = entries[0].Version
	}
	if len(args) > 0 && args[0] == "changes" {
		after := ""
		switch {
		case len(args) == 3 && args[1] == "--after":
			after = args[2]
		case len(args) == 2 && strings.HasPrefix(args[1], "--after="):
			after = strings.TrimPrefix(args[1], "--after=")
		case len(args) != 1:
			return errors.New(releaseUsage)
		}
		return buildinfo.WriteChangelog(os.Stdout, buildinfo.ChangesAfter(after))
	}
	if len(args) == 0 || args[0] != "compare" {
		if len(args) == 0 || args[0] != "--help" && args[0] != "-h" {
			return errors.New(releaseUsage)
		}
		fmt.Println(releaseUsage)
		return nil
	}
	for i := 1; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		if !inline && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch {
		case name == "--version" && value != "":
			version = value
		case name == "--dir" && value != "":
			dir = value
		default:
			return fmt.Errorf("unknown argument %q\n%s", name, releaseUsage)
		}
	}
	now, err := store.Builtins(ctx)
	if err != nil {
		return err
	}
	now.Version, now.Pages = version, app.BuiltinPages()
	diff, stored, err := buildinfo.StoreRelease(dir, now)
	switch {
	case err != nil:
		return err
	case diff.Since == "":
		fmt.Printf("%s is the first one stored: the next release is compared with it\n", version)
		return nil
	case !stored:
		fmt.Printf("%s is stored already\n", version)
		return nil
	}
	fmt.Printf("%s compared with %s: %d keys, %d settings, %d actions, %d pages, %d nouns\n", version, diff.Since,
		len(diff.Keys), len(diff.Settings), len(diff.Actions), len(diff.Pages), len(diff.Nouns))
	return nil
}
