package dom

import "time"

// Target is anything events dispatch to: every [Node], and objects
// outside this package (Window, XMLHttpRequest, AbortSignal) that embed
// or hold an [EventTarget].
type Target interface {
	// EventTarget returns the object's listener list.
	EventTarget() *EventTarget
	// ParentForEvent is the object's "get the parent" algorithm (DOM
	// Standard 2.7): the next target on the event path, or nil.
	ParentForEvent(ev *Event) Target
}

// Listener is an event listener's callback. Listeners are compared with
// == to find duplicates (addEventListener is a no-op for the same type,
// callback and capture), so the dynamic type must be comparable and
// equal exactly when the callbacks are the same: a pointer, or a small
// struct holding the JS function object pointer. A Go func value is not
// comparable; wrap it with [ListenerFunc].
//
// HandleEvent reports no error: the bindings report script exceptions
// themselves ("report the exception") and dispatch continues.
type Listener interface {
	HandleEvent(ev Eventer)
}

// ListenerFunc returns a new Listener that calls fn. Each call returns a
// distinct listener, so keep the result to remove it later.
func ListenerFunc(fn func(ev Eventer)) Listener { return &funcListener{fn} }

type funcListener struct{ fn func(Eventer) }

func (f *funcListener) HandleEvent(ev Eventer) { f.fn(ev) }

// OptionalBool is a dictionary member that may be absent.
type OptionalBool uint8

// OptionalBool values. The zero value is "not present".
const (
	Unset OptionalBool = iota
	False
	True
)

// ListenerOptions are AddEventListenerOptions.
type ListenerOptions struct {
	Capture bool
	Once    bool
	// Passive Unset means the default passive value: true for touchstart,
	// touchmove, wheel and mousewheel on a Window, the document, the
	// document element or the body; false otherwise.
	Passive OptionalBool
	// Signal, if set, removes the listener when it aborts; an
	// already-aborted signal means the listener is not added.
	Signal *AbortSignal
}

// EventTarget is a listener list. The zero value is an empty, usable
// list. Not safe for concurrent use.
type EventTarget struct {
	// listeners is copy-on-write: dispatch iterates a snapshot, and
	// removal sets the entry's removed flag, as the standard requires.
	listeners []*listenerEntry
}

type listenerEntry struct {
	typ     string
	cb      Listener
	capture bool
	passive bool
	once    bool
	signal  *AbortSignal
	removed bool
}

// AddEventListener implements addEventListener with an
// AddEventListenerOptions dictionary. owner is the object t belongs to;
// it decides the default passive value: for a *Node owner the rule in
// [ListenerOptions].Passive applies; for other owners Unset means false,
// so the Window resolves its own default before calling. A nil l is
// ignored.
func (t *EventTarget) AddEventListener(owner Target, typ string, l Listener, o ListenerOptions) {
	panic("unimplemented")
}

// RemoveEventListener implements removeEventListener.
func (t *EventTarget) RemoveEventListener(typ string, l Listener, capture bool) {
	panic("unimplemented")
}

// HasListeners reports whether any listener for typ is registered, so
// hosts can skip building events nobody listens to (mousemove).
func (t *EventTarget) HasListeners(typ string) bool { panic("unimplemented") }

// Phase is eventPhase.
type Phase uint8

// Event phases.
const (
	PhaseNone Phase = iota
	PhaseCapturing
	PhaseAtTarget
	PhaseBubbling
)

// EventInit is the EventInit dictionary.
type EventInit struct {
	Bubbles, Cancelable, Composed bool
}

// Eventer is implemented by *Event and by every event type that embeds
// Event (MouseEvent, KeyboardEvent, FocusEvent, CustomEvent ... defined
// by the layers that need them). Dispatch works on the embedded Event.
type Eventer interface {
	DOMEvent() *Event
}

// Event is a DOM event. Create one with [NewEvent] (or embed Event in a
// derived type and call [Event.Init]); a zero Event is uninitialized and
// [Dispatch] refuses it with [ErrInvalidState].
type Event struct {
	scriptSlot

	typ           string
	target        Target
	relatedTarget Target
	current       Target
	phase         Phase
	flags         eventFlags
	timeStamp     time.Duration // relative to the time origin of the creating global
	path          []pathEntry
}

type eventFlags uint16

const (
	evInitialized eventFlags = 1 << iota
	evDispatch
	evStopPropagation
	evStopImmediate
	evCanceled
	evInPassiveListener
	evComposed
	evBubbles
	evCancelable
	evTrusted
)

// pathEntry is a struct of the event path. The shadow fields are kept
// from the start so shadow DOM (later) needs no change to dispatch.
type pathEntry struct {
	invocationTarget             Target
	invocationTargetInShadowTree bool
	shadowAdjustedTarget         Target
	relatedTarget                Target
	rootOfClosedTree             bool
	slotInClosedTree             bool
}

// NewEvent creates an initialized, untrusted event (new Event(type,
// init)). ts is its timeStamp relative to the creating global's time
// origin; the HTML layer supplies it (this package has no clock).
func NewEvent(typ string, init EventInit, ts time.Duration) *Event { panic("unimplemented") }

