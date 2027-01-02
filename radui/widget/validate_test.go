package widget

import (
	"errors"
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

var errRequired = errors.New("Enter a name")

func required(s string) error {
	if strings.TrimSpace(s) == "" {
		return errRequired
	}
	return nil
}

// A field validates when it loses the focus after an edit, not when
// tabbed through; once it shows an error, every change validates
// again, before OnChange, so a fixed value clears the error at once.
func TestValidateTextFieldTiming(t *testing.T) {
	a := NewTextField("Name")
	a.Validate = required
	var validInOnChange []bool
	a.OnChange = func(string) { validInOnChange = append(validInOnChange, a.Valid()) }
	b := NewTextField("Other")
	r, _ := newTestRoot(t, 400, 300, Column(a, b).WithAlign(AlignStart))
	h0 := a.Size().H

	r.SetFocus(a)
	press(r, window.KeyTab, 0)
	if r.Focus() != Widget(b) || a.Err() != nil {
		t.Fatalf("tabbing through an untouched field: focus %T, err %v; want no error", r.Focus(), a.Err())
	}

	r.SetFocus(a)
	typeText(r, " ")
	press(r, window.KeyTab, 0)
	if !errors.Is(a.Err(), errRequired) || a.Valid() {
		t.Fatalf("after emptying it and leaving: err %v valid %v", a.Err(), a.Valid())
	}
	r.Layout()
	if h := a.Size().H; h <= h0 {
		t.Fatalf("height %v with a message, %v without: want taller", h, h0)
	}

	r.SetFocus(a)
	typeText(r, "J")
	if a.Err() != nil || !a.Valid() {
		t.Fatalf("after typing a name: err %v", a.Err())
	}
	if last := validInOnChange[len(validInOnChange)-1]; !last {
		t.Error("OnChange ran before the error was cleared")
	}
	r.Layout()
	if h := a.Size().H; h != h0 {
		t.Fatalf("height %v after the message cleared, want %v", h, h0)
	}
}

// A composition committed after the focus left (#62's held commit) is
// validated as an edit before leaving would have been.
func TestValidateLateIMECommit(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	asciiOnly := errors.New("Use letters A to Z")
	a, b := NewTextField(""), NewTextField("")
	a.Validate = func(s string) error {
		for _, c := range s {
			if c > 0x7f {
				return asciiOnly
			}
		}
		return nil
	}
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	composeIn(t, r, host, a)
	b.Focus()
	if a.Text() != "にほん" {
		t.Fatalf("old field %q, want the preedit committed", a.Text())
	}
	if a.Err() != asciiOnly {
		t.Errorf("after a commit once the focus left: err %v, want %v", a.Err(), asciiOnly)
	}
	// SetText on a field without the focus does not validate.
	c := NewTextField("")
	c.Validate = a.Validate
	c.SetText("ü")
	if c.Err() != nil {
		t.Errorf("SetText validated: %v", c.Err())
	}
}

// ValidateAll does not look inside a Checker: a SpinBox is checked
// once, not again through its field.
func TestValidateAllStopsAtChecker(t *testing.T) {
	calls := 0
	s := NewSpinBox(0, 10, 3, 1, nil)
	s.Validate = func(float64) error { calls++; return nil }
	s.Field().Validate = func(string) error { calls += 100; return nil }
	if err := ValidateAll(Column(s)); err != nil || calls != 1 {
		t.Errorf("ValidateAll = %v, Validate calls %d; want nil and 1", err, calls)
	}
}

// The pointer hits a field's box, not its message line: a click there
// does not focus the field or open the dropdown.
func TestValidateMessageNotHit(t *testing.T) {
	f := NewTextField("")
	d := NewDropdown([]string{"a", "b"}, -1, nil)
	r, _ := newTestRoot(t, 400, 300, Column(f, d).WithAlign(AlignStart))
	f.SetError(errors.New("Bad"))
	d.SetError(errors.New("Bad"))
	r.Layout()
	for _, w := range []Widget{f, d} {
		wr := w.WidgetBase().WindowRect()
		bh := w.(boxHitter)
		box := wr.H - w.WidgetBase().Theme().Font(TypeSmall).Metrics().LineHeight() - fieldMsgGap
		if !bh.hitBox(gfx.Point{X: 5, Y: box - 1}) || bh.hitBox(gfx.Point{X: 5, Y: box + 1}) {
			t.Errorf("%T: hitBox wrong at the box's edge %v", w, box)
		}
		if got := r.hitTest(gfx.Point{X: wr.X + 5, Y: wr.Y + wr.H - 2}); got == w {
			t.Errorf("%T hit on its message line", w)
		}
		if got := r.hitTest(gfx.Point{X: wr.X + 5, Y: wr.Y + 5}); got != w {
			t.Errorf("%T not hit on its box: %T", w, got)
		}
	}
	click(r, f.WindowRect().X+5, f.WindowRect().Y+f.WindowRect().H-2)
	if r.Focus() == Widget(f) {
		t.Error("a click on the message focused the field")
	}
}

// An error the app set stays when the field is left without an edit,
// and Check without Validate reports it.
func TestValidateSetErrorKept(t *testing.T) {
	f := NewTextField("User")
	f.Validate = required
	f.SetText("josh")
	other := NewButton("x", nil)
	r, _ := newTestRoot(t, 400, 300, Column(f, other))
	taken := errors.New("That name is taken")
	f.SetError(taken)
	r.SetFocus(f)
	r.SetFocus(other)
	if f.Err() != taken {
		t.Fatalf("leaving without an edit replaced the app's error: %v", f.Err())
	}
	g := NewTextField("")
	g.SetError(taken)
	if err := g.Check(); err != taken {
		t.Fatalf("Check without Validate = %v, want the shown error", err)
	}
	g.SetError(nil)
	if err := g.Check(); err != nil || !g.Valid() || g.Err() != nil {
		t.Fatalf("after SetError(nil): Check %v Valid %v Err %v", err, g.Valid(), g.Err())
	}
}

// A FieldWarning, also wrapped, shows but leaves the field valid.
func TestValidateWarning(t *testing.T) {
	f := NewPasswordField("Password")
	f.Validate = func(s string) error {
		if len(s) < 8 {
			return fmt.Errorf("weak: %w", FieldWarning("Short passwords are easy to guess"))
		}
		return nil
	}
	f.SetText("abc")
	if err := f.Check(); err != nil || !f.Valid() {
		t.Fatalf("warning: Check %v Valid %v", err, f.Valid())
	}
	if f.Err() == nil || !f.vmsg.warn {
		t.Fatalf("warning not shown: %v", f.Err())
	}
	if err := ValidateAll(Column(f)); err != nil {
		t.Fatalf("ValidateAll with a warning = %v", err)
	}
}

// ValidateAll checks every field, skips hidden and disabled ones (and
// what is inside them), focuses the first invalid one and returns its
// error.
func TestValidateAll(t *testing.T) {
	errA, errC := errors.New("a"), errors.New("c")
	mk := func(err error) (*TextField, *int) {
		n := new(int)
		f := NewTextField("")
		f.Validate = func(string) error { *n++; return err }
		return f, n
	}
	a, na := mk(errA)
	hid, nh := mk(errors.New("hidden"))
	hid.SetHidden(true)
	dis, nd := mk(errors.New("disabled"))
	box := Column(dis)
	box.SetDisabled(true)
	spin := NewSpinBox(0, 10, 5, 1, nil)
	spin.Validate = func(v float64) error { return errC }
	ok, nok := mk(nil)
	form := Form("A", a, "Hidden", hid, "Disabled", box, "Spin", spin, "OK", ok)
	btn := NewButton("Create", nil)
	r, _ := newTestRoot(t, 500, 500, Column(form, btn))
	r.SetFocus(btn)
	if err := ValidateAll(form); err != errA {
		t.Fatalf("ValidateAll = %v, want the first field's", err)
	}
	if *na != 1 || *nok != 1 || *nh != 0 || *nd != 0 {
		t.Fatalf("Validate calls: a %d ok %d hidden %d disabled %d", *na, *nok, *nh, *nd)
	}
	if !errors.Is(spin.Err(), errC) || r.Focus() != Widget(a) {
		t.Fatalf("spin err %v, focus %T; want the spin box's error shown and the first field focused", spin.Err(), r.Focus())
	}
	// With the first field fixed, the focus goes into the spin box.
	a.Validate = nil
	a.SetError(nil)
	r.SetFocus(btn)
	if err := ValidateAll(form); err != errC || r.Focus() != Widget(spin.Field()) {
		t.Fatalf("ValidateAll = %v, focus %T; want the spin box's field", err, r.Focus())
	}
	if ValidateAll(nil) != nil {
		t.Fatal("ValidateAll(nil) is not nil")
	}
}

// A dialog's confirm button stays open while ValidateAll finds an
// error, and closes once it is fixed.
func TestValidateDialog(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel("content"))
	name := NewTextField("Name")
	name.Validate = required
	d := NewDialog("New folder", Form("Name", name))
	d.AddCancelButton("", nil)
	created := ""
	ok := d.AddButton("Create", ButtonPrimary, func() bool {
		if ValidateAll(d) != nil {
			return false
		}
		created = name.Text()
		return true
	})
	r.ShowDialog(d)
	r.Layout()
	ok.Click()
	if d.layer == nil || r.Focus() != Widget(name) || name.Valid() {
		t.Fatalf("invalid: dialog showing %v, focus %T, valid %v", d.layer != nil, r.Focus(), name.Valid())
	}
	typeText(r, "Docs")
	press(r, window.KeyEnter, 0)
	if d.layer != nil || created != "Docs" {
		t.Fatalf("valid: dialog showing %v, created %q", d.layer != nil, created)
	}
}

