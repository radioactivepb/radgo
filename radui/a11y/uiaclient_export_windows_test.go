package a11y

// The client side of TestWinUIATableE2E (uiatable_windows_test.go). That
// test lives in package a11y_test, because it shows a real widget.Table
// and package widget imports this one. The client is here, next to the
// COM helpers of the other end-to-end tests.

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// Client interfaces and their vtable slots (uiautomationclient.h of
// mingw-w64, IUnknown's three first).
var (
	iidIUIAutomationScrollPattern    = guid{0x88f4d42a, 0xe881, 0x459d, [8]byte{0xa7, 0x7c, 0x73, 0xbb, 0xbb, 0x7e, 0x02, 0xdc}}
	iidIUIAutomationGridPattern      = guid{0x414c3cdc, 0x856b, 0x4f5b, [8]byte{0x85, 0x38, 0x31, 0x31, 0xc6, 0x30, 0x25, 0x50}}
	iidIUIAutomationGridItemPattern  = guid{0x78f8ef57, 0x66c3, 0x4e09, [8]byte{0xbd, 0x7c, 0xe7, 0x9b, 0x20, 0x04, 0x89, 0x4d}}
	iidIUIAutomationTablePattern     = guid{0x620e691c, 0xea96, 0x4710, [8]byte{0xa8, 0x50, 0x75, 0x4b, 0x24, 0xce, 0x24, 0x17}}
	iidIUIAutomationTableItemPattern = guid{0x0b964eb3, 0xef2e, 0x4464, [8]byte{0x9c, 0x79, 0x61, 0xd6, 0x17, 0x37, 0xa2, 0x7e}}
)

const (
	slotScrollScroll           = 3
	slotScrollSetPercent       = 4
	slotScrollHorizontal       = 5
	slotScrollVertical         = 6
	slotScrollVerticalView     = 8
	slotScrollVerticallyCan    = 10
	slotGridGetItem            = 3
	slotGridRows               = 4
	slotGridColumns            = 5
	slotGridItemContainingGrid = 3
	slotGridItemRow            = 4
	slotGridItemColumn         = 5
	slotTableColumnHeaders     = 4
	slotTableMajor             = 5
	slotTableItemColumnHeaders = 4
	slotArrayLength            = 3
	slotArrayElement           = 4
)

// NeedUIA skips a test without RADUI_E2E=1.
func NeedUIA(t *testing.T) { needA0(t) }

// UIATableResult is what the client saw.
type UIATableResult struct {
	Log, Failures []string
}

// UIATableClient reads the table in window hwnd with a UI Automation
// client on its own thread. The table has rows rows named "row N" and
// "size N" in columns "Name" and "Size", more than fit the window. The
// caller keeps the window's loop running until the result arrives.
func UIATableClient(hwnd uintptr, rows int) <-chan UIATableResult {
	done := make(chan UIATableResult, 1)
	var tid atomic.Uint32
	onMTAThread(&tid, func() {
		c := &tableClient{}
		defer func() { done <- c.res }()
		c.run(hwnd, rows)
	})
	return done
}

type tableClient struct {
	res  UIATableResult
	held []uintptr // client references, released at the end
}

func (c *tableClient) logf(f string, a ...any) { c.res.Log = append(c.res.Log, fmt.Sprintf(f, a...)) }
func (c *tableClient) failf(f string, a ...any) {
	c.res.Failures = append(c.res.Failures, fmt.Sprintf(f, a...))
}

func (c *tableClient) hold(p uintptr) uintptr {
	if p != 0 {
		c.held = append(c.held, p)
	}
	return p
}

// out calls a method that returns an interface pointer.
func (c *tableClient) out(p uintptr, slot int, what string, args ...uintptr) uintptr {
	r, hr := outCall(p, slot, args...)
	if hr != sOK {
		c.failf("%s: %#x", what, uint32(hr))
		return 0
	}
	return c.hold(r)
}

func (c *tableClient) int32Of(p uintptr, slot int, what string) int32 {
	out := testMem.alloc(4)
	if hr := hresult(uint32(comCall(p, slot, out))); hr != sOK {
		c.failf("%s: %#x", what, uint32(hr))
		return -1
	}
	return *(*int32)(ptrAt(out))
}

