//go:build darwin

package a11y_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

// AppKit only runs on the main thread: TestMain keeps it (package
// window's init locks it) and runs the tests elsewhere.
var mainQueue = make(chan func())

func TestMain(m *testing.M) {
	done := make(chan int)
	// Isolated from the desktop session like every package (#102).
	go func() { done <- testutil.IsolatedRun(m) }()
	for {
		select {
		case f := <-mainQueue:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

// onMain runs f on the main thread; f reports with t.Error, never
// t.Fatal.
func onMain(f func()) {
	done := make(chan struct{})
	mainQueue <- func() {
		defer close(done)
		f()
	}
	<-done
}

func pump(a *window.App, d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		for range a.PollTimeout(10 * time.Millisecond) {
		}
	}
}

// TestNSAccessibility builds elements for a tree in a real window and
// checks what AppKit reports for them, the way the accessibility server
// asks on behalf of VoiceOver.
func TestNSAccessibility(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		nodes := map[uint64]*a11y.Node{
			1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2, 3}},
			2: {ID: 2, Role: a11y.RoleButton, Name: "OK", States: a11y.Focusable | a11y.Focused,
				Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}, Actions: []a11y.Action{a11y.Click}},
			3: {ID: 3, Role: a11y.RoleNone, Children: []uint64{4, 6}, Bounds: gfx.Rect{X: 0, Y: 50, W: 300, H: 150}},
			4: {ID: 4, Role: a11y.RoleGroup, Name: "Options", Children: []uint64{5}, Bounds: gfx.Rect{X: 100, Y: 60, W: 200, H: 100}},
			5: {ID: 5, Role: a11y.RoleSlider, Name: "Volume", Bounds: gfx.Rect{X: 110, Y: 70, W: 100, H: 20},
				Value: &a11y.Value{Min: 0, Max: 10, Step: 1, Now: 3}, Actions: []a11y.Action{a11y.Increment, a11y.Decrement}},
			6: {ID: 6, Role: a11y.RoleTextField, Name: "Name", Bounds: gfx.Rect{X: 10, Y: 170, W: 200, H: 24},
				Text: &a11y.Text{Value: "héllo 😀", Caret: 3, SelStart: 3, SelEnd: 3}},
		}
		tree := &a11y.Tree{Root: 1, Nodes: nodes, Focus: 2}
		ad.Update(1, tree)

		view := darwin.ID(w.Native())
		kids := view.Send("accessibilityChildren")
		if n := kids.SendUint("count"); n != 3 {
			t.Errorf("view has %d children, want 3 (button, group, text field)", n)
			return
		}
		button, group, field := kids.Send("objectAtIndex:", 0), kids.Send("objectAtIndex:", 1), kids.Send("objectAtIndex:", 2)
		check := func(what string, got, want string) {
			if got != want {
				t.Errorf("%s = %q, want %q", what, got, want)
			}
		}
		check("button role", button.Send("accessibilityRole").GoString(), "AXButton")
		check("button label", button.Send("accessibilityLabel").GoString(), "OK")
		if !button.SendBool("isAccessibilityElement") || !group.SendBool("isAccessibilityElement") {
			t.Error("elements are not accessibility elements: VoiceOver would skip them")
		}
		check("group role", group.Send("accessibilityRole").GoString(), "AXGroup")
		check("field role", field.Send("accessibilityRole").GoString(), "AXTextField")
		check("field value", field.Send("accessibilityValue").GoString(), "héllo 😀")
		if loc := field.SendUint("accessibilitySelectedTextRange"); loc != 2 {
			t.Errorf("caret at %d, want 2 (UTF-16)", loc)
		}
		if n := field.SendUint("accessibilityNumberOfCharacters"); n != 8 {
			t.Errorf("field has %d characters, want 8 (UTF-16)", n)
		}
		slider := group.Send("accessibilityChildren").Send("objectAtIndex:", 0)
		check("slider role", slider.Send("accessibilityRole").GoString(), "AXSlider")
		if v := slider.Send("accessibilityValue").SendFloat("doubleValue"); v != 3 {
			t.Errorf("slider value %v", v)
		}
		if v := slider.Send("accessibilityMaxValue").SendFloat("doubleValue"); v != 10 {
			t.Errorf("slider max %v", v)
		}

		// Frames: screen rectangles in the window, y up.
		cf := view.Send("window").SendRect("contentRectForFrameRect:", view.Send("window").SendRect("frame"))
		bf := button.SendRect("accessibilityFrame")
		if bf.Origin.X != cf.Origin.X+10 || bf.Origin.Y != cf.Origin.Y+200-40 || bf.Size.W != 80 || bf.Size.H != 30 {
			t.Errorf("button frame %+v in content %+v", bf, cf)
		}
		sf := slider.SendRect("accessibilityFrame")
		if sf.Origin.X != cf.Origin.X+110 || sf.Origin.Y != cf.Origin.Y+200-90 {
			t.Errorf("slider frame %+v in content %+v", sf, cf)
		}
		if p := slider.Send("accessibilityParent"); p != group {
			t.Errorf("slider parent %v, want group %v", p, group)
		}

		// Focus: AppKit reports the focused element through the view.
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		if view.Send("window").SendBool("isKeyWindow") {
			if f := nsapp.Send("accessibilityFocusedUIElement"); f != button {
				t.Errorf("focused element %v, want the button %v", f, button)
			}
		} else {
			t.Log("window isn't key; focus not checked")
		}

		// Actions come back as requests once the window polls.
		if !button.SendBool("accessibilityPerformPress") {
			t.Error("press said NO")
		}
		slider.SendBool("accessibilityPerformIncrement")
		pump(app, 50*time.Millisecond)
		if len(reqs) != 2 || reqs[0] != (a11y.Request{Window: 1, Node: 2, Kind: a11y.DoAction, Action: a11y.Click}) ||
			reqs[1].Node != 5 || reqs[1].Action != a11y.Increment {
			t.Errorf("requests %+v", reqs)
		}

		// A new tree changes elements in place and drops removed ones.
		n2 := map[uint64]*a11y.Node{}
		for id, n := range nodes {
			c := *n
			n2[id] = &c
		}
		n2[2].Name = "Done"
		n2[5].Value = &a11y.Value{Min: 0, Max: 10, Step: 1, Now: 4}
		n2[3].Children = []uint64{4}
		delete(n2, 6)
		ad.Update(1, &a11y.Tree{Root: 1, Nodes: n2, Focus: 2})
		kids = view.Send("accessibilityChildren")
		if kids.SendUint("count") != 2 || kids.Send("objectAtIndex:", 0) != button {
			t.Errorf("after update: %d children", kids.SendUint("count"))
		}
		check("renamed button", button.Send("accessibilityLabel").GoString(), "Done")
		if v := slider.Send("accessibilityValue").SendFloat("doubleValue"); v != 4 {
			t.Errorf("slider value after update %v", v)
		}

		ad.Remove(1)
		w.Close()
		pump(app, 100*time.Millisecond)
	})
}

