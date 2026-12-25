package atomicfile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// RenameNoReplace renames the file or folder src to dst, only if there is
// nothing at dst. It never replaces what is there, not a file, not an
// empty folder and not a symbolic link, even one that appears while it
// runs: the file system does the test and the rename in one step. It is
// for claiming a name, such as putting a finished download or an unpacked
// folder in place without overwriting one the user has.
//
// Symbolic links are not followed: a link at src is moved itself, and a
// link at dst, also one that points to nothing, counts as something
// there. src and dst must be on the same file system; a move to another
// one is an error and nothing is copied. A change of letter case only
// ("a" to "A") works on Windows and on macOS; on Linux file systems that
// ignore case it gives fs.ErrExist.
//
// The error matches fs.ErrExist when something is at dst, fs.ErrNotExist
// when src or the folder for dst is missing, and errors.ErrUnsupported
// where the system or the file system cannot rename without replacing (a
// BSD, an old Linux kernel, many network file systems). RenameNoReplace
// then does nothing: it does not look first and rename afterwards, which
// could overwrite, and a program that accepts that risk must do so
// itself. On Linux a file system refuses the request with "invalid
// argument", so a name it does not allow can be reported as unsupported
// too.
//
// On Windows a file or folder that another program has open often cannot
// be renamed. RenameNoReplace tries again while Windows reports a sharing
// violation or access denied, until ctx ends; the error then matches both
// ctx.Err() and Windows's error. A program running from inside a folder
// keeps it busy for as long as it runs, and a permission that is missing
// looks the same, so give ctx a deadline; without one it is 10 seconds.
// Elsewhere there is nothing to wait for, and ctx is only checked before the rename.
//
// When RenameNoReplace returns nil, dst has what was at src and, as for
// Rename, the folders are synced so that the move is on disk (the
// contents of a file are not: sync a file you wrote yourself first). When
// it returns an error nothing was moved, except for an error from that
// final folder sync.
//
// Experimental: new in 0.7.
func RenameNoReplace(ctx context.Context, src, dst string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	if err := renameNoReplace(ctx, src, dst); err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	to, from := parent(dst), parent(src)
	err := syncDir(to)
	if from != to {
		if ferr := syncDir(from); err == nil {
			err = ferr
		}
	}
	if err != nil {
		return fmt.Errorf("atomicfile: %w", err)
	}
	return nil
}

// parent returns the folder that the entry p is in, without cleaning ".."
// away, which would go wrong behind a symbolic link.
func parent(p string) string {
	vol := len(filepath.VolumeName(p))
	for len(p) > vol+1 && os.IsPathSeparator(p[len(p)-1]) {
		p = p[:len(p)-1]
	}
	if dir, _ := filepath.Split(p); dir != "" {
		return dir
	}
	return "."
}