// A SpinBox validates each change of value, before OnChange; its field
// takes only the box, and the arrows stay in it.
func TestValidateSpinBox(t *testing.T) {
	var order []string
	s := NewSpinBox(0, 10, 4, 1, func(float64) { order = append(order, "change") })
	s.Validate = func(v float64) error {
		order = append(order, "validate")
		if int(v)%2 != 0 {
			return errors.New("Use an even number")
		}
		return nil
	}
	r, _ := newTestRoot(t, 300, 200, Column(s).WithAlign(AlignStart))
	h0 := s.Size().H
	r.SetFocus(s.Field())
	press(r, window.KeyUp, 0)
	if s.Valid() || strings.Join(order, ",") != "validate,change" {
		t.Fatalf("after stepping to 5: valid %v, calls %v", s.Valid(), order)
	}
	if s.Field().Err() != s.Err() || s.Field().Valid() {
		t.Fatal("the field does not report its spin box's message")
	}
	r.Layout()
	near := func(a, b float64) bool { return a-b < 1e-6 && b-a < 1e-6 }
	if s.Size().H <= h0 || !near(s.Field().Size().H, h0) {
		t.Fatalf("spin box %v tall, field %v; want the box taller and the field %v", s.Size().H, s.Field().Size().H, h0)
	}
	if up, down := s.arrows(); !near(down.Y+down.H, h0) || up.Y != 0 {
		t.Fatalf("arrows %v %v outside the %v box", up, down, h0)
	}
	n := find(r.AccessTree("w"), a11y.RoleSpinButton, "")
	if n == nil || !strings.Contains(n.Description, "Use an even number") {
		t.Fatalf("spin button node %+v, want the message in its description", n)
	}
	s.SetValue(6)
	if !s.Valid() {
		t.Fatalf("SetValue(6) while showing an error: %v", s.Err())
	}
}

