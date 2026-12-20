package pack

import (
	"os"
	"path/filepath"
	"testing"
)

// FuzzRuntimeBytes feeds damaged ELF files to the runtime check, which
// reads header fields at fixed offsets and patches a section.
func FuzzRuntimeBytes(f *testing.F) {
	dir := f.TempDir()
	seed, err := os.ReadFile(fakeRuntime(f, dir))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed, "gh-releases-zsync|a|b|latest|c*.zsync")
	f.Add(seed, "")
	f.Fuzz(func(t *testing.T, b []byte, update string) {
		p := filepath.Join(dir, "r")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := runtimeBytes(p, update)
		if err == nil && len(out) > len(b) {
			t.Fatalf("runtime grew from %d to %d bytes", len(b), len(out))
		}
	})
}
