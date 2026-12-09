package build

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// gitTimeout bounds the git commands that find the version and date.
const gitTimeout = 10 * time.Second

// git runs git with args in the project root and returns its trimmed
// output, or "" if git is missing, the root is not a repository, or the
// command fails.
func (b *Builder) git(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = b.dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Version returns the project's version, without the tag prefix
// (Options.TagPrefix, "v" by default):
//
//   - the -Dversion=... value when given, with a leading TagPrefix
//     followed by a digit removed (-Dversion=v1.2.0 gives "1.2.0");
//   - else `git describe --tags --match 'v[0-9]*' --dirty` with the "v"
//     removed: "1.2.0" on the tag v1.2.0, "1.2.0-3-g1a2b3c4" three
//     commits after it, with "-dirty" for uncommitted changes. Only tags
//     that are TagPrefix followed by a digit count, so a tag such as
//     notes-v0.3.0 or release/1.0 is ignored;
//   - else "0.0.0-1a2b3c4" (the commit hash) when no such tag is
//     reachable;
//   - else "dev" outside a git repository.
//
// A shallow clone, as CI systems make by default (git clone --depth 1,
// actions/checkout without fetch-depth: 0), usually has no tags, so it
// gives "0.0.0-HASH" even on a tagged commit. Fetch the tags (git fetch
// --tags, or a full clone: fetch-depth: 0) before building, or pass
// -Dversion. The release step of [Builder.App] refuses such a version,
// so an untagged build is never published.
//
// The version goes into file names and release tags, so the archive
// and AppImage steps accept only letters, digits and ". + -", starting
// with a letter or digit: an invalid -Dversion makes [Builder.Run] fail
// with [ErrUsage], and a tag such as v1.0_rc1 makes Run fail before
// running anything when one of those steps is to run. The version is
// not changed to fit.
//
// The packaging and archive steps use it when no version is set. It
// runs git at most twice and is safe for concurrent use.
func (b *Builder) Version() string {
	b.versionOnce.Do(func() {
		if v, ok := b.defines["version"]; ok {
			b.version = b.trimTagPrefix(v)
			return
		}
		match := b.tagPrefix + "[0-9]*"
		if v := b.git("describe", "--tags", "--match", match, "--dirty"); v != "" {
			b.version = strings.TrimPrefix(v, b.tagPrefix)
		} else if v := b.git("describe", "--tags", "--match", match, "--always", "--dirty"); v != "" {
			b.version = "0.0.0-" + v // no tags yet: still a valid version
		} else {
			b.version = "dev"
		}
	})
	return b.version
}

// trimTagPrefix removes the tag prefix from v when a digit follows it.
func (b *Builder) trimTagPrefix(v string) string {
	if rest, ok := strings.CutPrefix(v, b.tagPrefix); ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
		return rest
	}
	return v
}

// checkVersion returns an error unless v can go into a file name and
// a release tag as it is: letters, digits and ". + -", starting with a
// letter or digit.
func checkVersion(v string) error {
	if v == "" {
		return errors.New("the version is empty")
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		alnum := c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !alnum && (i == 0 || c != '.' && c != '+' && c != '-') {
			return fmt.Errorf("version %q is not usable in file names: use only letters, digits and . + -, starting with a letter or digit (retag, or pass -Dversion=...)", v)
		}
	}
	return nil
}

// SourceDate returns the time to stamp into packages and archives, so
// that building the same commit twice gives the same files: the
// SOURCE_DATE_EPOCH environment variable (Unix seconds) when set, else
// the time of the last commit, else the zero Time outside a git
// repository (each file then keeps its own time). SOURCE_DATE_EPOCH is
// read by [New], and a malformed value makes [Builder.Run] fail with
// [ErrUsage] whether or not anything asks for the date. It runs git at
// most once and is safe for concurrent use.
func (b *Builder) SourceDate() time.Time {
	b.dateOnce.Do(func() {
		if b.dateFromEnv {
			return // set by New
		}
		if sec, err := strconv.ParseInt(b.git("log", "-1", "--format=%ct"), 10, 64); err == nil {
			b.date = time.Unix(sec, 0).UTC()
		}
	})
	return b.date
}
