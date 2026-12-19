package widget

import (
	"slices"
	"sync/atomic"

	"git.radon.win/radon/radui-go/v2/window"
)

// Action is one command of an app, such as Save, Undo or Toggle Word
// Wrap, kept in one place and shown in several: menu items
// (Action.MenuItem), toolbar and other buttons (Action.ToolButton,
// Action.Button), the command palette (Action.Command, ActionCommands)
// and a keyboard shortcut (Root.AddActions). Each place takes the
// action's label, icon, shortcut, enabled and checked state from it,
// and runs it through Run, so disabling an action greys it out
// everywhere at the next frame and makes its shortcut do nothing.
//
// Shortcuts are written as for MenuItem.Shortcut and read with
// window.ParseShortcut: "Primary+S" is Command-S on macOS and Control-S
// elsewhere. Screen readers read the label as the name of each item or
// button that shows the action, and its first shortcut as their
// description.
//
// Make one with NewAction and change it with its Set methods; the zero
// Action is an enabled action with no label that does nothing. Use an
// Action on the UI goroutine only (see Threading in the package doc),
// like other widgets; one Action may be shown by several Roots that run
// on the same goroutine.
type Action struct {
	// OnRun is called by Run while the action is enabled: when the
	// user chooses one of its items or presses its shortcut, and when
	// the program calls Run. A checkable action's Checked has already
	// flipped by then; SetChecked does not call it. A nil OnRun only
	// flips Checked.
	OnRun func()

	id        string
	label     string
	icon      Icon
	shortcuts []string
	keys      []window.Shortcut // shortcuts parsed; the zero Shortcut for an unreadable one
	disabled  bool
	checkable bool
	checked   bool
	run       func()         // the method value a.Run, made once (MenuItem.Action, Button.OnClick)
	bound     bindSlot[bool] // BindChecked
}

// actionGen counts changes to every Action. A Root compares it with
// the count it last saw, once per Frame, to know when the buttons,
// open menus and palettes that show actions must be brought up to date.
// It is atomic because Roots on different goroutines read it.
var actionGen atomic.Uint64

// NewAction returns an enabled action named label that calls run. id
// names the action for Root.ActionByID and for saved shortcut settings
// ("file.save"); it may be empty.
func NewAction(id, label string, run func()) *Action {
	return &Action{id: id, label: label, OnRun: run}
}

func (a *Action) changed() { actionGen.Add(1) }

// ID returns the id given to NewAction.
func (a *Action) ID() string { return a.id }

// Label returns the action's name as shown in menus and read out.
func (a *Action) Label() string { return a.label }

// SetLabel renames the action ("Undo Typing").
func (a *Action) SetLabel(s string) {
	if s != a.label {
		a.label = s
		a.changed()
	}
}

// Icon returns the action's icon, or nil.
func (a *Action) Icon() Icon { return a.icon }

// SetIcon sets the icon shown in menus and on buttons; nil for none.
// Change the icon with SetIcon rather than by changing what a shown
// Icon draws, so that the places showing it repaint.
func (a *Action) SetIcon(ic Icon) {
	a.icon = ic
	a.changed()
}

// Shortcuts returns the action's shortcuts, as given to SetShortcuts.
func (a *Action) Shortcuts() []string { return slices.Clone(a.shortcuts) }

// SetShortcuts sets the keys that run the action where it is registered
// with Root.AddActions, in the form MenuItem.Shortcut takes
// ("Primary+S", "Ctrl+Shift+Z", "F5"). Every shortcut works; the first
// is the one menus, buttons and the palette show. A shortcut
// window.ParseShortcut cannot read binds nothing, and is shown as
// written. No arguments clears them.
func (a *Action) SetShortcuts(s ...string) {
	a.shortcuts = slices.Clone(s)
	a.keys = a.keys[:0]
	for _, v := range s {
		sc, err := window.ParseShortcut(v)
		if err != nil {
			sc = window.Shortcut{}
		}
		a.keys = append(a.keys, sc)
	}
	a.changed()
}

// shortcut returns the first shortcut, the one shown, or "".
func (a *Action) shortcut() string {
	if len(a.shortcuts) == 0 {
		return ""
	}
	return a.shortcuts[0]
}

