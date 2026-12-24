package widgettest_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// Element.Text of a password field is "", not one bullet for each
// character typed (#326).
func TestPasswordFieldText(t *testing.T) {
	f := widget.NewPasswordField("Password")
	h := widgettest.New(t, widget.Column(f), nil)
	h.Find(a11y.RolePassword, "").Click()
	h.Type("abc")
	if f.Text() != "abc" {
		t.Fatalf("field holds %q, want %q", f.Text(), "abc")
	}
	if got := h.Find(a11y.RolePassword, "").Text(); got != "" {
		t.Errorf("Element.Text() = %q, want \"\"", got)
	}
}
