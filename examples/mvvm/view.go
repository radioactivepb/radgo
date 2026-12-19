package main

import (
	"errors"

	"git.radon.win/radon/radui-go/v2/widget"
)

// View: widgets bound to the view-model. It holds no state of its own
// and has no logic beyond wiring.

// newView builds the form for vm. unbind ends every binding; call it
// when the form is thrown away while vm lives on.
func newView(vm *SignUpVM) (w widget.Widget, unbind func()) {
	name := widget.NewTextField("Your name")
	email := widget.NewTextField("you@example.com")
	agree := widget.NewCheckbox("I accept the terms", nil)
	status := widget.NewLabel("")

	unbinds := []func(){
		name.BindText(vm.Name),
		email.BindText(vm.Email),
		agree.BindChecked(vm.Agree),
		status.BindText(vm.Status),
	}
	// Validation feedback is one way: the view-model decides, the field
	// shows it. Bind works with any setter.
	_, u := widget.Bind(vm.EmailError, func(msg string) {
		if msg == "" {
			email.SetError(nil)
		} else {
			email.SetError(errors.New(msg))
		}
	})
	unbinds = append(unbinds, u)

	w = widget.Column(
		widget.Form("Name", name, "Email", email, "", agree),
		vm.SignUp.Button(), // disabled while the action is
		status,
	).WithPadding(widget.Pad(16)).WithGap(12)
	return w, func() {
		for _, u := range unbinds {
			u()
		}
	}
}