// A Dropdown validates the user's pick, before OnChange, and Select
// again while it shows a message.
func TestValidateDropdown(t *testing.T) {
	var order []string
	d := NewDropdown([]string{"Choose…", "Small", "Large"}, 0, func(int) { order = append(order, "change") })
	d.Validate = func(i int) error {
		order = append(order, "validate")
		if i <= 0 {
			return errors.New("Choose a size")
		}
		return nil
	}
	r, _ := newTestRoot(t, 300, 300, Column(d).WithAlign(AlignStart))
	if err := d.Check(); err == nil || d.Valid() {
		t.Fatalf("Check on the placeholder choice = %v", err)
	}
	n := find(r.AccessTree("w"), a11y.RoleComboBox, "Choose…")
	if n == nil || n.Description != "Choose a size" {
		t.Fatalf("combo box node %+v, want the message as its description", n)
	}
	order = nil
	d.Focus()
	press(r, window.KeySpace, 0)
	r.Frame()
	press(r, window.KeyEnd, 0)
	press(r, window.KeyEnter, 0)
	if d.Selected() != 2 || !d.Valid() || strings.Join(order, ",") != "validate,change" {
		t.Fatalf("picked %d valid %v calls %v", d.Selected(), d.Valid(), order)
	}
	d.SetError(errors.New("Not in stock"))
	d.Select(1)
	if !d.Valid() {
		t.Fatalf("Select while showing an error did not validate again: %v", d.Err())
	}
	// DropdownOf has it all by embedding.
	var _ Checker = NewDropdownOf([]Choice[int]{{"a", 1}}, 1, nil)
}

