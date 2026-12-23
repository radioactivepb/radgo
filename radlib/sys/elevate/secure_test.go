package elevate

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

type fakeFS struct {
	files  map[string]unixStat
	mounts map[string]unixMount
	acls   map[string][]macACE
	aclErr map[string]error
}

func (f fakeFS) acl(p string) ([]macACE, error) { return f.acls[p], f.aclErr[p] }

func (f fakeFS) lstat(p string) (unixStat, error) {
	if st, ok := f.files[p]; ok {
		return st, nil
	}
	return unixStat{}, fs.ErrNotExist
}

func (f fakeFS) statfs(p string) (unixMount, error) { return f.mounts[p], nil }

func goodTree() fakeFS {
	dir := fs.ModeDir | 0o755
	return fakeFS{files: map[string]unixStat{
		"/":                {Mode: dir},
		"/usr":             {Mode: dir},
		"/usr/lib":         {Mode: dir},
		"/usr/lib/pad":     {Mode: dir},
		"/usr/lib/pad/pad": {Mode: 0o755},
	}, mounts: map[string]unixMount{}, acls: map[string][]macACE{}, aclErr: map[string]error{}}
}

func TestCheckUnix(t *testing.T) {
	const p = "/usr/lib/pad/pad"
	if err := checkUnix(goodTree(), p, false); err != nil {
		t.Fatalf("good tree: %v", err)
	}
	tests := []struct {
		name   string
		change func(f fakeFS)
		reason string
	}{
		{"file owned by user", func(f fakeFS) { f.files[p] = unixStat{Mode: 0o755, UID: 1000} }, "owned by uid 1000"},
		{"file group-writable", func(f fakeFS) { f.files[p] = unixStat{Mode: 0o775} }, "writable by its group"},
		{"file world-writable", func(f fakeFS) { f.files[p] = unixStat{Mode: 0o757} }, "writable by everyone"},
		{"file setuid", func(f fakeFS) { f.files[p] = unixStat{Mode: 0o755 | fs.ModeSetuid} }, "setuid"},
		{"file setgid", func(f fakeFS) { f.files[p] = unixStat{Mode: 0o755 | fs.ModeSetgid} }, "setuid or setgid"},
		{"file a symlink", func(f fakeFS) { f.files[p] = unixStat{Mode: fs.ModeSymlink | 0o777} }, "symbolic link"},
		{"file a folder", func(f fakeFS) { f.files[p] = unixStat{Mode: fs.ModeDir | 0o755} }, "not a regular file"},
		{"file missing", func(f fakeFS) { delete(f.files, p) }, "not exist"},
		{"parent owned by user", func(f fakeFS) { f.files["/usr/lib/pad"] = unixStat{Mode: fs.ModeDir | 0o755, UID: 1000} }, "owned by uid"},
		{"parent group-writable", func(f fakeFS) { f.files["/usr/lib"] = unixStat{Mode: fs.ModeDir | 0o775} }, "group"},
		{"root sticky world-writable (like /tmp)", func(f fakeFS) { f.files["/usr"] = unixStat{Mode: fs.ModeDir | fs.ModeSticky | 0o1757} }, "everyone"},
		{"parent a symlink", func(f fakeFS) { f.files["/usr/lib"] = unixStat{Mode: fs.ModeSymlink | 0o777} }, "symbolic link"},
		{"parent a file", func(f fakeFS) { f.files["/usr/lib"] = unixStat{Mode: 0o755} }, "not a folder"},
		{"nosuid mount (udisks)", func(f fakeFS) { f.mounts[p] = unixMount{NoSUID: true} }, "nosuid"},
		{"FUSE", func(f fakeFS) { f.mounts[p] = unixMount{FUSE: true} }, "FUSE"},
		{"ignore ownership (macOS)", func(f fakeFS) { f.mounts[p] = unixMount{IgnoreOwnership: true} }, "ignores ownership"},
		{"mount owned by user (macOS)", func(f fakeFS) { f.mounts[p] = unixMount{OwnerUID: 501} }, "owned by uid 501"},
		{"network volume (macOS)", func(f fakeFS) { f.mounts[p] = unixMount{Remote: true} }, "network volume"},
		{"access list on the file", func(f fakeFS) { f.acls[p] = []macACE{{macUser, 1, 1 << 2}} }, "access list lets"},
		{"access list on a parent", func(f fakeFS) { f.acls["/usr/lib"] = []macACE{{macUser, 1, 1 << 2}} }, "access list lets"},
		{"access list on /", func(f fakeFS) { f.acls["/"] = []macACE{{macEveryone, 1, 1 << 6}} }, "access list lets"},
		{"file access list unreadable", func(f fakeFS) { f.aclErr[p] = errors.New("cannot be read") }, "access list: cannot be read"},
		{"parent access list unreadable", func(f fakeFS) { f.aclErr["/usr"] = errors.New("cannot be read") }, "access list: cannot be read"},
	}
	for _, tt := range tests {
		f := goodTree()
		tt.change(f)
		err := checkUnix(f, p, false)
		var pe *PathError
		if !errors.As(err, &pe) || !errors.Is(err, ErrInsecurePath) || !strings.Contains(pe.Reason+err.Error(), tt.reason) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	for _, bad := range []string{"pad", "/usr/lib/../lib/pad/pad", ""} {
		if err := checkUnix(goodTree(), bad, false); !errors.Is(err, ErrInsecurePath) {
			t.Errorf("path %q: %v", bad, err)
		}
	}
	f := goodTree()
	f.files[p] = unixStat{Mode: 0o4755}
	f.files[p] = unixStat{Mode: 0o755 | fs.ModeSetuid}
	if err := checkUnix(f, p, true); err != nil {
		t.Errorf("setuid pkexec: %v", err)
	}
}
