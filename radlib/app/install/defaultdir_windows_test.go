package install

import (
	"context"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// A default folder on a share is refused before anything is read or
// written: its record would be unusable afterwards (#224).
func TestWindowsDefaultFolderOnShare(t *testing.T) {
	opt := &Options{App: App{ID: testID, Name: "PAD"}}
	_, err := newJob(context.Background(), opt, &dirs.Dirs{}, `\\localhost\share\PAD`, "PAD.exe")
	if err == nil || !strings.Contains(err.Error(), "not on a local drive") {
		t.Fatalf("got %v", err)
	}
}
