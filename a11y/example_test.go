package a11y_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// Custom drawing code (not widget, which does this for you) describes
// its window as a Tree of Nodes and hands each new version to the
// adapter; screen readers query it over AT-SPI.
func Example() {
	ad, err := a11y.Open(context.Background(), &a11y.Options{
		AppName: "Sketch",
		OnRequest: func(r a11y.Request) {
			fmt.Println("assistive technology asked for", r.Kind, "on", r.Node)
		},
	})
	if err != nil {
		fmt.Println(err) // a11y.ErrUnsupported without an accessibility bus
		return
	}
	defer ad.Close()

	tree := &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
		1: {ID: 1, Role: a11y.RoleWindow, Name: "Sketch", Children: []uint64{2}},
		2: {ID: 2, Role: a11y.RoleButton, Name: "Clear", States: a11y.Focusable,
			Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}, Actions: []a11y.Action{a11y.Click}},
	}}
	ad.Update(1, tree) // window 1
}