// Init initializes an embedded Event (the "inner event creation steps")
// for derived event types.
func (e *Event) Init(typ string, init EventInit, ts time.Duration) { panic("unimplemented") }

// InitEvent implements the legacy initEvent; a no-op while dispatching.
func (e *Event) InitEvent(typ string, bubbles, cancelable bool) { panic("unimplemented") }

// DOMEvent implements Eventer.
func (e *Event) DOMEvent() *Event { return e }

// Type returns type.
func (e *Event) Type() string { return e.typ }

// Target returns target (retargeted later for shadow trees).
func (e *Event) Target() Target { return e.target }

// RelatedTarget returns the related target (MouseEvent, FocusEvent),
// or nil.
func (e *Event) RelatedTarget() Target { return e.relatedTarget }

// SetRelatedTarget sets the related target before dispatch; derived
// event constructors call it.
func (e *Event) SetRelatedTarget(t Target) { e.relatedTarget = t }

// CurrentTarget returns currentTarget.
func (e *Event) CurrentTarget() Target { return e.current }

// EventPhase returns eventPhase.
func (e *Event) EventPhase() Phase { return e.phase }

// ComposedPath implements composedPath.
func (e *Event) ComposedPath() []Target { panic("unimplemented") }

// StopPropagation implements stopPropagation (and cancelBubble = true).
func (e *Event) StopPropagation() { e.flags |= evStopPropagation }

// StopImmediatePropagation implements stopImmediatePropagation.
func (e *Event) StopImmediatePropagation() { e.flags |= evStopPropagation | evStopImmediate }

// PropagationStopped reports cancelBubble.
func (e *Event) PropagationStopped() bool { return e.flags&evStopPropagation != 0 }

// PreventDefault implements preventDefault: sets the canceled flag when
// the event is cancelable and the current listener is not passive.
func (e *Event) PreventDefault() { panic("unimplemented") }

// DefaultPrevented returns defaultPrevented.
func (e *Event) DefaultPrevented() bool { return e.flags&evCanceled != 0 }

// Bubbles returns bubbles.
func (e *Event) Bubbles() bool { return e.flags&evBubbles != 0 }

// Cancelable returns cancelable.
func (e *Event) Cancelable() bool { return e.flags&evCancelable != 0 }

// Composed returns composed.
func (e *Event) Composed() bool { return e.flags&evComposed != 0 }

// IsTrusted returns isTrusted.
func (e *Event) IsTrusted() bool { return e.flags&evTrusted != 0 }

// SetTrusted marks a user-agent event as trusted. Only the host (input
// routing, the HTML layer) calls it; the bindings never expose it.
func (e *Event) SetTrusted() { e.flags |= evTrusted }

// TimeStamp returns timeStamp.
func (e *Event) TimeStamp() time.Duration { return e.timeStamp }

// Dispatching reports whether the event is being dispatched.
func (e *Event) Dispatching() bool { return e.flags&evDispatch != 0 }

// Dispatch implements "dispatch" (DOM Standard 2.9) of ev to target:
// build the path through ParentForEvent, invoke capture listeners from
// the top down, at-target listeners, then bubble listeners when ev
// bubbles; honour stopPropagation, stopImmediatePropagation, once
// (removed before the call), passive (preventDefault ignored) and
// listeners added or removed during dispatch; run activation behaviour
// ([ElementHooks].Activation) for click-like events. Returns false when
// the event was canceled. [ErrInvalidState] if ev is uninitialized or
// already dispatching. The path is bounded by Limits.MaxDepth plus the
// window.
func Dispatch(target Target, ev Eventer) (notCanceled bool, err error) { panic("unimplemented") }

// AbortSignal is the DOM AbortSignal, enough for listener removal
// (ListenerOptions.Signal) and fetch. The reason is an opaque JS value
// or Go error. Its own EventTarget fires "abort".
type AbortSignal struct {
	scriptSlot
	target     EventTarget
	aborted    bool
	reason     any
	algorithms []func()
}

// NewAbortController returns a new signal and its abort function
// (AbortController).
func NewAbortController() (s *AbortSignal, abort func(reason any)) { panic("unimplemented") }

// Aborted returns aborted.
func (s *AbortSignal) Aborted() bool { return s.aborted }

// Reason returns reason (nil means "AbortError" DOMException, created
// by the bindings).
func (s *AbortSignal) Reason() any { return s.reason }

// OnAbort adds an abort algorithm; it runs at once if already aborted.
func (s *AbortSignal) OnAbort(fn func()) { panic("unimplemented") }

// EventTarget implements Target.
func (s *AbortSignal) EventTarget() *EventTarget { return &s.target }

// ParentForEvent implements Target; a signal has no parent.
func (s *AbortSignal) ParentForEvent(*Event) Target { return nil }

// Compile-time checks.
var (
	_ Target  = (*Node)(nil)
	_ Target  = (*Document)(nil)
	_ Target  = (*AbortSignal)(nil)
	_ Eventer = (*Event)(nil)
)
