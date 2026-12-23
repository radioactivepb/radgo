package window

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// An image dragged out of a window follows the pointer and is offered as
// a file next to its data.
func TestDraggingItemsImage(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 320, 160))); err != nil {
		t.Fatal(err)
	}
	files := func() []string {
		m, _ := filepath.Glob(filepath.Join(os.TempDir(), "radui-drag-*", "*"))
		return m
	}
	onMain(func() {
		if err := darwin.Load(); err != nil {
			t.Error(err)
			return
		}
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		var d dndState
		frame := func(data map[string][]byte) (writer darwin.ID, frame darwin.Rect, picture bool) {
			items := d.draggingItems(data, darwin.Point{X: 200, Y: 100})
			if n := items.SendUint("count"); n != 1 {
				t.Errorf("%d items, want 1", n)
				return
			}
			it := items.Send("objectAtIndex:", 0)
			parts := it.Send("imageComponents")
			if parts.SendUint("count") > 0 {
				picture = parts.Send("objectAtIndex:", 0).Send("contents") != 0
			}
			return it.Send("item"), it.SendRect("draggingFrame"), picture
		}

		item, f, picture := frame(map[string][]byte{"image/png": buf.Bytes()})
		if !picture || f != (darwin.Rect{Origin: darwin.Point{X: 120, Y: 60}, Size: darwin.Size{W: 160, H: 80}}) {
			t.Errorf("picture %v at %v, want one of 160 by 80 around the pointer", picture, f)
		}
		if n := item.Send("dataForType:", darwin.String("public.png")).SendUint("length"); int(n) != buf.Len() {
			t.Errorf("%d bytes of public.png, want %d", n, buf.Len())
		}
		url := item.Send("stringForType:", darwin.String(utiFileURL)).GoString()
		fs := files()
		if len(fs) != 1 || filepath.Base(fs[0]) != "image.png" || !strings.HasPrefix(url, "file:///") || !strings.HasSuffix(url, "/image.png") {
			t.Errorf("URL %q, files %q; want one image.png", url, fs)
		} else if got, err := os.ReadFile(fs[0]); err != nil || !bytes.Equal(got, buf.Bytes()) {
			t.Errorf("the file differs from the image (%v)", err)
		}
		d.removeImage()
		if fs := files(); len(fs) != 0 {
			t.Errorf("left behind: %q", fs)
		}

		// A drag with a file of its own gets the picture, not a second file.
		item, _, picture = frame(map[string][]byte{"image/png": buf.Bytes(), "text/uri-list": []byte("file:///a/b.png\r\n")})
		if got := item.Send("stringForType:", darwin.String(utiFileURL)).GoString(); got != "file:///a/b.png" || !picture || len(files()) != 0 {
			t.Errorf("URL %q, picture %v, files %q", got, picture, files())
		}
		// Bytes that are no image get the icon of their type, 32 by 32;
		// and no image at all.
		if _, f, picture = frame(map[string][]byte{"image/png": []byte("not a PNG")}); !picture || f.Size != (darwin.Size{W: 32, H: 32}) {
			t.Errorf("bytes that are no image: picture %v at %v, want the type's icon", picture, f)
		}
		d.removeImage()
		if _, _, picture = frame(map[string][]byte{"text/plain": []byte("x")}); !picture || len(files()) != 0 {
			t.Errorf("text: picture %v, files %q", picture, files())
		}
		if _, _, picture = frame(map[string][]byte{"text/html": []byte("<b>x</b>")}); !picture {
			t.Error("no picture for HTML")
		}
	})
}

// The file made for a dragged image is gone when no other app took the
// drag, also when the window it came from is closed, and stays when one
// did. The app's own windows are not offered the file.
func TestDragImageFileEnd(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	left := func() int {
		m, _ := filepath.Glob(filepath.Join(os.TempDir(), "radui-drag-*"))
		return len(m)
	}
	onMain(func() {
		if err := darwin.Load(); err != nil {
			t.Error(err)
			return
		}
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		data := map[string][]byte{"image/png": []byte("x")}
		for _, c := range []struct {
			name   string
			op     uintptr
			closed bool
			files  int
		}{
			{"nothing took it", dragOpNone, false, 0},
			{"nothing took it, window closed", dragOpNone, true, 0},
			{"copied", dragOpCopy, false, 1},
		} {
			b := &cocoaBackend{app: &App{}}
			b.dnd.out = &ownDrag{}
			if !c.closed {
				b.dnd.srcWin = &cocoaWindow{w: &Window{}}
			}
			b.dnd.draggingItems(data, darwin.Point{})
			before := left()
			call := darwin.Call{Sel: darwin.Sel("draggingSession:endedAtPoint:operation:")}
			call.Ints[3] = c.op
			b.dndCalls([]darwin.Call{call})
			if before != 1 || left() != c.files || b.dnd.imageDir != "" {
				t.Errorf("%s: %d files before the end, %d after, want 1 and %d", c.name, before, left(), c.files)
			}
		}
	})
}