// Enabled reports whether the action can run.
func (a *Action) Enabled() bool { return !a.disabled }

// SetEnabled enables or disables the action. A disabled action is
// shown muted everywhere, and Run and its shortcuts do nothing.
func (a *Action) SetEnabled(on bool) {
	if on == a.disabled {
		a.disabled = !on
		a.changed()
	}
}

// Checkable reports whether the action is an on/off setting.
func (a *Action) Checkable() bool { return a.checkable }

// SetCheckable makes the action an on/off setting ("Word Wrap"): menu
// items show a check mark while it is checked, buttons stay pressed,
// and Run flips Checked before it calls OnRun.
func (a *Action) SetCheckable(on bool) {
	if on != a.checkable {
		a.checkable = on
		a.changed()
	}
}

// Checked reports whether a checkable action is on.
func (a *Action) Checked() bool { return a.checked }

// SetChecked turns a checkable action on or off without running it.
// It is kept, but shown nowhere, while the action is not checkable.
func (a *Action) SetChecked(on bool) {
	if on != a.checked {
		a.checked = on
		a.changed()
	}
}

// BindChecked keeps a checkable action's Checked and v in step until
// unbind: the action (and every item and button that shows it) takes
// v's state now and whenever it changes (as SetChecked), and Run, which
// a click on one of its items or its shortcut calls, sets v before
// OnRun is called. Binding again (or BindChecked(nil)) ends the
// previous binding. See Bind. Use it from the goroutine of the Roots
// that show the action.
//
// Experimental: see Value.
func (a *Action) BindChecked(v *Value[bool]) (unbind func()) {
	return a.bound.bind(v, a.SetChecked)
}

// Run runs the action as a click on one of its items would: when it is
// enabled, it flips Checked if the action is checkable, then calls
// OnRun. It does nothing while the action is disabled.
func (a *Action) Run() {
	if a.disabled {
		return
	}
	if a.checkable {
		a.checked = !a.checked
		a.changed()
		a.bound.report(a.checked, func() bool { return a.checked }, nil)
	}
	if a.OnRun != nil {
		a.OnRun()
	}
}

// runFunc returns a.Run as a func(), made once so that copying it into
// items each frame does not allocate.
func (a *Action) runFunc() func() {
	if a.run == nil {
		a.run = a.Run
	}
	return a.run
}

// MenuItem returns a new menu item that shows the action: its Label,
// Shortcut, Icon, Disabled, Checked and Action follow the action, and
// are set from it again each time a menu shows the item, a menu bar
// checks its shortcuts, or (in the macOS menu bar) at each frame, so
// set them on the action, not on the item. The item's Role and Submenu
// stay the item's own. An item that shows an action is used like any
// other: put it in a MenuBar, a context menu (Root.PopupMenu) or a
// submenu, as often as needed.
//
// In a MenuBar the item's shortcut (the action's first) works as
// MenuItem.Shortcut does. Registering the action with Root.AddActions as
// well is harmless, and makes all its shortcuts work, also while the
// menu bar is hidden or absent.
func (a *Action) MenuItem() *MenuItem {
	it := &MenuItem{act: a}
	it.syncAction()
	return it
}

// syncAction sets the fields of an item made by Action.MenuItem from
// its action. It does not allocate.
func (it *MenuItem) syncAction() {
	a := it.act
	if a == nil {
		return
	}
	it.Label = a.label
	it.Shortcut = a.shortcut()
	it.Icon = a.icon
	it.Disabled = a.disabled
	it.Action = a.runFunc()
	if a.checkable {
		it.Checked = &a.checked
	} else {
		it.Checked = nil
	}
}

// SyncMenuItems sets the fields of the items that show an action (made
// by Action.MenuItem), in items and their submenus, from their actions
// again, as radui's own menus do each time they show them. Code that
// shows items outside those menus calls it before it reads them: the
// tray glue in widget/tray does, before each look at its menu. Other
// items are left as they are; nil items are skipped. Call it on the UI
// goroutine.
//
// Experimental: new in 2.1.
func SyncMenuItems(items []*MenuItem) { syncActionItems(items) }

// syncActionItems is syncAction for items and their submenus.
func syncActionItems(items []*MenuItem) {
	for _, it := range items {
		if it == nil {
			continue
		}
		it.syncAction()
		syncActionItems(it.Submenu)
	}
}

