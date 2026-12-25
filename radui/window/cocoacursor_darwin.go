//go:build darwin

package window

import (
	"path/filepath"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// cocoaCursorDir holds the pictures of the cursors that macOS has and
// NSCursor does not give out: a folder for each, with cursor.pdf and its
// hot spot, hotx and hoty in points, in info.plist. The path is not
// documented; other toolkits read it too.
const cocoaCursorDir = "/System/Library/Frameworks/ApplicationServices.framework/Versions/A/" +
	"Frameworks/HIServices.framework/Versions/A/Resources/cursors"

// cocoaCursorFiles are the shapes taken from there. Without the file, the
// NSCursor in cursorTable or the shape's fallback stands in.
var cocoaCursorFiles = map[Cursor]string{
	CursorMove:      "move",
	CursorAllScroll: "move",
	CursorCell:      "cell",
}

// fileCursor returns the system's cursor picture for c, reading it the
// first time, also when that fails; 0 when there is none.
func (b *cocoaBackend) fileCursor(c Cursor) darwin.ID {
	name, ok := cocoaCursorFiles[c]
	if !ok {
		return 0
	}
	cur, ok := b.fileCursors[name]
	if !ok {
		cur = loadCursorFile(filepath.Join(cocoaCursorDir, name))
		if b.fileCursors == nil {
			b.fileCursors = map[string]darwin.ID{}
		}
		b.fileCursors[name] = cur
	}
	return cur
}

func (b *cocoaBackend) releaseFileCursors() {
	for name, c := range b.fileCursors {
		if c != 0 {
			c.Release()
		}
		delete(b.fileCursors, name)
	}
}

// loadCursorFile makes an NSCursor, which the caller releases, from a
// folder of cocoaCursorDir; 0 when it is not as expected.
func loadCursorFile(dir string) darwin.ID {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	info := darwin.Class("NSDictionary").Send("dictionaryWithContentsOfFile:", darwin.String(filepath.Join(dir, "info.plist")))
	if info == 0 {
		return 0
	}
	x, y := info.Send("objectForKey:", darwin.String("hotx")), info.Send("objectForKey:", darwin.String("hoty"))
	if x == 0 || y == 0 {
		return 0
	}
	img := darwin.Class("NSImage").Send("alloc").Send("initWithContentsOfFile:", darwin.String(filepath.Join(dir, "cursor.pdf")))
	if img == 0 {
		return 0
	}
	defer img.Release()
	hot := darwin.Point{X: x.SendFloat("doubleValue"), Y: y.SendFloat("doubleValue")}
	if s := img.SendSize("size"); hot.X < 0 || hot.Y < 0 || hot.X > s.W || hot.Y > s.H {
		return 0
	}
	return darwin.Class("NSCursor").Send("alloc").Send("initWithImage:hotSpot:", img, hot)
}