// In a Form a label stays centred on its field's box, not on the box
// and the message; a row without a message lays out as before.
func TestValidateFormLabelOnBox(t *testing.T) {
	f := NewTextField("")
	g := Form("Name", f)
	r, _ := newTestRoot(t, 400, 300, Column(g).WithAlign(AlignStart))
	lbl := g.Children()[0]
	centre := func(w Widget) float64 { b := w.WidgetBase().Rect(); return b.Y + b.H/2 }
	if d := centre(lbl) - centre(f); d < -0.5 || d > 0.5 {
		t.Fatalf("no message: label centre %v, field centre %v", centre(lbl), centre(f))
	}
	f.SetError(errors.New("Enter a name"))
	r.Layout()
	box := f.Rect().Y + f.boxH()/2
	if f.boxH() >= f.Size().H {
		t.Fatalf("box %v of %v: no room for the message", f.boxH(), f.Size().H)
	}
	if d := centre(lbl) - box; d < -0.5 || d > 0.5 {
		t.Fatalf("with a message: label centre %v, box centre %v", centre(lbl), box)
	}
	// The Form label still names the field; the placeholder-less field
	// is described by the message.
	n := find(r.AccessTree("w"), a11y.RoleTextField, "Name")
	if n == nil || n.Description != "Enter a name" {
		t.Fatalf("field node %+v", n)
	}
}

// A date field and a combo box keep their message in the text field
// inside them: the Form's label stays beside the box all the same.
func TestValidateFormLabelOnBoxOfComposites(t *testing.T) {
	d, c := NewDateField(time.Time{}, nil), NewComboBox([]string{"a"}, nil)
	g := Form("Date", d, "Name", c)
	r, _ := newTestRoot(t, 400, 300, Column(g).WithAlign(AlignStart))
	d.Field().SetError(errors.New("Enter a date"))
	c.Field().SetError(errors.New("Enter a name"))
	r.Layout()
	centre := func(w Widget) float64 { b := w.WidgetBase().Rect(); return b.Y + b.H/2 }
	for i, row := range []struct {
		w     Widget
		field *TextField
	}{{d, d.Field()}, {c, c.Field()}} {
		lbl := g.Children()[2*i]
		box := row.w.WidgetBase().Rect().Y + row.field.boxH()/2
		if off := centre(lbl) - box; off < -0.5 || off > 0.5 {
			t.Errorf("%T: label centre %v, box centre %v", row.w, centre(lbl), box)
		}
	}
}

