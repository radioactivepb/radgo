//go:build (darwin || linux) && (amd64 || arm64)

package droparea

// MaxAreas is how many areas a reply can go by.
const MaxAreas = 512

// area is an Area as the assembly reads it: x0 <= x < x1 and y0 < y <= y1
// with y going up, as in the base coordinates of an NSWindow. (The upper
// edge is the one that belongs to a rectangle of the app.)
type area struct {
	x0, x1, y0, y1 float64
	reply          uintptr
}

// state is what the assembly reads. It holds no Go pointers. The offsets
// are in the assembly.
var state struct {
	next    uintptr // 0: the C function that answers first
	msgSend uintptr // 8: objc_msgSend
	loc     uintptr // 16: @selector(draggingLocation)
	view    uintptr // 24: the view the areas are of
	n       uintptr // 32: the number of areas
	areas   [MaxAreas]area
}

var updatedABI0 uintptr // set in assembly

// Method returns a C function to install as a view's draggingUpdated:. It
// calls next, the implementation that would be there without it, and
// returns what that returns unless it is 0 (NSDragOperationNone). Then it
// asks the drag for its place, with msgSend and the selector loc, and
// returns the reply of the uppermost area there. It runs no Go code.
//
// There is one table of areas for the process. Call Method, Show and Clear
// on the thread that calls the views.
func Method(next, msgSend, loc uintptr) uintptr {
	state.next, state.msgSend, state.loc = next, msgSend, loc
	return updatedABI0
}

// Show sets the areas and the view they are of. (x, y) is the top left of
// the window's content in the coordinates that draggingLocation has, where
// y goes up; reply is the answer in an area that takes drops. With more
// than MaxAreas there are none.
func Show(view uintptr, x, y float64, areas []Area, reply uintptr) {
	Clear()
	if len(areas) > MaxAreas {
		return
	}
	for i, a := range areas {
		s := area{x0: x + a.Rect.X, x1: x + a.Rect.X + a.Rect.W, y0: y - a.Rect.Y - a.Rect.H, y1: y - a.Rect.Y}
		if a.Takes {
			s.reply = reply
		}
		state.areas[i] = s
	}
	state.view, state.n = view, uintptr(len(areas))
}

// Clear takes the areas away.
func Clear() { state.view, state.n = 0, 0 }
