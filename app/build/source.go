package build

import (
	"context"
	"os"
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

// Version returns the project's version: the -Dversion=... value when
// given, else `git describe --tags --always --dirty` without a leading
// "v" (such as "1.2.0", "1.2.0-3-g1a2b3c4" three commits after the tag,
// with "-dirty" for uncommitted changes), "0.0.0-1a2b3c4" in a
// repository without tags, and "dev" outside a git repository. The
// packaging and archive steps use it when no version is set. It runs
// git at most once and is safe for concurrent use.
func (b *Builder) Version() string {
	b.versionOnce.Do(func() {
		if v, ok := b.defines["version"]; ok {
			b.version = v
			return
		}
		if v := b.git("describe", "--tags", "--dirty"); v != "" {
			b.version = strings.TrimPrefix(v, "v")
		} else if v := b.git("describe", "--always", "--dirty"); v != "" {
			b.version = "0.0.0-" + v // no tags yet: still a valid version
		} else {
			b.version = "dev"
		}
	})
	return b.version
}

// SourceDate returns the time to stamp into packages and archives, so
// that building the same commit twice gives the same files: the
// SOURCE_DATE_EPOCH environment variable (Unix seconds) when set, else
// the time of the last commit, else the zero Time outside a git
// repository (each file then keeps its own time). A malformed
// SOURCE_DATE_EPOCH makes [Builder.Run] fail with [ErrUsage]. It runs
// git at most once and is safe for concurrent use.
func (b *Builder) SourceDate() time.Time {
	b.dateOnce.Do(func() {
		v := os.Getenv("SOURCE_DATE_EPOCH")
		if v == "" {
			v = b.git("log", "-1", "--format=%ct")
			if v == "" {
				return
			}
		}
		sec, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			b.dateErr = "SOURCE_DATE_EPOCH is not a number of seconds: " + strconv.Quote(v)
			return
		}
		b.date = time.Unix(sec, 0).UTC()
	})
	return b.date
}