// The message goes ahead of a description the field already has (a
// Form moves the placeholder there).
func TestValidateAccessDescription(t *testing.T) {
	f := NewTextField("e.g. Report")
	g := Form("Name", f)
	r, _ := newTestRoot(t, 400, 300, g)
	f.SetError(errors.New("Enter a name"))
	n := find(r.AccessTree("w"), a11y.RoleTextField, "Name")
	if n == nil || n.Description != "Enter a name. e.g. Report" {
		t.Fatalf("field node %+v", n)
	}
	f.SetError(errors.New("Enter a name."))
	if n := find(r.AccessTree("w"), a11y.RoleTextField, "Name"); n.Description != "Enter a name. e.g. Report" {
		t.Fatalf("description %q", n.Description)
	}
	f.SetError(nil)
	if n := find(r.AccessTree("w"), a11y.RoleTextField, "Name"); n.Description != "e.g. Report" {
		t.Fatalf("description after clearing %q", n.Description)
	}
}

// The box's border takes the theme's Danger colour; a multi-line or
// invalid UTF-8 message is drawn on one line; a field given less height
// than it asked for drops the message rather than squash its box.
func TestValidatePaint(t *testing.T) {
	f := NewTextField("")
	r, host := newTestRoot(t, 300, 200, Column(f).WithAlign(AlignStart))
	f.SetError(errors.New("line one\nline two \xff"))
	if strings.ContainsAny(f.vmsg.text, "\n") || !strings.Contains(f.vmsg.text, "\uFFFD") {
		t.Fatalf("message text %q", f.vmsg.text)
	}
	r.Layout()
	fb := host.Framebuffer()
	r.Paint(fb)
	wr := f.WindowRect()
	c := color.RGBAModel.Convert(fb.At(int(wr.X), int(wr.Y+f.boxH()/2))).(color.RGBA)
	if !(c.R > c.G+60 && c.R > c.B+60) {
		t.Fatalf("border pixel %v, want red", c)
	}
	th := f.Theme()
	if got := f.vmsg.box(th, th.Body().Metrics().LineHeight()+1); got != th.Body().Metrics().LineHeight()+1 {
		t.Fatalf("box of a squeezed field = %v, want all of it", got)
	}
}

// The three fields with messages in a Form, light and dark, for a look
// by eye with RADUI_SNAP set; every label stays on its box.
func TestValidateLook(t *testing.T) {
	for k, s := range []Scheme{Light, Dark, Light} {
		name := NewTextField("e.g. Report")
		name.SetError(errors.New("Enter a name"))
		pw := NewPasswordField("")
		pw.SetText("abc")
		pw.SetError(FieldWarning("Short passwords are easy to guess, and this message is long enough to be cut short"))
		n := NewSpinBox(0, 10, 3, 1, nil)
		n.SetError(errors.New("Use an even number"))
		d := NewDropdown([]string{"Choose…", "Small"}, 0, nil)
		d.SetError(errors.New("Choose a size"))
		ok := NewTextField("fine")
		g := Form("Name", name, "Password", pw, "Count", n, "Size", d, "Other", ok)
		g.Padding = Pad(12)
		if k == 2 {
			g.SetDirection(DirRTL)
		}
		r, host := newTestRoot(t, 420, 330, Column(g).WithAlign(AlignStart))
		r.SetTheme(testTheme(t, s))
		r.SetFocus(name)
		r.Layout()
		r.Paint(host.Framebuffer())
		snapshot(t, r, fmt.Sprintf("validate_form_%d", k))
		for i := 0; i < len(g.Children()); i += 2 {
			lbl, f := g.Children()[i].WidgetBase().Rect(), g.Children()[i+1]
			fb := f.WidgetBase()
			bh := fb.rect.H - measuredUnder(f)
			if d := (lbl.Y + lbl.H/2) - (fb.rect.Y + bh/2); d < -0.5 || d > 0.5 {
				t.Errorf("row %d: label centre %v, box centre %v", i/2, lbl.Y+lbl.H/2, fb.rect.Y+bh/2)
			}
		}
	}
}

