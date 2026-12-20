//go:build windows

package dirs

import (
	"path/filepath"
	"testing"
)

func TestKnownFolderLive(t *testing.T) {
	for _, f := range []Folder{Desktop, Documents, Downloads, Music, Pictures, Videos} {
		p := knownFolder(f)
		if p == "" || !filepath.IsAbs(p) {
			t.Errorf("knownFolder(%s) = %q", f, p)
		}
		if got := Default().User(f); got != p {
			t.Errorf("Default().User(%s) = %q, want %q", f, got, p)
		}
	}
	if knownFolder(Templates) != "" || Default().User(Templates) != "" {
		t.Error("Templates should stay unknown on Windows")
	}
}