func (c *tableClient) floatOf(p uintptr, slot int, what string) float64 {
	out := testMem.alloc(8)
	if hr := hresult(uint32(comCall(p, slot, out))); hr != sOK {
		c.failf("%s: %#x", what, uint32(hr))
		return math.NaN()
	}
	return *(*float64)(ptrAt(out))
}

// pattern returns el's pattern id as the interface iid, or 0.
func (c *tableClient) pattern(el uintptr, id int32, iid *guid, what string) uintptr {
	unk := c.out(el, slotElementGetCurrentPattern, what, uintptr(id))
	if unk == 0 {
		c.failf("%s: no pattern", what)
		return 0
	}
	return c.out(unk, 0, what+" QueryInterface", uintptr(unsafe.Pointer(iid)))
}

func (c *tableClient) name(el uintptr) string {
	if el == 0 {
		return ""
	}
	n, _ := elementName(el)
	return n
}

// names lists the names in an IUIAutomationElementArray.
func (c *tableClient) names(arr uintptr, what string) []string {
	if arr == 0 {
		return nil
	}
	var names []string
	for i := range c.int32Of(arr, slotArrayLength, what) {
		names = append(names, c.name(c.out(arr, slotArrayElement, what, uintptr(i))))
	}
	return names
}

// find searches el's subtree for an element of control type ct.
func (c *tableClient) find(walker, el uintptr, ct int32, depth int) uintptr {
	if got, _ := elementControlType(el); got == ct {
		return el
	}
	if depth == 0 {
		return 0
	}
	els, _ := children(walker, el)
	var found uintptr
	for _, k := range els {
		c.hold(k)
		if found == 0 {
			found = c.find(walker, k, ct, depth-1)
		}
	}
	return found
}

