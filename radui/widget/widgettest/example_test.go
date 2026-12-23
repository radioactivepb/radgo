package widgettest_test

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// signupForm is a small form app: a name, an email, a newsletter
// checkbox and a Sign up button that reports what was entered.
type signupForm struct {
	name, email *widget.TextField
	news        *widget.Checkbox
	status      *widget.Label
	root        widget.Widget
}

func newSignupForm() *signupForm {
	f := &signupForm{
		name:   widget.NewTextField("Your name"),
		email:  widget.NewTextField("you@example.com"),
		news:   widget.NewCheckbox("Send me the newsletter", nil),
		status: widget.NewLabel("Not signed up"),
	}
	submit := widget.NewPrimaryButton("Sign up", func() {
		if f.name.Text() == "" {
			f.status.SetText("Name is required")
			return
		}
		f.status.SetText(fmt.Sprintf("Welcome, %s (newsletter: %v)", f.name.Text(), f.news.Checked()))
	})
	f.root = widget.Column(
		widget.Form("Name", f.name, "Email", f.email, "", f.news),
		submit,
		f.status,
	).WithPadding(widget.Insets{Top: 16, Right: 16, Bottom: 16, Left: 16}).WithGap(12)
	return f
}

// exampleT stands in for the *testing.T a real test passes to New;
// examples have none.
type exampleT struct{ testing.TB }

func (exampleT) Helper()                   {}
func (exampleT) Logf(string, ...any)       {}
func (exampleT) Errorf(f string, a ...any) { fmt.Printf(f+"\n", a...) }
func (exampleT) Fatalf(f string, a ...any) { panic(fmt.Sprintf(f, a...)) }

var t = exampleT{}

// A test of a form app: fill the fields in, tick the box, press the
// button, and check what the app says.
func Example() {
	f := newSignupForm()
	h := widgettest.New(t, f.root, &widgettest.Options{Width: 400, Height: 300})

	h.Find(a11y.RoleButton, "Sign up").Click()
	fmt.Println(f.status.Text())

	h.Find(a11y.RoleTextField, "Name").Type("Ada")
	h.Press(window.KeyTab, 0) // to Email
	fmt.Println("focus:", h.Focused().Name())
	h.Type("ada@example.com")
	h.Find(a11y.RoleCheckBox, "Send me the newsletter").Click()
	h.Find(a11y.RoleButton, "Sign up").Click()
	fmt.Println(f.status.Text())
	// Output:
	// Name is required
	// focus: Email
	// Welcome, Ada (newsletter: true)
}

// Find fails the test when no node, or more than one, has the role and
// name asked for; FindAll lists them.
func ExampleHarness_FindAll() {
	h := widgettest.New(t, widget.Column(
		widget.NewButton("OK", nil),
		widget.NewButton("Cancel", nil),
		widget.NewLabel("Pick one"),
	), nil)
	for _, e := range h.FindAll(a11y.RoleButton, "") {
		fmt.Println(e.Name())
	}
	// Output:
	// OK
	// Cancel
}

// Timers run on the harness's clock, which moves only when the test
// moves it.
func ExampleHarness_Advance() {
	h := widgettest.New(t, widget.NewLabel("waiting"), nil)
	fired := false
	h.Root().After(2*time.Second, func() { fired = true })
	h.Advance(time.Second)
	fmt.Println(fired)
	h.Advance(time.Second)
	fmt.Println(fired)
	// Output:
	// false
	// true
}
