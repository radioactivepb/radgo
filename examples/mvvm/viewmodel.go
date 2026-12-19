package main

import (
	"errors"
	"strings"

	"git.radon.win/radon/radui-go/v2/widget"
)

// Model: the app's data and rules, with no user interface in it.

// Account is what signing up creates.
type Account struct {
	Name, Email string
}

// Accounts is the model's store of accounts.
type Accounts struct {
	list []Account
}

// Register adds a, refusing an email address that is already taken.
func (s *Accounts) Register(a Account) error {
	for _, o := range s.list {
		if strings.EqualFold(o.Email, a.Email) {
			return errors.New(a.Email + " already has an account")
		}
	}
	s.list = append(s.list, a)
	return nil
}

// Len returns how many accounts there are.
func (s *Accounts) Len() int { return len(s.list) }

// View-model: the form's state as observable Values, and its commands
// as Actions. It knows nothing about which widgets show it.

// SignUpVM is the view-model of the sign-up form.
type SignUpVM struct {
	Name, Email *widget.Value[string] // what the user typed
	Agree       *widget.Value[bool]   // the terms checkbox

	EmailError *widget.Value[string] // validation feedback, "" when fine
	Status     *widget.Value[string] // the line under the form

	SignUp *widget.Action // enabled only while the form can be sent

	accounts *Accounts
}

// NewSignUpVM returns a view-model that registers accounts in m.
func NewSignUpVM(m *Accounts) *SignUpVM {
	vm := &SignUpVM{
		Name:       widget.NewValue(""),
		Email:      widget.NewValue(""),
		Agree:      widget.NewValue(false),
		EmailError: widget.NewValue(""),
		Status:     widget.NewValue("Fill in the form to sign up."),
		accounts:   m,
	}
	vm.SignUp = widget.NewAction("signup.submit", "Sign up", vm.submit)
	// Derived state follows the inputs. The view-model subscribes to its
	// own Values, so it does not matter whether a change came from the
	// user (through a binding) or from code.
	vm.Name.Subscribe(func(string) { vm.update() })
	vm.Email.Subscribe(func(string) { vm.update() })
	vm.Agree.Subscribe(func(bool) { vm.update() })
	vm.update()
	return vm
}

// emailProblem returns why s is not an email address, or "".
func emailProblem(s string) string {
	s = strings.TrimSpace(s)
	at := strings.LastIndexByte(s, '@')
	if s == "" || (at > 0 && strings.Contains(s[at+1:], ".")) {
		return "" // empty is not an error yet; the command stays disabled
	}
	return "Enter an address like you@example.com"
}

func (vm *SignUpVM) update() {
	vm.EmailError.Set(emailProblem(vm.Email.Get()))
	ok := strings.TrimSpace(vm.Name.Get()) != "" &&
		strings.TrimSpace(vm.Email.Get()) != "" &&
		vm.EmailError.Get() == "" && vm.Agree.Get()
	vm.SignUp.SetEnabled(ok)
}

// submit is the SignUp command. Action.Run does nothing while the
// action is disabled, so it never sees an invalid form.
func (vm *SignUpVM) submit() {
	a := Account{Name: strings.TrimSpace(vm.Name.Get()), Email: strings.TrimSpace(vm.Email.Get())}
	if err := vm.accounts.Register(a); err != nil {
		vm.Status.Set(err.Error())
		return
	}
	vm.Status.Set("Welcome, " + a.Name + "!")
	// Clearing the form is a program change: the bound fields follow it,
	// and nothing echoes back.
	vm.Name.Set("")
	vm.Email.Set("")
	vm.Agree.Set(false)
}