// wait polls until ok or five seconds pass: the app answers a request on
// its own loop.
func wait(ok func() bool) bool {
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func (c *tableClient) run(hwnd uintptr, rows int) {
	defer func() {
		for _, p := range c.held {
			releaseIf(p)
		}
	}()
	out := testMem.alloc(ptrSize)
	r, _, _ := procA0CoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), out)
	if hresult(uint32(r)) != sOK {
		c.failf("CoCreateInstance: %#x", r)
		return
	}
	auto := c.hold(readWord(out))
	walker := c.out(auto, slotAutomationRawViewWalker, "RawViewWalker")
	if walker == 0 {
		return
	}
	// The first look makes the adapter active; the tree follows.
	var table uintptr
	if !wait(func() bool {
		root := c.out(auto, slotAutomationElementFromHandle, "ElementFromHandle", hwnd)
		if root == 0 {
			return false
		}
		table = c.find(walker, root, uiaTableControlTypeID, 4)
		return table != 0
	}) {
		c.failf("no table element")
		return
	}

	scroll := c.pattern(table, uiaScrollPatternID, &iidIUIAutomationScrollPattern, "Scroll")
	grid := c.pattern(table, uiaGridPatternID, &iidIUIAutomationGridPattern, "Grid")
	tab := c.pattern(table, uiaTablePatternID, &iidIUIAutomationTablePattern, "Table")
	if scroll == 0 || grid == 0 || tab == 0 {
		return
	}
	percent := func() float64 { return c.floatOf(scroll, slotScrollVertical, "VerticalScrollPercent") }
	h := c.floatOf(scroll, slotScrollHorizontal, "HorizontalScrollPercent")
	v, view := percent(), c.floatOf(scroll, slotScrollVerticalView, "VerticalViewSize")
	can := c.int32Of(scroll, slotScrollVerticallyCan, "VerticallyScrollable")
	c.logf("scroll: horizontal %v, vertical %v, view size %v, vertically scrollable %d", h, v, view, can)
	if h != -1 || v != 0 || view <= 0 || view >= 100 || can == 0 {
		c.failf("scroll state: horizontal %v, vertical %v, view %v, scrollable %d", h, v, view, can)
	}

	if n, m := c.int32Of(grid, slotGridRows, "RowCount"), c.int32Of(grid, slotGridColumns, "ColumnCount"); int(n) != rows || m != 2 {
		c.failf("grid is %d by %d, want %d by 2", n, m, rows)
	}
	if major := c.int32Of(tab, slotTableMajor, "RowOrColumnMajor"); major != 0 {
		c.failf("RowOrColumnMajor = %d, want 0 (rows)", major)
	}
	heads := c.names(c.out(tab, slotTableColumnHeaders, "GetCurrentColumnHeaders"), "column headers")
	if want := []string{"Name", "Size"}; !slices.Equal(heads, want) {
		c.failf("column headers %q, want %q", heads, want)
	}

	cell := func(row, col int) uintptr {
		return c.out(grid, slotGridGetItem, fmt.Sprintf("GetItem(%d,%d)", row, col), uintptr(row), uintptr(col))
	}
	for row := range 3 {
		for col, prefix := range []string{"row", "size"} {
			el, want := cell(row, col), fmt.Sprintf("%s %d", prefix, row)
			if got := c.name(el); got != want {
				c.failf("cell (%d,%d) is %q, want %q", row, col, got, want)
				continue
			}
			gi := c.pattern(el, uiaGridItemPatternID, &iidIUIAutomationGridItemPattern, "GridItem")
			ti := c.pattern(el, uiaTableItemPatternID, &iidIUIAutomationTableItemPattern, "TableItem")
			if gi == 0 || ti == 0 {
				return
			}
			if r, k := c.int32Of(gi, slotGridItemRow, "Row"), c.int32Of(gi, slotGridItemColumn, "Column"); int(r) != row || int(k) != col {
				c.failf("cell (%d,%d) says it is at (%d,%d)", row, col, r, k)
			}
			if g := c.out(gi, slotGridItemContainingGrid, "ContainingGrid"); g != 0 {
				if ct, _ := elementControlType(g); ct != uiaTableControlTypeID {
					c.failf("containing grid has control type %d", ct)
				}
			} else {
				c.failf("no containing grid")
			}
			head := c.names(c.out(ti, slotTableItemColumnHeaders, "GetCurrentColumnHeaderItems"), "header items")
			if want := []string{[]string{"Name", "Size"}[col]}; !slices.Equal(head, want) {
				c.failf("cell (%d,%d) has headers %q, want %q", row, col, head, want)
			}
			c.logf("cell (%d,%d) %q under %q", row, col, c.name(el), head)
		}
	}

	// SetScrollPercent takes two doubles by value. SyscallN puts them in
	// the right place on amd64 and, as two words each, on 386, but not on
	// arm64, where the test pages down instead.
	switch runtime.GOARCH {
	case "amd64", "386":
		set := func(h, v float64) hresult {
			hb, vb := math.Float64bits(h), math.Float64bits(v)
			args := []uintptr{uintptr(hb), uintptr(vb)}
			if runtime.GOARCH == "386" {
				args = []uintptr{uintptr(uint32(hb)), uintptr(uint32(hb >> 32)), uintptr(uint32(vb)), uintptr(uint32(vb >> 32))}
			}
			return hresult(uint32(comCall(scroll, slotScrollSetPercent, args...)))
		}
		if hr := set(-1, 100); hr != sOK {
			c.failf("SetScrollPercent(-1, 100): %#x", uint32(hr))
			return
		}
		if !wait(func() bool { return percent() > 99 }) {
			c.failf("vertical percent %v after SetScrollPercent(-1, 100)", percent())
			return
		}
		want := fmt.Sprintf("row %d", rows-1)
		var got string
		if !wait(func() bool { got = c.name(cell(rows-1, 0)); return got == want }) {
			c.failf("last cell is %q after scrolling to the end, want %q", got, want)
		}
	default:
		// ScrollAmount_NoAmount across, ScrollAmount_LargeIncrement down.
		if hr := hresult(uint32(comCall(scroll, slotScrollScroll, scrollAmountNoAmount, scrollAmountLargeIncrement))); hr != sOK {
			c.failf("Scroll: %#x", uint32(hr))
			return
		}
		if !wait(func() bool { return percent() > 0 }) {
			c.failf("vertical percent stayed %v after Scroll", percent())
		}
	}
	c.logf("vertical percent after scrolling: %v", percent())
}