// TestTwoAdaptersFocus checks that two Adapters, each with its own
// window, answer each its own focused element through its view, in
// whatever order they update (issue #7).
func TestTwoAdaptersFocus(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		var views [2]darwin.ID
		var ads [2]*a11y.Adapter
		for i := range ads {
			w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 100})
			if err != nil {
				t.Error(err)
				return
			}
			views[i] = darwin.ID(w.Native())
			ads[i], err = a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
			if err != nil {
				t.Error(err)
				return
			}
			defer ads[i].Close()
		}
		pump(app, 200*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		tree := func(name string) *a11y.Tree {
			return &a11y.Tree{Root: 1, Focus: 2, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Children: []uint64{2}},
				2: {ID: 2, Role: a11y.RoleButton, Name: name, States: a11y.Focusable | a11y.Focused,
					Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
			}}
		}
		ads[0].Update(1, tree("first"))
		ads[1].Update(1, tree("second"))
		ads[0].Update(1, tree("first")) // the last to poll must not win
		for i, want := range []string{"first", "second"} {
			f := views[i].Send("accessibilityFocusedUIElement")
			if got := f.Send("accessibilityLabel").GoString(); f == 0 || got != want {
				t.Errorf("window %d: focused element %v labelled %q, want %q", i, f, got, want)
			}
		}
		ads[1].Update(1, &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{1: {ID: 1, Role: a11y.RoleWindow}}})
		if f, win := views[1].Send("accessibilityFocusedUIElement"), views[1].Send("window"); f != win {
			t.Errorf("window 1 with no focus answers %v, want its window %v", f, win)
		}
	})
}

// TestCloseReleasesViews checks that once an Adapter is closed, or a
// window removed, a view that is still alive no longer answers with the
// adapter's elements nor keeps the focused one (issue #24), and that
// Remove after the window closed does not touch the gone view.
func TestCloseReleasesViews(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		var wins [3]*window.Window
		for i := range wins {
			w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 100})
			if err != nil {
				t.Error(err)
				return
			}
			wins[i] = w
		}
		pump(app, 200*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(win uint32) uintptr { return wins[win].Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		tree := &a11y.Tree{Root: 1, Focus: 2, Nodes: map[uint64]*a11y.Node{
			1: {ID: 1, Role: a11y.RoleWindow, Children: []uint64{2}},
			2: {ID: 2, Role: a11y.RoleButton, Name: "OK", States: a11y.Focusable | a11y.Focused,
				Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
		}}
		var views [3]darwin.ID
		for i, w := range wins {
			views[i] = darwin.ID(w.Native())
			ad.Update(uint32(i), tree)
			if f := views[i].Send("accessibilityFocusedUIElement"); f.Send("accessibilityLabel").GoString() != "OK" {
				t.Errorf("window %d: focused element %v before close", i, f)
				return
			}
		}
		released := func(what string, v darwin.ID) {
			if n := v.Send("accessibilityChildren").SendUint("count"); n != 0 {
				t.Errorf("%s: view still has %d children", what, n)
			}
			if f, win := v.Send("accessibilityFocusedUIElement"), v.Send("window"); f != win {
				t.Errorf("%s: view answers %v, want its window %v", what, f, win)
			}
		}
		// Window 2 closes first: Remove must not touch its view.
		wins[2].Close()
		pump(app, 50*time.Millisecond)
		ad.Remove(2)
		ad.Remove(0)
		released("Remove", views[0])
		if f := views[1].Send("accessibilityFocusedUIElement"); f.Send("accessibilityLabel").GoString() != "OK" {
			t.Errorf("Remove of window 0 changed window 1's answer to %v", f)
		}
		ad.Close()
		released("Close", views[1])
	})
}

