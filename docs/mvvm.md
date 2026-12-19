# A simple MVVM with radui

radui has no MVVM framework, and does not need one: its observable
`widget.Value`, the `Bind...` methods of the input widgets, the function
`widget.Bind` and `widget.Action` are enough to build model, view-model
and view in your own package. This page shows how, with a sign-up form.
The whole program is in [`examples/mvvm`](../examples/mvvm), and its test
drives it headlessly with `widget/widgettest`:

```sh
go run ./examples/mvvm
go test ./examples/mvvm
```

`Value`, `Bind` and the `Bind...` methods are new in 2.1 and marked
Experimental: they may still change before they are declared stable.
See "Data binding" in the `widget` package doc for the rules this page
relies on.

## The three parts

**Model.** The app's data and rules, with no user interface in it. Here
it is `Accounts`, a list with `Register`, which refuses an email address
that is taken. A real app's model is its files, database or network
client.

**View-model.** The state of one screen, as `*widget.Value` fields, and
the things the user can do on it, as `*widget.Action` fields. It talks to
the model, and knows nothing about which widgets show it, so it can be
tested without any.

```go
type SignUpVM struct {
	Name, Email *widget.Value[string] // what the user typed
	Agree       *widget.Value[bool]   // the terms checkbox

	EmailError *widget.Value[string] // validation feedback, "" when fine
	Status     *widget.Value[string] // the line under the form

	SignUp *widget.Action // enabled only while the form can be sent

	accounts *Accounts
}
```

**View.** Widgets bound to the view-model's Values, and buttons made from
its Actions. It holds no state and no logic of its own: just wiring.

```go
unbinds := []func(){
	name.BindText(vm.Name),
	email.BindText(vm.Email),
	agree.BindChecked(vm.Agree),
	status.BindText(vm.Status),
}
...
vm.SignUp.Button() // disabled while the action is
```

Each `Bind...` method shows the Value at once and whenever it changes,
and sets the Value when the user edits the widget. It leaves the widget's
`On...` callback free. Every binding returns an unbind function; nothing
ends a binding when a widget leaves the tree, so a view that is thrown
away while its view-model lives on must call them (`newView` returns one
function that calls them all).

## Derived state and commands

The view-model subscribes to its own input Values and recomputes what
depends on them:

```go
vm.Name.Subscribe(func(string) { vm.update() })
vm.Email.Subscribe(func(string) { vm.update() })
vm.Agree.Subscribe(func(bool) { vm.update() })

func (vm *SignUpVM) update() {
	vm.EmailError.Set(emailProblem(vm.Email.Get()))
	ok := strings.TrimSpace(vm.Name.Get()) != "" &&
		strings.TrimSpace(vm.Email.Get()) != "" &&
		vm.EmailError.Get() == "" && vm.Agree.Get()
	vm.SignUp.SetEnabled(ok)
}
```

Because it listens to the Values and not to widgets, it does not matter
whether a change came from typing, from another widget bound to the same
Value, or from code.

A command is an `Action`. Its enabled state follows the view-model
(`SetEnabled` in `update`), and every button, menu item, toolbar button
and command palette entry made from it follows the action. `Action.Run`
does nothing while the action is disabled, so the command's function
never sees a form that is not ready.

## Validation feedback

Validation lives in the view-model, as a Value of its own (`EmailError`),
so it can be tested without widgets. The view shows it with
`widget.Bind`, which works with any setter, here `TextField.SetError`:

```go
widget.Bind(vm.EmailError, func(msg string) {
	if msg == "" {
		email.SetError(nil)
	} else {
		email.SetError(errors.New(msg))
	}
})
```

This binding is one way: the `edited` function `Bind` returns is not
used. A field's own `Validate` callback also works, for checks that need
nothing but the field's text; keeping the rule in the view-model is
better when it decides more than one thing (here, also whether the
command is enabled).

## Why program changes do not loop back

When the view-model sets a Value, the bound widget is updated with its
setter. Some setters call the widget's `On...` callback, and with it the
binding's edit path, as if the user had made the change. This is still
true on 2.1: `TextField.SetText` and `Replace`, `TextArea.SetText` and
the `CodeEditor` methods call `OnChange`; `Tree.SetExpanded` calls
`OnExpand`; `Expander.Toggle` calls `OnToggle` (`SetExpanded` does not);
and `Action.Run`, called from code, calls `OnRun` and, for a checkable
action, sets a Value bound with `BindChecked`. radui has no separate
"user edits only" callbacks; the bindings make that unnecessary, by
three rules:

1. **A binding ignores edits reported while it applies a value.** When
   `vm.Name.Set("Grace")` makes the name field call `SetText`, the
   `OnChange` that `SetText` calls does not set `vm.Name` again. Only a
   real change counts: when that `OnChange` normalizes the text with the
   field's own setter (`f.SetText(strings.ToUpper(s))`), the new text
   is an edit and sets `vm.Name`; the field's own display change (line
   breaks shown as spaces) is not.
2. **A subscriber or binding is never told of a change it made
   itself.** When the user types into the email field, its binding sets
   `vm.Email`; every other subscriber hears of it, but the field is not
   set back to the text it already shows. The same holds for a
   subscriber that sets the Value it listens to (normalizing it, say):
   the others are told of the new value, it is not. When that happens
   during a user edit, the widget shows the subscriber's value, and its
   `On...` callback is called once, after the subscribers, with what the
   widget shows; when they put back the value from before the edit (a
   refused choice), `On...` is not called.
3. **Setting a Value to what it holds does nothing.** `NewValue` compares
   with `==`, so a round trip that ends where it began stops there.

So use the `Bind...` methods (or `Bind`) for every widget that shows a
view-model Value, and while it is bound change the Value, not the
widget: most setters (`Checkbox.SetChecked`, `Slider.SetValue`) do not
report, so the Value would keep the old value, and a later `Set` of that
old value would do nothing. Put reactions in subscribers of the Values, not in
the widgets' `On...` callbacks. An `On...` callback the app sets itself
is still called for program changes where the widget's doc says so; if
it changes a Value, rule 3 is what stops it, so keep such callbacks
idempotent or move the logic to a subscriber. A Value whose subscribers
keep changing it back and forth makes `Set` panic after 1000 rounds
rather than hang.

The test checks this: after `vm.Name.Set("Grace\nHopper")` the field
shows "Grace Hopper" (a single-line field has no newline), `vm.Name`
still holds "Grace\nHopper", and a subscriber of `vm.Name` was called
exactly once. An echo from the field would have replaced the value.

## Threading

Values, like widgets, belong to the UI goroutine. A view-model that
hears from a worker, a network reply or a file watcher updates a Value
with `Value.PostSet(root, x)`, which runs the `Set` on the UI goroutine
at the next frame.

## Testing

The view-model needs no widgets to test: set its Values and check its
other Values and its actions (`TestViewModel`). To test the view and the
view-model together, give the view to `widgettest.New` and drive it as a
user would (`TestSignUpForm`):

```go
h := widgettest.New(t, view, nil)
h.Find(a11y.RoleTextField, "Name").Type("Ada")    // the view-model sees it
vm.Name.Set("Grace")                               // the field shows it
h.Find(a11y.RoleCheckBox, "I accept the terms").Click()
h.Frame()
button := h.Find(a11y.RoleButton, "Sign up")
button.Enabled()                                   // follows vm.SignUp
```

Run `h.Frame()` after a change before reading a button made from an
Action: the Root brings such buttons up to date at its next frame.
