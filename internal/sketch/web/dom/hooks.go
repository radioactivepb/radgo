package dom

// Hooks hold element behaviour that the DOM Standard leaves to other
// specifications ("other applicable specifications" hook points): the
// HTML element insertion, removing, cloning, adopting, attribute change
// and children changed steps, activation behaviour, form-control state
// and the HTML parser's "children parsed" steps. The HTML layer builds
// one Hooks value and shares it among its documents. Hooks are looked
// up by (namespace, local name) once, when an element is created, and
// cached on the element.
//
// A nil *Hooks is valid and means no element behaviour.
type Hooks struct {
	// ForElement returns the hooks for elements with this namespace and
	// local name, or nil for none. It must be a pure function.
	ForElement func(namespace, local string) *ElementHooks
	// NewFormControl, if set, creates the form-control state for a new
	// element, or returns nil if the element is not a form control.
	NewFormControl func(e *Element) FormControl
	// CreateEvent, if set, handles createEvent interface names this
	// package does not define ("mouseevent", "keyboardevent", ...).
	CreateEvent func(d *Document, iface string) (Eventer, bool)
}

// ElementHooks are the specification hooks for one element type. Every
// field may be nil. Hooks run synchronously inside the mutation
// algorithm at the point the DOM Standard names, and must not mutate
// the tree except where noted (the post-connection steps may).
type ElementHooks struct {
	// Inserted: the insertion steps, for e newly inserted (connected or
	// not; check e.IsConnected()).
	Inserted func(e *Element)
	// PostConnection: the post-connection steps, after the whole batch;
	// may run script and mutate the tree (HTML <script> preparation).
	PostConnection func(e *Element)
	// Removed: the removing steps; oldParent is the parent e was removed
	// from, or nil when an ancestor was removed.
	Removed func(e *Element, oldParent *Node)
	// Adopted: the adopting steps.
	Adopted func(e *Element, oldDocument *Document)
	// Cloned: the cloning steps (copy is the new element).
	Cloned func(copy, original *Element, deep bool)
	// AttributeChanged: the attribute change steps. hadOld/hasNew say
	// whether the old and new values are non-null.
	AttributeChanged func(e *Element, local, oldValue string, hadOld bool, newValue string, hasNew bool, namespace string)
	// ChildrenChanged: the children changed steps.
	ChildrenChanged func(e *Element)
	// ChildrenParsed: the HTML "children parsed" steps, when the parser
	// pops e off the stack of open elements (option: update
	// selectedcontent; style: process the sheet; script: see HTMLSink).
	ChildrenParsed func(e *Element)
	// Activation: activation behaviour, run by [Dispatch] for a click
	// whose activation target is e.
	Activation func(e *Element, ev Eventer)
	// LegacyPreActivation and LegacyCanceledActivation: the checkbox and
	// radio legacy steps around dispatch.
	LegacyPreActivation      func(e *Element)
	LegacyCanceledActivation func(e *Element)
}

// FormControl is the form-control state hook: only the questions the
// DOM, the selector adapter and layout ask. The forms package (Stage 1
// "forms", later) implements it per control; web/dom stores it on the
// element and never inspects it otherwise. When an element has no
// FormControl the selector adapter falls back to the attribute rules of
// web/css/selector's HTML adapter (the checked attribute for :checked,
// and so on).
type FormControl interface {
	// MatchPseudoClass answers :checked, :indeterminate, :default,
	// :disabled, :enabled, :required, :optional, :read-write,
	// :read-only, :placeholder-shown, :valid, :invalid, :in-range,
	// :out-of-range, :user-valid, :user-invalid and :autofill; known
	// false for others.
	MatchPseudoClass(name string) (match, known bool)
	// Value is the control's current value (what layout paints in a text
	// field), not the value attribute.
	Value() string
	// Reset runs the reset algorithm (form reset, adoption).
	Reset()
	// Clone copies state for the cloning steps.
	Clone(to *Element) FormControl
}
