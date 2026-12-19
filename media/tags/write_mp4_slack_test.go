package tags

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestTagsWriteMP4ShrinkSlack: when moov shrinks into the free box
// after it, the free box keeps at most max(1 MiB, Padding) and none of
// the removed data stays in the file (#574).
func TestTagsWriteMP4ShrinkSlack(t *testing.T) {
	marker := []byte("SECRET-TAIL-574")
	in := tagsFile(t, "fast.m4a") // ftyp, moov, free(8), mdat
	tg := tagsMust(tagsRead(t, in, nil))
	tg.Pictures = []Picture{{MIME: "image/png", Data: append(make([]byte, 3<<20), marker...)}}
	big, err := tagsWrite(t, in, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	tg.Pictures = nil
	for _, opt := range []*WriteOptions{nil, {Atomic: true}} {
		b, err := tagsWrite(t, big, tg, opt)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, marker) || len(b) > len(in)+1<<20 {
			t.Errorf("Write %+v: %d bytes (orig %d), removed picture kept: %v", opt, len(b), len(in), bytes.Contains(b, marker))
		}
		tagsWriteMP4Audio(t, in, b)
	}
	for _, opt := range []*WriteOptions{nil, {Atomic: true}} {
		name := filepath.Join(t.TempDir(), "a.m4a")
		if err := os.WriteFile(name, big, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(name, tg, opt); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, marker) || len(b) > len(in)+1<<20 {
			t.Errorf("WriteFile %+v: %d bytes (orig %d), removed picture kept: %v", opt, len(b), len(in), bytes.Contains(b, marker))
		}
		tagsWriteMP4Audio(t, in, b)
	}
	// With a 2 MiB Padding, under the 3 MiB cover, the shrink goes into the free box
	// after moov, in place, and the old moov bytes it now covers are
	// zeroed.
	for _, opt := range []*WriteOptions{{Padding: 2 << 20}, {Padding: 2 << 20, Atomic: true}} {
		name := filepath.Join(t.TempDir(), "p.m4a")
		if err := os.WriteFile(name, big, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(name, tg, opt); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) != len(big) || bytes.Contains(b, marker) {
			t.Errorf("WriteFile %+v: %d bytes (was %d), removed picture kept: %v", opt, len(b), len(big), bytes.Contains(b, marker))
		}
		if f := tagsWriteMP4Top(t, b)["free"]; f[1]-f[0] > 2<<20 {
			t.Errorf("WriteFile %+v: free box %v", opt, f)
		}
		tagsWriteMP4Audio(t, in, b)
	}
	// A smaller shrink stays in place inside meta, zeroed too.
	tg.Pictures = []Picture{{MIME: "image/png", Data: append(make([]byte, 100<<10), marker...)}}
	mid, err := tagsWrite(t, in, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	tg.Pictures = nil
	name := filepath.Join(t.TempDir(), "b.m4a")
	if err := os.WriteFile(name, mid, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != len(mid) || bytes.Contains(b, marker) {
		t.Errorf("in-place shrink: %d bytes (was %d), marker kept: %v", len(b), len(mid), bytes.Contains(b, marker))
	}
	tagsWriteMP4Audio(t, in, b)
}
