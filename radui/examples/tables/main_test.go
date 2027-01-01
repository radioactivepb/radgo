package main

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

func TestTables(t *testing.T) {
	data := orders(300)
	h := widgettest.New(t, newView(data), &widgettest.Options{Width: 720, Height: 480})
	h.Find(a11y.RoleLabel, "300 of 300 orders, 0 selected, € 0.00")
	h.Find(a11y.RoleColumnHeader, "Count").Click()
	h.Find(a11y.RoleColumnHeader, "Count").Click() // the largest first
	most := slices.MaxFunc(data, func(a, b order) int { return cmp.Compare(a.count, b.count) })
	box := h.Find(a11y.RoleColumnHeader, "Count").Node().Bounds
	h.Click(box.X+5, box.Y+box.H+10) // the first row
	h.Find(a11y.RoleLabel, fmt.Sprintf("300 of 300 orders, 1 selected, € %.2f", most.total()))

	for range 4 {
		h.Press(window.KeyRight, 0)
	}
	h.Settle(200)
	if h.Find(a11y.RoleColumnHeader, "State").Node().States&a11y.Offscreen != 0 {
		t.Error("the last column is not in view at the end")
	}

	n := 0
	for _, o := range data {
		if o.city == "Delft" && !o.shipped {
			n++
		}
	}
	h.Find(a11y.RoleTextField, "Search").Click()
	h.Type("delft open")
	h.Advance(time.Second)
	h.Settle(200)
	h.Find(a11y.RoleLabel, fmt.Sprintf("%d of 300 orders, 0 selected, € 0.00", n))
}
