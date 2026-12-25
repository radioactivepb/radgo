//go:build unix

package fileop

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// HFS+ stores names decomposed: what this call wrote as "é" in one rune is
// listed as "e" and an accent. It is still this call's, so that a second
// source spelt that way does not replace it (#597).
func TestOursUnderAStoredSpelling(t *testing.T) {
	dir := t.TempDir()
	written := filepath.Join(dir, "r\u00e9sum\u00e9.txt")
	stored := filepath.Join(dir, "re\u0301sume\u0301.txt")
	before := filepath.Join(dir, "na\u00efve.txt")
	for _, p := range []string{stored, before} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lstatDest = func(p string) (fs.FileInfo, error) {
		if p == written {
			p = stored
		}
		return os.Lstat(p)
	}
	t.Cleanup(func() { lstatDest = os.Lstat })
	o := &op{}
	o.record(written)
	for _, c := range []struct {
		path string
		want bool
	}{{stored, true}, {written, true}, {before, false}} {
		d, err := lstatDest(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := o.ours(c.path, d); got != c.want {
			t.Errorf("ours(%+q) = %v, want %v", filepath.Base(c.path), got, c.want)
		}
	}
}