// TestUpdateAfterClose checks that an update of one window leaves the view of
// another alone that is closed and not removed yet: AppKit may have freed it,
// and a message to it crashed the program.
func TestUpdateAfterClose(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		var wins [2]*window.Window
		for i := range wins {
			w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 100})
			if err != nil {
				t.Error(err)
				return
			}
			wins[i] = w
		}
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(win uint32) uintptr { return wins[win].Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		tree := &a11y.Tree{Root: 1, Focus: 2, Nodes: map[uint64]*a11y.Node{
			1: {ID: 1, Role: a11y.RoleWindow, Children: []uint64{2}},
			2: {ID: 2, Role: a11y.RoleButton, Name: "OK", States: a11y.Focusable | a11y.Focused,
				Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
		}}
		ad.Update(0, tree)
		ad.Update(1, tree)
		wins[1].Close()
		pump(app, 50*time.Millisecond)
		ad.Update(0, tree)
		if got := ad.Windows(); !slices.Equal(got, []uint32{0}) {
			t.Errorf("after window 1 closed the adapter serves windows %v, want only 0", got)
		}
		ad.Remove(1)
	})
}

// TestTreeRowDisclose checks that VoiceOver's disclosure command on an
// outline row (setting its disclosed attribute) comes back as Expand or
// Collapse, and that the adapter's own updates of the attribute do not
// (issue #9).
func TestTreeRowDisclose(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		row := func(expanded bool) *a11y.Tree {
			n := &a11y.Node{ID: 3, Role: a11y.RoleTreeItem, Name: "src", Level: 1, States: a11y.Expandable,
				Bounds: gfx.Rect{W: 200, H: 20}, Actions: []a11y.Action{a11y.Click, a11y.Expand}}
			if expanded {
				n.States |= a11y.Expanded
				n.Actions[1] = a11y.Collapse
			}
			return &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2}},
				2: {ID: 2, Role: a11y.RoleTree, Children: []uint64{3}, Bounds: gfx.Rect{W: 200, H: 100}},
				3: n,
			}}
		}
		ad.Update(1, row(false))
		elem := darwin.ID(w.Native()).Send("accessibilityChildren").Send("objectAtIndex:", 0).
			Send("accessibilityChildren").Send("objectAtIndex:", 0)
		if r := elem.Send("accessibilityRole").GoString(); r != "AXRow" {
			t.Errorf("row role %q", r)
		}
		if elem.SendBool("isAccessibilityDisclosed") {
			t.Error("collapsed row says disclosed")
		}
		if !elem.SendBool("isAccessibilitySelectorAllowed:", darwin.Sel("setAccessibilityDisclosed:")) {
			t.Error("a row that can be expanded does not say so")
		}
		elem.Send("setAccessibilityDisclosed:", true)
		pump(app, 50*time.Millisecond)
		if len(reqs) != 1 || reqs[0] != (a11y.Request{Window: 1, Node: 3, Kind: a11y.DoAction, Action: a11y.Expand}) {
			t.Errorf("after disclose: requests %+v, want one Expand", reqs)
		}
		// The app expands the row; the adapter's update sets the
		// attribute without a request of its own.
		reqs = nil
		ad.Update(1, row(true))
		pump(app, 50*time.Millisecond)
		if !elem.SendBool("isAccessibilityDisclosed") {
			t.Error("expanded row does not say disclosed")
		}
		if len(reqs) != 0 {
			t.Errorf("update made requests %+v", reqs)
		}
		elem.Send("setAccessibilityDisclosed:", false)
		pump(app, 50*time.Millisecond)
		if len(reqs) != 1 || reqs[0].Action != a11y.Collapse {
			t.Errorf("after undisclose: requests %+v, want one Collapse", reqs)
		}
		ad.Remove(1)
	})
}

