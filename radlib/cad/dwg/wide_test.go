package dwg

import (
	"bytes"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// newerVersions are those that only Read takes; the tests build their files
// with the parts of the writer in wide_write.go.
var newerVersions = []Version{r2010, r2013, r2018}

func mustBuild(t testing.TB, d *drawing.Drawing, v Version) []byte {
	t.Helper()
	b, err := build(d, v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadNewerRoundTrip(t *testing.T) {
	for _, v := range newerVersions {
		t.Run(string(v), func(t *testing.T) {
			testReadRoundTrip(t, v, func(d *drawing.Drawing) []byte { return mustBuild(t, d, v) })
		})
		t.Run(string(v)+" vertices", func(t *testing.T) {
			testReadRoundTrip(t, v, func(d *drawing.Drawing) []byte {
				b, err := buildWith(d, v, true)
				if err != nil {
					t.Fatal(err)
				}
				return b
			})
		})
	}
}

// Every object the writer builds, decoded by its type, ends where its data,
// strings and handles do.
func TestNewerObjects(t *testing.T) {
	for _, v := range newerVersions {
		for name, d := range writerDrawings() {
			f, err := readDWG(mustBuild(t, d, v))
			if err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
			if _, err := f.toDrawing(); err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
			if err := f.verifyAll(); err != nil {
				t.Fatalf("%s %s: %v", v, name, err)
			}
		}
	}
}

// R2007 shares the objects with the later versions, but Read does not take
// its container.
func TestReadR2007(t *testing.T) {
	b := mustBuild(t, sample(), r2010)
	copy(b, r2007)
	if _, err := Read(bytes.NewReader(b), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("%v, want ErrUnsupported", err)
	}
}
