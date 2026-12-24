package main

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

func TestLists(t *testing.T) {
	h := widgettest.New(t, newView(500), &widgettest.Options{Width: 640, Height: 480})
	h.Find(a11y.RoleHeading, "Section 1")
	h.Find(a11y.RoleListItem, "Line 2").Click()
	h.Find(a11y.RoleLabel, "Line 2 selected")
	h.FindAll(a11y.RoleButton, "Edit")[2].Click()
	h.Find(a11y.RoleLabel, "Edit task 3")
	h.FindAll(a11y.RoleCheckBox, "Done")[1].Click()
	h.Find(a11y.RoleLabel, "Task 2: true")
	// A row that is used again shows its own task.
	h.Scroll(500, 200, 0, 5000)
	h.Settle(200)
	if n := len(h.FindAll(a11y.RoleLabel, "Task 2")); n != 0 {
		t.Errorf("%d rows still show task 2", n)
	}
	for _, c := range h.FindAll(a11y.RoleCheckBox, "Done") {
		if c.Node().States&a11y.Checked != 0 {
			t.Error("the check of task 2 is on another row")
		}
	}
}