// TestRowsE2E checks that trees and tables name their rows, for without them
// VoiceOver calls them empty (#246).
func TestRowsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		// A tree, src with children or closed, and a table whose rows
		// are in a node of their own, as package widget has them.
		tree := func(open bool) *a11y.Tree {
			box := gfx.Rect{W: 200, H: 20}
			row := func(id uint64, name string, level int) *a11y.Node {
				return &a11y.Node{ID: id, Role: a11y.RoleTreeItem, Name: name, Level: level, Bounds: box}
			}
			nodes := map[uint64]*a11y.Node{
				1:  {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2, 10, 20}},
				2:  {ID: 2, Role: a11y.RoleTree, Name: "Files", Children: []uint64{3, 6}, Bounds: gfx.Rect{W: 200, H: 100}},
				3:  row(3, "src", 1),
				6:  row(6, "go.mod", 1),
				10: {ID: 10, Role: a11y.RoleTable, Name: "Sizes", Children: []uint64{11, 12}, Bounds: gfx.Rect{Y: 100, W: 200, H: 100}},
				11: {ID: 11, Role: a11y.RoleColumnHeader, Name: "Size", Bounds: box},
				12: {ID: 12, Role: a11y.RoleNone, Children: []uint64{13, 14}, Bounds: box},
				13: {ID: 13, Role: a11y.RoleTableRow, Name: "one", Bounds: box},
				14: {ID: 14, Role: a11y.RoleTableRow, Name: "two", Bounds: box, States: a11y.Selected},
				20: {ID: 20, Role: a11y.RoleTable, Name: "December", Children: []uint64{21}, Bounds: box},
				21: {ID: 21, Role: a11y.RoleTableCell, Name: "December 23", Bounds: box, States: a11y.Selected},
			}
			if open {
				nodes[2].Children = []uint64{3, 4, 5, 6}
				nodes[4], nodes[5] = row(4, "main.go", 2), row(5, "util.go", 2)
			}
			return &a11y.Tree{Root: 1, Nodes: nodes}
		}
		names := func(rows darwin.ID) string {
			var out []string
			for i := range rows.SendUint("count") {
				out = append(out, rows.Send("objectAtIndex:", int(i)).Send("accessibilityLabel").GoString())
			}
			return strings.Join(out, " ")
		}
		check := func(what string, e darwin.ID, sel, want string) {
			t.Helper()
			if got := names(e.Send(sel)); got != want {
				t.Errorf("%s: %s %q, want %q", what, sel, got, want)
			}
		}
		ad.Update(1, tree(false))
		kids := darwin.ID(w.Native()).Send("accessibilityChildren")
		files, sizes := kids.Send("objectAtIndex:", 0), kids.Send("objectAtIndex:", 1)
		src := files.Send("accessibilityChildren").Send("objectAtIndex:", 0)
		month := kids.Send("objectAtIndex:", 2)
		day := month.Send("accessibilityChildren").Send("objectAtIndex:", 0)
		if m, d := month.Send("accessibilityRole").GoString(), day.Send("accessibilityRole").GoString(); m != "AXGroup" || d != "AXButton" || !day.SendBool("isAccessibilitySelected") {
			t.Errorf("a calendar is %q of %q, want a group of buttons, the day selected", m, d)
		}
		check("closed", files, "accessibilityRows", "src go.mod")
		check("closed", src, "accessibilityDisclosedRows", "")
		check("table", sizes, "accessibilityRows", "one two")
		check("table", sizes, "accessibilitySelectedRows", "two")
		check("table", sizes, "accessibilityColumnHeaderUIElements", "Size")

		ad.Update(1, tree(true))
		check("open", files, "accessibilityRows", "src main.go util.go go.mod")
		check("open", files, "accessibilityVisibleRows", "src main.go util.go go.mod")
		check("open", src, "accessibilityDisclosedRows", "main.go util.go")
		util := files.Send("accessibilityRows").Send("objectAtIndex:", 2)
		if by, i := util.Send("accessibilityDisclosedByRow"), util.SendUint("accessibilityIndex"); by != src || i != 2 {
			t.Errorf("util.go is under %v at %d, want src, %v, at 2", by, i, src)
		}

		// Each row has one cell with its text, and keeps it.
		cell := src.Send("accessibilityChildren").Send("objectAtIndex:", 0)
		text := cell.Send("accessibilityChildren").Send("objectAtIndex:", 0)
		if n, role, s := src.Send("accessibilityChildren").SendUint("count"), cell.Send("accessibilityRole").GoString(), text.Send("accessibilityValue").GoString(); n != 1 || role != "AXCell" || s != "src" {
			t.Errorf("src has %d children, the first %q with the text %q; want one AXCell with src", n, role, s)
		}
		if r, c := src.SendRect("accessibilityFrame"), cell.SendRect("accessibilityFrame"); r != c {
			t.Errorf("the cell is at %+v, its row at %+v", c, r)
		}

		// A row somebody keeps, once gone, leads nowhere.
		util.Retain()
		utilCell := util.Send("accessibilityChildren").Send("objectAtIndex:", 0).Retain()
		ad.Update(1, tree(false))
		check("closed again", files, "accessibilityRows", "src go.mod")
		check("closed again", src, "accessibilityDisclosedRows", "")
		if p, by, kids, up := util.Send("accessibilityParent"), util.Send("accessibilityDisclosedByRow"), util.Send("accessibilityChildren").SendUint("count"), utilCell.Send("accessibilityParent"); p != 0 || by != 0 || kids != 0 || up != 0 {
			t.Errorf("the row that is gone has parent %v, is under %v and has %d children; its cell has parent %v", p, by, kids, up)
		}
		util.Release()
		utilCell.Release()
		if src.Send("accessibilityChildren").Send("objectAtIndex:", 0) != cell {
			t.Error("src has another cell")
		}
		ad.Remove(1)
	})
}