// Button returns a new button that shows the action: its text and icon
// are the action's label and icon, it is disabled while the action is,
// it stays pressed while a checkable action is checked (and is then a
// toggle button to screen readers, which also hear the shortcut), and a
// click runs the action. Its text, Icon, Label, OnClick and disabled
// state follow the action; set them on the action, not the button. The
// button's Kind, layout fields and Tooltip are its own.
func (a *Action) Button() *Button {
	b := NewButton("", nil)
	b.act = a
	b.syncAction()
	return b
}

// ToolButton returns a new flat button for a Toolbar that shows the
// action: its icon alone when the action has one (named by the label
// for screen readers, as NewIconButton's), else its label, with a
// tooltip of the label and shortcut ("Save (Ctrl+S)"). It follows the
// action as Button's does, Tooltip included.
func (a *Action) ToolButton() *Button {
	b := NewButton("", nil)
	b.Kind = ButtonFlat
	b.act, b.actTool = a, true
	b.syncAction()
	return b
}

// syncAction sets a button made by Action.Button or ToolButton from
// its action.
func (b *Button) syncAction() {
	a := b.act
	if a == nil {
		return
	}
	text := a.label
	if b.actTool && a.icon != nil {
		text = ""
	}
	b.SetText(text)
	if (b.Icon == nil) != (a.icon == nil) {
		b.Relayout() // an icon that comes or goes changes the size
	}
	b.Icon = a.icon
	b.Label = a.label
	if b.actTool {
		tip := a.label
		if sc := a.shortcut(); sc != "" {
			tip += " (" + shortcutText(sc) + ")"
		}
		b.Tooltip = tip
	}
	b.OnClick = a.runFunc()
	b.SetDisabled(a.disabled)
	b.Invalidate()
}

// attachHook registers a button that shows an action with its Root,
// which brings it up to date when actions change (see attach).
func (b *Button) attachHook() {
	if b.act == nil || b.root == nil {
		return
	}
	b.syncAction()
	b.root.addActionButton(b)
}

// actionOn reports whether the button shows a checkable action that is
// checked: it is then drawn pressed.
func (b *Button) actionOn() bool {
	return b.act != nil && b.act.checkable && b.act.checked
}

// Command returns a command palette entry for the action. Its Title,
// Shortcut, Disabled and Run follow the action: a CommandPalette sets
// them again from the action before it filters and while it shows.
func (a *Action) Command() Command {
	c := Command{act: a}
	c.syncAction()
	return c
}

// ActionCommands returns a command palette entry for each action that
// has a label (see Action.Command), in order: the palette of an app's
// registered actions is NewCommandPalette(ActionCommands(root.Actions()...)).
func ActionCommands(actions ...*Action) []Command {
	var out []Command
	for _, a := range actions {
		if a != nil && a.label != "" {
			out = append(out, a.Command())
		}
	}
	return out
}

// syncAction sets a command made from an action (Action.Command, or
// MenuCommands of an item made by Action.MenuItem) from the action, and
// reports whether its Title changed.
func (c *Command) syncAction() bool {
	a := c.act
	if a == nil {
		return false
	}
	old := c.Title
	c.Title = c.actPrefix + a.label
	c.Shortcut = a.shortcut()
	c.Disabled = a.disabled
	c.Run = a.runFunc()
	return c.Title != old
}

// actionState is a Root's bookkeeping for actions: those registered
// with AddActions, and the buttons that show one.
type actionState struct {
	list    []*Action
	buttons []*Button // attached buttons made by Action.Button or ToolButton
	gen     uint64    // actionGen when they were last brought up to date
}

// addActionButton remembers b, which shows an action, dropping buttons
// that have left the Root.
func (r *Root) addActionButton(b *Button) {
	s := &r.acts
	k := 0
	for _, o := range s.buttons {
		if o != b && o.root == r && o.act != nil {
			s.buttons[k] = o
			k++
		}
	}
	clear(s.buttons[k:])
	s.buttons = append(s.buttons[:k], b)
}

// actionSyncer is implemented by layer widgets that show actions (open
// menus, command palettes), to be brought up to date when one changes.
type actionSyncer interface {
	syncActions()
}

