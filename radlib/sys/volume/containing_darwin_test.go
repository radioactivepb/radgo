package volume

import (
	"os"
	"testing"
)

// A temporary folder is on the Data volume, though its path starts at "/"
// (#598).
func TestContainingWritableFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/f", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := Containing(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v.ReadOnly {
		t.Errorf("a folder just written to is on the read-only volume %s", v.MountPoint)
	}
}