// TestTableCellsE2E checks a table whose rows open and close, a part of whose
// rows is in the tree, as an assistive technology sees it from outside:
// rows know their place among all, cells have their column and a text, and
// what is out of view can be asked to scroll into it (#249).
func TestTableCellsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		o := observe(t, "AXRowExpanded")
		if o == nil {
			return
		}
		defer o.close()

		// Rows 41 to 43 of 100, the last out of view; the first is open.
		box := gfx.Rect{W: 200, H: 20}
		nodes := map[uint64]*a11y.Node{
			1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2}},
			2: {ID: 2, Role: a11y.RoleTable, Name: "Sizes", Children: []uint64{3, 4, 5}, Bounds: gfx.Rect{W: 200, H: 60}, Grid: &a11y.Grid{Rows: 100, Cols: 2}},
			3: {ID: 3, Role: a11y.RoleColumnHeader, Name: "Name", Bounds: box},
			4: {ID: 4, Role: a11y.RoleColumnHeader, Name: "Size", Bounds: box},
			5: {ID: 5, Role: a11y.RoleNone, Children: []uint64{10, 20, 30}, Bounds: gfx.Rect{Y: 20, W: 200, H: 40}},
		}
		for i, name := range []string{"src", "main.go", "util.go"} {
			id := uint64(10 * (i + 1))
			b := gfx.Rect{Y: float64(20 * (i + 1)), W: 200, H: 20}
			row := &a11y.Node{ID: id, Role: a11y.RoleTableRow, Name: name + ", 1 KB", Level: min(i+1, 2), Pos: 41 + i, SetSize: 100, Bounds: b, Children: []uint64{id + 1, id + 2}}
			if i == 0 {
				row.States, row.Actions = a11y.Expandable|a11y.Expanded, []a11y.Action{a11y.Collapse}
			}
			if i == 2 {
				row.States = a11y.Offscreen
			}
			nodes[id] = row
			for c, s := range []string{name, "1 KB"} {
				k := id + 1 + uint64(c)
				nodes[k] = &a11y.Node{ID: k, Role: a11y.RoleTableCell, Name: s, States: row.States & a11y.Offscreen, Cell: &a11y.Cell{Row: 40 + i, Col: c},
					Bounds: gfx.Rect{X: float64(100 * c), Y: b.Y, W: 100, H: 20}, Actions: []a11y.Action{a11y.Click}}
			}
		}
		ad.Update(1, &a11y.Tree{Root: 1, Nodes: nodes})
		pump(app, 50*time.Millisecond)

		rows := axAttr(axAttr(axAttr(o.app, "AXWindows").Send("objectAtIndex:", 0), "AXChildren").Send("objectAtIndex:", 0), "AXRows")
		if n := rows.SendUint("count"); n != 100 {
			t.Errorf("%d rows, want 100: VoiceOver takes a row's AXIndex for its place among them", n)
			return
		}
		src, last := rows.Send("objectAtIndex:", 40), rows.Send("objectAtIndex:", 42)
		outline := axAttr(src, "AXParent")
		if r, sub := axAttr(outline, "AXRole").GoString(), axAttr(src, "AXSubrole").GoString(); r != "AXOutline" || sub != "AXOutlineRow" {
			t.Errorf("a table of rows that open is %q of %q", r, sub)
		}
		if n := axAttr(outline, "AXVisibleRows").SendUint("count"); n != 2 {
			t.Errorf("%d rows in view, want 2", n)
		}
		if i, l := axAttr(last, "AXIndex").Send("integerValue"), axAttr(last, "AXDisclosureLevel").Send("integerValue"); i != 42 || l != 1 {
			t.Errorf("the last row has index %d and level %d, want 42 and 1", i, l)
		}
		if n := axAttr(src, "AXDisclosedRows").SendUint("count"); n != 2 {
			t.Errorf("src discloses %d rows, want 2", n)
		}
		cells := axAttr(last, "AXChildren")
		if n := cells.SendUint("count"); n != 2 {
			t.Errorf("%d cells, want 2", n)
			return
		}
		size := cells.Send("objectAtIndex:", 1)
		text := axAttr(size, "AXChildren").Send("objectAtIndex:", 0)
		if r, s := axAttr(size, "AXRole").GoString(), axAttr(text, "AXValue").GoString(); r != "AXCell" || s != "1 KB" {
			t.Errorf("the second cell is %q with %q", r, s)
		}
		t.Logf("table:\n%s\nrow:\n%s\ncell:\n%s", axDump(outline), axDump(last), axDump(size))

		act := func(e darwin.ID, name string) {
			if err := int32(ffi.Call(darwin.Func("AXUIElementPerformAction"), uintptr(e), uintptr(darwin.String(name)))); err != 0 {
				t.Errorf("%s: error %d", name, err)
			}
			pump(app, 50*time.Millisecond)
		}
		for _, c := range []struct {
			what string
			e    darwin.ID
			act  string
			want a11y.Request
		}{
			{"row", last, "AXScrollToVisible", a11y.Request{Window: 1, Node: 30, Kind: a11y.ScrollIntoView}},
			{"cell", size, "AXScrollToVisible", a11y.Request{Window: 1, Node: 32, Kind: a11y.ScrollIntoView}},
			{"text", text, "AXScrollToVisible", a11y.Request{Window: 1, Node: 32, Kind: a11y.ScrollIntoView}},
			{"cell", size, "AXPress", a11y.Request{Window: 1, Node: 32, Kind: a11y.DoAction, Action: a11y.Click}},
		} {
			var names darwin.ID
			ffi.Call(darwin.Func("AXUIElementCopyActionNames"), uintptr(c.e), uintptr(unsafe.Pointer(&names)))
			if !names.SendBool("containsObject:", darwin.String(c.act)) {
				t.Errorf("%s: actions %s, want %s", c.what, names.Send("description").GoString(), c.act)
			}
			names.Release()
			reqs = nil
			act(c.e, c.act)
			if len(reqs) != 1 || reqs[0] != c.want {
				t.Errorf("%s, %s: requests %+v, want %+v", c.what, c.act, reqs, c.want)
			}
		}
		// A table of 100,000 rows that scrolls: each step has a new array.
		nodes[2].Grid.Rows = 100_000
		start := time.Now()
		for i := range 50 {
			for k := range 3 {
				row := *nodes[uint64(10*(k+1))]
				row.Pos, row.SetSize = 5000+i+k, 100_000
				nodes[row.ID] = &row
			}
			ad.Update(1, &a11y.Tree{Root: 1, Nodes: nodes})
		}
		if d := time.Since(start) / 50; d > 20*time.Millisecond {
			t.Errorf("a step in a table of 100,000 rows takes %v", d)
		} else {
			t.Logf("a step in a table of 100,000 rows takes %v", d)
		}
		ad.Remove(1)
	})
}