// A SearchField (a TextField inside) keeps its icons and clear button
// on the box, and Grid sees its message.
func TestValidateSearchField(t *testing.T) {
	s := NewSearchField("Find", nil)
	s.SetText("zz")
	r, _ := newTestRoot(t, 300, 200, Form("Find", s))
	h0 := s.Size().H
	s.SetError(FieldWarning("No matches"))
	r.Layout()
	near := func(a, b float64) bool { return a-b < 1e-6 && b-a < 1e-6 }
	if !near(s.boxH(), h0) || s.Size().H <= h0 || measuredUnder(s) == 0 {
		t.Fatalf("box %v of %v (was %v), under %v", s.boxH(), s.Size().H, h0, measuredUnder(s))
	}
	if cr := s.clearRect(); !near(cr.H, h0) {
		t.Fatalf("clear button %v, want %v tall", cr, h0)
	}
	if n := find(r.AccessTree("w"), a11y.RoleTextField, "Find"); n == nil || !strings.HasPrefix(n.Description, "No matches") {
		t.Fatalf("search field node %+v", n)
	}
}

// A field showing an error carries a11y.Invalid (#236); a warning and a
// cleared error do not. A SpinBox's state is on its field's node.
func TestValidateAccessInvalid(t *testing.T) {
	f := NewTextField("")
	s := NewSpinBox(0, 10, 4, 1, nil)
	g := Form("Name", f, "Count", s)
	r, _ := newTestRoot(t, 400, 300, g)
	invalid := func(role a11y.Role, name string) bool {
		n := find(r.AccessTree("w"), role, name)
		if n == nil {
			t.Fatalf("no %v %q", role, name)
		}
		return n.States&a11y.Invalid != 0
	}
	if invalid(a11y.RoleTextField, "Name") || invalid(a11y.RoleSpinButton, "Count") {
		t.Fatal("invalid before any error")
	}
	f.SetError(errors.New("Enter a name"))
	s.SetError(errors.New("Too many"))
	if !invalid(a11y.RoleTextField, "Name") || !invalid(a11y.RoleSpinButton, "Count") {
		t.Fatal("an error should mark the field invalid")
	}
	f.SetError(FieldWarning("Unusual name"))
	s.SetError(nil)
	if invalid(a11y.RoleTextField, "Name") || invalid(a11y.RoleSpinButton, "Count") {
		t.Fatal("a warning or a cleared error should not mark the field invalid")
	}
}

// A message that appears because a press took the focus gets its room
// at the release, so the click lands on what was pressed.
func TestValidateOnBlurDoesNotEatClick(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field func() (w, focus Widget)
		edit  func(r *Root)
	}{
		{"text field", func() (Widget, Widget) {
			f := NewTextField("Password")
			f.Validate = func(string) error { return FieldWarning("Short password") }
			return f, f
		}, func(r *Root) { typeText(r, "abc") }},
		{"spin box", func() (Widget, Widget) {
			s := NewSpinBox(0, 10, 1, 1, nil)
			s.Validate = func(float64) error { return errors.New("Too many") }
			return s, s.Field()
		}, func(r *Root) { typeText(r, "5") }},
		{"composition", func() (Widget, Widget) {
			f := NewTextField("Name")
			f.Validate = func(string) error { return FieldWarning("Unusual name") }
			return f, f
		}, func(r *Root) {
			r.Handle(window.IMEEvent{Preedit: "abc", CursorBegin: -1, CursorEnd: -1})
		}},
	} {
		w, focus := tc.field()
		n := 0
		b := NewButton("Create", func() { n++ })
		r, _ := newTestRoot(t, 400, 400, Column(w, b).WithAlign(AlignStart))
		r.SetFocus(focus)
		r.Frame()
		tc.edit(r)
		r.Frame()
		h, wr := w.WidgetBase().Bounds().H, b.WindowRect()
		x, y := wr.X+wr.W/2, wr.Y+2 // the edge that moves away first
		move(r, x, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
		r.Frame() // a real press lasts several frames
		if b.WindowRect() != wr {
			t.Errorf("%s: the button moved during the press", tc.name)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
		r.Frame()
		if n != 1 {
			t.Errorf("%s: OnClick ran %d times", tc.name, n)
		}
		if got := w.WidgetBase().Bounds().H; got <= h {
			t.Errorf("%s: after the release the field is %v tall, was %v: no room for the message", tc.name, got, h)
		}
	}
}
