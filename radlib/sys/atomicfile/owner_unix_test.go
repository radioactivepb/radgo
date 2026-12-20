//go:build unix

package atomicfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestGroupFromOther(t *testing.T) {
	for _, c := range []struct{ in, want fs.FileMode }{
		{0o640, 0o600},
		{0o664, 0o644},
		{0o751, 0o711},
		{0o777, 0o777},
		{0o600, 0o600},
	} {
		if got := groupFromOther(c.in); got != c.want {
			t.Errorf("groupFromOther(%#o) = %#o, want %#o", c.in, got, c.want)
		}
	}
}

// A group the user is in (here the file's own group) is kept, and so are
// the group bits.
func TestKeepsGroupBits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("old"), 0o640)
	os.Chmod(p, 0o640)
	if err := WriteFile(p, []byte("new"), nil); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %#o, want 0640", fi.Mode().Perm())
	}
}

// A group the user is not in cannot be kept; the group bits then come
// from the other bits. Needs root to set up and a user to run as.
func TestLostGroupBits(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can keep any group")
	}
	// Find a group the user is not in that some file in /etc or /dev
	// already has, with group read and no other read.
	groups, _ := os.Getgroups()
	in := map[int]bool{os.Getegid(): true}
	for _, g := range groups {
		in[g] = true
	}
	dir := t.TempDir()
	for _, src := range []string{"/etc/shadow", "/etc/gshadow"} {
		fi, err := os.Stat(src)
		if err != nil {
			continue
		}
		st := fi.Sys().(*syscall.Stat_t)
		if in[int(st.Gid)] {
			continue
		}
		// The user cannot make such a file, but keepOwner can be
		// checked against its FileInfo directly.
		f, err := os.Create(filepath.Join(dir, "f"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		want := groupFromOther(fi.Mode().Perm())
		if got := keepOwner(f, fi); got != want {
			t.Fatalf("keepOwner perm %#o, want %#o", got, want)
		}
		return
	}
	t.Skip("no file with a foreign group found")
}