// TestListRowsE2E checks a list a part of whose rows is in the tree, as an
// assistive technology sees it from outside: a table with a place for every
// row, each with a cell, with the row's widgets in it or a text; and that
// a row keeps its cell when its widgets come and go (#272).
func TestListRowsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		o := observe(t, "AXFocusedUIElementChanged")
		if o == nil {
			return
		}
		defer o.close()

		// Rows 41 to 43 of 500, of which those from first on and before last
		// are in view, with a button each. The buttons are recycled.
		// Row 41 is a section's header.
		tree := func(first, last, total int) *a11y.Tree {
			nodes := map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2}},
				2: {ID: 2, Role: a11y.RoleList, Name: "Tasks", Bounds: gfx.Rect{W: 200, H: 60}},
			}
			for i := 41; i <= 43 && i <= total; i++ {
				id := uint64(i * 10)
				b := gfx.Rect{Y: float64(20 * (i - 41)), W: 200, H: 20}
				n := &a11y.Node{ID: id, Role: a11y.RoleListItem, Name: fmt.Sprint("Task ", i), Pos: i, SetSize: total, Bounds: b, Actions: []a11y.Action{a11y.Click}}
				if i == 41 {
					n.Role, n.Level, n.Actions = a11y.RoleHeading, 2, nil
				} else if i >= first && i < last {
					k := uint64(1000 + i%2)
					n.Children = []uint64{k}
					nodes[k] = &a11y.Node{ID: k, Role: a11y.RoleButton, Name: fmt.Sprint("Edit ", i), Bounds: gfx.Rect{X: 100, Y: b.Y, W: 100, H: 20}, Actions: []a11y.Action{a11y.Click}}
				} else {
					n.States = a11y.Offscreen
				}
				nodes[id] = n
				nodes[2].Children = append(nodes[2].Children, id)
			}
			return &a11y.Tree{Root: 1, Nodes: nodes}
		}
		at := func(a darwin.ID, i int) darwin.ID {
			if uint64(i) >= a.SendUint("count") {
				return 0
			}
			return a.Send("objectAtIndex:", i)
		}
		// step shows a tree, checks what rows 41 to 43 have in their cells
		// and returns the list.
		step := func(what string, tr *a11y.Tree, want ...string) darwin.ID {
			t.Helper()
			ad.Update(1, tr)
			pump(app, 50*time.Millisecond)
			list := at(axAttr(at(axAttr(o.app, "AXWindows"), 0), "AXChildren"), 0)
			rows := axAttr(list, "AXRows")
			var got []string
			for i := 40; i < 43; i++ {
				row := at(rows, i)
				cells := axAttr(row, "AXChildren")
				in := axAttr(at(cells, 0), "AXChildren")
				kid := at(in, 0)
				s := axAttr(kid, "AXDescription").GoString()
				if v := axAttr(kid, "AXValue"); s == "" && v.SendBool("isKindOfClass:", darwin.Class("NSString")) {
					s = v.GoString()
				}
				got = append(got, fmt.Sprint(axAttr(at(cells, 0), "AXRole").GoString(), " ", axAttr(kid, "AXRole").GoString(), " ", s))
				if x, n := axAttr(row, "AXIndex").SendUint("integerValue"), cells.SendUint("count"); x != uint64(i) || n != 1 {
					t.Errorf("%s: row %d has index %d and %d cells", what, i, x, n)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: rows %q, want %q", what, got, want)
			}
			return list
		}
		list := step("two in view", tree(41, 43, 500),
			"AXCell AXHeading Task 41", "AXCell AXButton Edit 42", "AXCell AXStaticText Task 43")
		called := darwin.ID(ffi.Call(darwin.Func("NSAccessibilityRoleDescription"), uintptr(darwin.String("AXList")), 0)).GoString()
		if r, d, n := axAttr(list, "AXRole").GoString(), axAttr(list, "AXRoleDescription").GoString(), axAttr(list, "AXRows").SendUint("count"); r != "AXTable" || d != called || n != 500 {
			t.Errorf("the list is %q, %q, with %d rows; want an AXTable, %q, with 500", r, d, n, called)
		}
		t.Logf("list:\n%s\nrow:\n%s", axDump(list), axDump(at(axAttr(list, "AXRows"), 41)))

		// The client keeps what its cursor is on.
		row := at(axAttr(list, "AXRows"), 42)
		cell := at(axAttr(row, "AXChildren"), 0)
		text := at(axAttr(cell, "AXChildren"), 0)
		for _, c := range []struct {
			e    darwin.ID
			act  string
			want a11y.Request
		}{
			{cell, "AXScrollToVisible", a11y.Request{Window: 1, Node: 430, Kind: a11y.ScrollIntoView}},
			{text, "AXScrollToVisible", a11y.Request{Window: 1, Node: 430, Kind: a11y.ScrollIntoView}},
			{text, "AXPress", a11y.Request{Window: 1, Node: 430, Kind: a11y.DoAction, Action: a11y.Click}},
		} {
			reqs = nil
			if err := int32(ffi.Call(darwin.Func("AXUIElementPerformAction"), uintptr(c.e), uintptr(darwin.String(c.act)))); err != 0 {
				t.Errorf("%s: error %d", c.act, err)
			}
			pump(app, 50*time.Millisecond)
			if len(reqs) != 1 || reqs[0] != c.want {
				t.Errorf("%s: requests %+v, want %+v", c.act, reqs, c.want)
			}
		}
		same := func(what string) {
			t.Helper()
			now := at(axAttr(row, "AXChildren"), 0)
			if now == 0 || ffi.Call(darwin.Func("CFEqual"), uintptr(now), uintptr(cell))&0xff == 0 {
				t.Errorf("%s: the row has another cell", what)
			}
		}
		step("scrolled down", tree(43, 44, 500),
			"AXCell AXHeading Task 41", "AXCell AXStaticText Task 42", "AXCell AXButton Edit 43")
		same("scrolled down")
		step("all in view", tree(41, 44, 500),
			"AXCell AXHeading Task 41", "AXCell AXButton Edit 42", "AXCell AXButton Edit 43")
		step("back up", tree(41, 43, 500),
			"AXCell AXHeading Task 41", "AXCell AXButton Edit 42", "AXCell AXStaticText Task 43")
		same("back up")

		// Emptied, it is a list, and what is kept of its rows leads nowhere.
		for range 20 {
			ad.Update(1, tree(41, 43, 0))
			pump(app, 10*time.Millisecond)
			for _, e := range []darwin.ID{row, cell, text} {
				for _, name := range []string{"AXParent", "AXWindow", "AXPosition", "AXChildren", "AXSelected"} {
					axAttr(e, name)
				}
			}
			if r := axAttr(at(axAttr(at(axAttr(o.app, "AXWindows"), 0), "AXChildren"), 0), "AXRole").GoString(); r != "AXList" {
				t.Errorf("an empty list is %q", r)
			}
			list = step("filled again", tree(41, 44, 500),
				"AXCell AXHeading Task 41", "AXCell AXButton Edit 42", "AXCell AXButton Edit 43")
			row = at(axAttr(list, "AXRows"), 42)
			cell = at(axAttr(row, "AXChildren"), 0)
			text = at(axAttr(cell, "AXChildren"), 0)
		}
		ad.Remove(1)
	})
}

