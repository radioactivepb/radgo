package main

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/internal/testutil"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/widgettest"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// The view-model alone: no widgets, no harness.
func TestViewModel(t *testing.T) {
	vm := NewSignUpVM(&Accounts{})
	if vm.SignUp.Enabled() {
		t.Fatal("SignUp enabled on an empty form")
	}
	vm.Name.Set("Ada")
	vm.Email.Set("ada@")
	vm.Agree.Set(true)
	if vm.EmailError.Get() == "" || vm.SignUp.Enabled() {
		t.Fatalf("bad email: error %q, enabled %v", vm.EmailError.Get(), vm.SignUp.Enabled())
	}
	vm.Email.Set("ada@example.com")
	if vm.EmailError.Get() != "" || !vm.SignUp.Enabled() {
		t.Fatalf("good form: error %q, enabled %v", vm.EmailError.Get(), vm.SignUp.Enabled())
	}
}

// The view and view-model together, driven as a user would.
func TestSignUpForm(t *testing.T) {
	m := &Accounts{}
	vm := NewSignUpVM(m)
	view, unbind := newView(vm)
	defer unbind()
	h := widgettest.New(t, view, &widgettest.Options{Width: 420, Height: 320})

	nameField := h.Find(a11y.RoleTextField, "Name")
	emailField := h.Find(a11y.RoleTextField, "Email")
	button := h.Find(a11y.RoleButton, "Sign up")
	if button.Enabled() {
		t.Fatal("button enabled on an empty form")
	}

	// Typing into a bound field reaches the view-model.
	nameField.Type("Ada")
	if got := vm.Name.Get(); got != "Ada" {
		t.Fatalf("vm.Name = %q after typing, want Ada", got)
	}

	// Validation feedback comes back to the field.
	emailField.Type("ada")
	email := emailField.Widget().(*widget.TextField)
	if email.Err() == nil {
		t.Fatal("no error shown for \"ada\"")
	}
	emailField.Type("@example.com")
	if email.Err() != nil {
		t.Fatalf("error %v still shown for a good address", email.Err())
	}

	// A change made by the program reaches the widget, once, and the
	// field does not echo what it shows back into the view-model. The
	// single-line field shows the newline as a space; vm.Name keeps what
	// was set. An echo would overwrite it with "Grace Hopper".
	changes := 0
	cancel := vm.Name.Subscribe(func(string) { changes++ })
	vm.Name.Set("Grace\nHopper")
	cancel()
	if got := nameField.Text(); got != "Grace Hopper" {
		t.Fatalf("name field shows %q after vm.Name.Set, want %q", got, "Grace Hopper")
	}
	if got := vm.Name.Get(); got != "Grace\nHopper" {
		t.Fatalf("vm.Name = %q, want the value that was set (echo from the field?)", got)
	}
	if changes != 1 {
		t.Fatalf("vm.Name notified %d times for one Set, want 1 (an echo from the field?)", changes)
	}
	vm.Name.Set("Grace")

	// The command follows the view-model's state.
	h.Frame()
	if button.Enabled() {
		t.Fatal("button enabled before the terms are accepted")
	}
	h.Find(a11y.RoleCheckBox, "I accept the terms").Click()
	h.Frame()
	if !vm.Agree.Get() || !vm.SignUp.Enabled() || !button.Enabled() {
		t.Fatalf("after accepting: agree %v, action %v, button %v", vm.Agree.Get(), vm.SignUp.Enabled(), button.Enabled())
	}

	button.Click()
	h.Frame()
	if m.Len() != 1 || vm.Status.Get() != "Welcome, Grace!" {
		t.Fatalf("after Sign up: %d accounts, status %q", m.Len(), vm.Status.Get())
	}
	// The view-model cleared the form; the widgets followed.
	if nameField.Text() != "" || emailField.Text() != "" || button.Enabled() {
		t.Fatalf("form not cleared: name %q, email %q, button %v", nameField.Text(), emailField.Text(), button.Enabled())
	}
}

// A second sign-up with the same email is refused by the model; the
// view-model reports it in Status.
func TestDuplicateEmail(t *testing.T) {
	m := &Accounts{}
	vm := NewSignUpVM(m)
	fill := func(name string) {
		vm.Name.Set(name)
		vm.Email.Set("ada@example.com")
		vm.Agree.Set(true)
		vm.SignUp.Run()
	}
	fill("Ada")
	if m.Len() != 1 {
		t.Fatalf("%d accounts after the first sign-up, want 1", m.Len())
	}
	fill("Ada Again")
	if m.Len() != 1 {
		t.Fatalf("%d accounts after a duplicate sign-up, want 1", m.Len())
	}
	if got, want := vm.Status.Get(), "ada@example.com already has an account"; got != want {
		t.Fatalf("status %q, want %q", got, want)
	}
}

// After unbind the view no longer follows the view-model.
func TestUnbind(t *testing.T) {
	vm := NewSignUpVM(&Accounts{})
	view, unbind := newView(vm)
	h := widgettest.New(t, view, &widgettest.Options{Width: 420, Height: 320})
	nameField := h.Find(a11y.RoleTextField, "Name")
	vm.Name.Set("Ada")
	if got := nameField.Text(); got != "Ada" {
		t.Fatalf("bound field shows %q, want Ada", got)
	}
	unbind()
	vm.Name.Set("Grace")
	if got := nameField.Text(); got != "Ada" {
		t.Fatalf("field shows %q after unbind and vm.Name.Set, want it left at Ada", got)
	}
}