// syncActions brings the buttons, open menus and palettes that show
// actions up to date when an action changed since the last Frame.
// While nothing changed it costs one atomic load.
func (r *Root) syncActions() {
	g := actionGen.Load()
	if g == r.acts.gen {
		return
	}
	r.acts.gen = g
	s := &r.acts
	k := 0
	for _, b := range s.buttons {
		if b.root == r && b.act != nil {
			s.buttons[k] = b
			k++
		}
	}
	clear(s.buttons[k:])
	s.buttons = s.buttons[:k]
	for _, b := range s.buttons {
		b.syncAction()
	}
	for _, l := range r.layers {
		if as, ok := l.Widget.(actionSyncer); ok {
			as.syncActions()
		}
	}
}

// AddActions registers actions with the Root, so their shortcuts work
// anywhere in its window, also for actions that are in no menu. A key
// press runs the first registered, enabled action with a matching
// shortcut when no widget, Root.OnKey or MenuBar shortcut used it and no
// modal layer (a dialog) is open, before Tab and Escape get their usual
// meaning. Adding an action twice does nothing.
func (r *Root) AddActions(actions ...*Action) {
	for _, a := range actions {
		if a != nil && !slices.Contains(r.acts.list, a) {
			r.acts.list = append(r.acts.list, a)
		}
	}
}

// RemoveActions takes actions out of the Root's registered actions.
func (r *Root) RemoveActions(actions ...*Action) {
	r.acts.list = slices.DeleteFunc(r.acts.list, func(a *Action) bool {
		return slices.Contains(actions, a)
	})
}

// Actions returns the registered actions in the order they were added.
// The slice is a copy.
func (r *Root) Actions() []*Action { return slices.Clone(r.acts.list) }

// ActionByID returns the first registered action with id, or nil. An
// empty id finds nothing.
func (r *Root) ActionByID(id string) *Action {
	if id == "" {
		return nil
	}
	for _, a := range r.acts.list {
		if a.id == id {
			return a
		}
	}
	return nil
}

// actionShortcut runs the first registered, enabled action whose
// shortcut matches e, and reports whether one ran.
func (r *Root) actionShortcut(e *KeyEvent) bool {
	if len(r.acts.list) == 0 || r.modalOpen() {
		return false
	}
	we := window.KeyEvent{Key: e.Key, Code: e.Code, Pressed: e.Pressed, Repeat: e.Repeat, Mods: e.Mods}
	for _, a := range r.acts.list {
		if a.disabled {
			continue
		}
		for _, sc := range a.keys {
			if sc.Match(we) {
				a.Run()
				return true
			}
		}
	}
	return false
}

// UndoState is what UpdateUndo reads of an undo stack, such as
// radlib-go's app/undo stack.
type UndoState interface {
	// CanUndo reports whether there is a step to undo.
	CanUndo() bool
	// CanRedo reports whether there is a step to redo.
	CanRedo() bool
	// UndoLabel names the step Undo would undo, such as "Rename", or
	// returns "" when it has no name.
	UndoLabel() string
	// RedoLabel names the step Redo would redo, or returns "".
	RedoLabel() string
}

// UpdateUndo sets an Edit menu's Undo and Redo actions from s: each is
// enabled while there is a step to undo or redo, and labelled "Undo"
// and "Redo", followed by the step's name when it has one ("Undo
// Rename"). Either action may be nil. Call it whenever s changes, for
// example from the stack's change callback; the actions' OnRun should
// call the stack's Undo and Redo. For labels in another language, set
// them with SetLabel from s instead.
func UpdateUndo(undo, redo *Action, s UndoState) {
	set := func(a *Action, verb string, ok bool, name string) {
		if a == nil {
			return
		}
		if name != "" {
			verb += " " + name
		}
		a.SetLabel(verb)
		a.SetEnabled(ok)
	}
	set(undo, "Undo", s.CanUndo(), s.UndoLabel())
	set(redo, "Redo", s.CanRedo(), s.RedoLabel())
}

// syncActions has an open menu measure again, which sets its items from
// their actions (actionSyncer).
func (m *menu) syncActions() {
	m.Relayout()
	m.Invalidate()
}