// TestRowsGoneE2E replaces a tree while a row of it has the keyboard and an
// assistive technology holds the row and its cell, as VoiceOver does when
// another tab opens. The app must live on: a test version of #246 did not.
func TestRowsGoneE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		o := observe(t, "AXFocusedUIElementChanged", "AXRowExpanded")
		if o == nil {
			return
		}
		defer o.close()

		page := func(id uint64, box, row a11y.Role, names ...string) *a11y.Tree {
			b := gfx.Rect{W: 200, H: 200}
			t := &a11y.Tree{Root: 1, Focus: id + 1, Nodes: map[uint64]*a11y.Node{
				1:  {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{id}},
				id: {ID: id, Role: box, Name: "Rows", Bounds: b},
			}}
			for i, s := range names {
				k := id + 1 + uint64(i)
				t.Nodes[id].Children = append(t.Nodes[id].Children, k)
				t.Nodes[k] = &a11y.Node{ID: k, Role: row, Name: s, Level: 1, States: a11y.Focusable, Bounds: gfx.Rect{Y: float64(20 * i), W: 200, H: 20}}
			}
			return t
		}
		for range 20 {
			ad.Update(1, page(10, a11y.RoleTree, a11y.RoleTreeItem, "src", "docs", "go.mod"))
			pump(app, 10*time.Millisecond)
			row := axAttr(o.app, "AXFocusedUIElement")
			cell := axAttr(row, "AXChildren").Send("objectAtIndex:", 0)
			if r := axAttr(cell, "AXRole").GoString(); r != "AXCell" {
				t.Errorf("the focused row has a child %q, want its AXCell", r)
				return
			}
			ad.Update(1, page(20, a11y.RoleTable, a11y.RoleTableRow, "one", "two"))
			for _, e := range []darwin.ID{row, cell} {
				for _, name := range []string{"AXParent", "AXWindow", "AXTopLevelUIElement", "AXFocused", "AXPosition", "AXChildren", "AXSelected"} {
					axAttr(e, name)
				}
			}
			axDump(axAttr(o.app, "AXFocusedUIElement"))
			o.take(app)
		}
		if n := axAttr(axAttr(o.app, "AXFocusedUIElement"), "AXDescription").GoString(); n != "one" {
			t.Errorf("the focus is on %q, want the table's row one", n)
		}
		ad.Remove(1)
	})
}

// TestSetFocusE2E checks that an assistive technology can move the keyboard
// focus to an element that takes it, a text area or not, and that the
// adapter's own updates of the focus make no request (#244).
func TestSetFocusE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "a11y", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(app, 200*time.Millisecond)
		var reqs []a11y.Request
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			OnRequest: func(r a11y.Request) { reqs = append(reqs, r) },
			Native:    func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		tree := func(focus uint64, button a11y.State) *a11y.Tree {
			t := &a11y.Tree{Root: 1, Focus: focus, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "a11y", Children: []uint64{2, 3, 4}},
				2: {ID: 2, Role: a11y.RoleTextArea, Name: "Message", States: a11y.Focusable | a11y.Editable | a11y.Multiline,
					Bounds: gfx.Rect{W: 200, H: 40}, Text: &a11y.Text{}},
				3: {ID: 3, Role: a11y.RoleButton, Name: "Send", States: button, Bounds: gfx.Rect{Y: 40, W: 80, H: 20}},
				4: {ID: 4, Role: a11y.RoleLabel, Name: "Hint", Bounds: gfx.Rect{Y: 60, W: 80, H: 20}},
			}}
			if n := t.Nodes[focus]; n != nil {
				n.States |= a11y.Focused
			}
			return t
		}
		ad.Update(1, tree(0, a11y.Disabled))
		kids := darwin.ID(w.Native()).Send("accessibilityChildren")
		area, button, label := kids.Send("objectAtIndex:", 0), kids.Send("objectAtIndex:", 1), kids.Send("objectAtIndex:", 2)
		const set = "setAccessibilityFocused:"
		allowed := func(e darwin.ID) bool { return e.SendBool("isAccessibilitySelectorAllowed:", darwin.Sel(set)) }
		if !allowed(area) || allowed(button) || allowed(label) {
			t.Errorf("focus settable: area %v, disabled button %v, label %v; want only the area", allowed(area), allowed(button), allowed(label))
		}
		ask := func(what string, e darwin.ID, on bool, want ...uint64) {
			t.Helper()
			reqs = nil
			e.Send(set, on)
			pump(app, 50*time.Millisecond)
			ok := len(reqs) == len(want)
			for i := range min(len(reqs), len(want)) {
				ok = ok && reqs[i] == a11y.Request{Window: 1, Node: want[i], Kind: a11y.DoAction, Action: a11y.Focus}
			}
			if !ok {
				t.Errorf("%s: requests %+v, want Focus of %v", what, reqs, want)
			}
		}
		ask("area", area, true, 2)
		ask("area, off", area, false)
		ask("disabled button", button, true)
		ask("label", label, true)

		// The app moves the focus: no requests of the adapter's own.
		reqs = nil
		ad.Update(1, tree(2, a11y.Focusable))
		pump(app, 50*time.Millisecond)
		if !area.SendBool("isAccessibilityFocused") {
			t.Error("the focused area does not say so")
		}
		if darwin.ID(w.Native()).Send("accessibilityChildren").Send("objectAtIndex:", 1) != button || !allowed(button) {
			t.Error("the button, enabled, is another element or takes no focus")
		}
		ad.Update(1, tree(3, a11y.Focusable))
		pump(app, 50*time.Millisecond)
		if area.SendBool("isAccessibilityFocused") || !button.SendBool("isAccessibilityFocused") {
			t.Error("the focus did not move from the area to the button")
		}
		if len(reqs) != 0 {
			t.Errorf("updates made requests %+v", reqs)
		}
		ad.Remove(1)
	})
}

