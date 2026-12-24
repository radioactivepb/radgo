package dwg

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNewerSamples2007 opens the container of each R2007 file under
// $DWG_SAMPLES_NEWER/AC1021 and reads every section.
func TestNewerSamples2007(t *testing.T) {
	dir := os.Getenv("DWG_SAMPLES_NEWER")
	if dir == "" {
		t.Skip("DWG_SAMPLES_NEWER is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "AC1021", "*.dwg"))
	if len(files) == 0 {
		t.Skip("no R2007 files")
	}
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		c, err := open2007(b, DefaultMaxFileSize)
		if err != nil {
			t.Errorf("file %d: %v", i, err)
			continue
		}
		n := 0
		for _, name := range c.order {
			d, err := c.section(name)
			if err != nil {
				t.Errorf("file %d: %v", i, err)
				continue
			}
			if s := c.secs[name]; uint64(len(d)) != s.size {
				t.Errorf("file %d: %q has %d bytes, not %d", i, name, len(d), s.size)
			}
			n += len(d)
		}
		t.Logf("file %d: %d sections, %d bytes from %d", i, len(c.order), n, len(b))
	}
}