// TestDialogWindowSubrole checks that a window whose tree root has the
// Modal state gets the AXDialog subrole and the modal flag on its
// NSWindow, and the standard subrole back when the state goes.
func TestDialogWindowSubrole(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "dialog", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		pump(app, 200*time.Millisecond)
		ad, err := a11y.Open(context.Background(), &a11y.Options{
			Native: func(uint32) uintptr { return w.Native() },
		})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		tree := func(s a11y.State) *a11y.Tree {
			return &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
				1: {ID: 1, Role: a11y.RoleWindow, Name: "Delete file?", States: s},
			}}
		}
		nsw := darwin.ID(w.Native()).Send("window")
		ad.Update(1, tree(a11y.Modal|a11y.Active))
		if got := nsw.Send("accessibilitySubrole").GoString(); got != "AXDialog" {
			t.Errorf("modal window subrole %q, want AXDialog", got)
		}
		if !nsw.SendBool("isAccessibilityModal") {
			t.Error("modal window not accessibility-modal")
		}
		ad.Update(1, tree(a11y.Active))
		if got := nsw.Send("accessibilitySubrole").GoString(); got != "AXStandardWindow" {
			t.Errorf("plain window subrole %q, want AXStandardWindow", got)
		}
	})
}

// A label with a link is not static text holding it, which VoiceOver
// does not look into, but the text and the link in turn (#467). With the
// keyboard focus it is a group around them.
func TestNSAccessibilityLinks(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	onMain(func() {
		app := window.NewApp()
		if app.Err() != nil {
			t.Error(app.Err())
			return
		}
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "links", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		pump(app, 200*time.Millisecond)
		ad, err := a11y.Open(context.Background(), &a11y.Options{Native: func(uint32) uintptr { return w.Native() }})
		if err != nil {
			t.Error(err)
			return
		}
		defer ad.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)

		const s = "see the docs today"
		tree := func(focus uint64, linked bool) *a11y.Tree {
			tx := &a11y.Text{Value: s, Runs: []a11y.TextRun{}}
			label := &a11y.Node{ID: 2, Role: a11y.RoleLabel, Name: s, Text: tx, Bounds: gfx.Rect{W: 200, H: 20}}
			nodes := map[uint64]*a11y.Node{1: {ID: 1, Role: a11y.RoleWindow, Children: []uint64{2}}, 2: label}
			if linked {
				tx.Runs = []a11y.TextRun{{Start: 8, End: 12, Link: 3}}
				label.Children = []uint64{3}
				nodes[3] = &a11y.Node{ID: 3, Role: a11y.RoleLink, Name: "docs", Actions: []a11y.Action{a11y.Click}}
			}
			return &a11y.Tree{Root: 1, Nodes: nodes, Focus: focus}
		}
		view := darwin.ID(w.Native())
		read := func(o darwin.ID) string {
			var out []string
			kids := o.Send("accessibilityChildren")
			for i := range int(kids.SendUint("count")) {
				k := kids.Send("objectAtIndex:", i)
				name := k.Send("accessibilityLabel")
				if k.Send("accessibilityRole").GoString() == "AXStaticText" {
					name = k.Send("accessibilityValue")
				}
				out = append(out, k.Send("accessibilityRole").GoString()+" "+name.GoString())
			}
			return strings.Join(out, ", ")
		}
		const pieces = "AXStaticText see the, AXLink docs, AXStaticText today"
		for _, c := range []struct {
			what   string
			focus  uint64
			linked bool
			want   string
		}{
			{"plain", 0, false, "AXStaticText " + s},
			{"given a link", 0, true, pieces},
			{"focused", 2, true, "AXGroup " + s},
			{"left again", 0, true, pieces},
			{"link taken away", 0, false, "AXStaticText " + s},
		} {
			ad.Update(1, tree(c.focus, c.linked))
			if got := read(view); got != c.want {
				t.Errorf("%s: %s, want %s", c.what, got, c.want)
			}
			if c.focus != 0 {
				if got := read(view.Send("accessibilityChildren").Send("objectAtIndex:", 0)); got != pieces {
					t.Errorf("%s, in the group: %s, want %s", c.what, got, pieces)
				}
			}
		}
		ad.Remove(1)
		w.Close()
		pump(app, 100*time.Millisecond)
	})
}
