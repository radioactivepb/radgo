package widget

import "sync"

// maxValuePasses bounds how many times one Set may start notifying
// again because subscribers keep changing the value they are told of.
const maxValuePasses = 1000

// Value is an observable value: it holds a T and tells its subscribers
// when it changes. Widgets bind to it with their Bind... methods (such
// as Switch.BindOn and TextField.BindText), and any widget with an
// On... callback and a setter binds with Bind, so one Value can drive
// several widgets and the application's own logic at once.
//
// Experimental: new in 0.3; the binding API may change before it is
// declared stable.
//
// A Value is used like a widget, from the UI goroutine only (see
// Threading in the package doc): Get, Set and Subscribe, and the
// subscribers, run there. PostSet is the one method that is safe from
// any goroutine; it hands the change to the UI goroutine through a
// Poster such as the Root. Nothing about a Value is global: it knows
// only its own subscribers.
//
// Set does nothing when the new value equals the old one, by the
// equality the Value was made with: == for NewValue, the function given
// to NewValueFunc. The zero Value holds T's zero value and has no
// equality, so each Set notifies. A Value must not be copied after
// first use.
type Value[T any] struct {
	v     T
	equal func(a, b T) bool
	subs  []*valueSub[T] // replaced, never changed in place, while notifying
	gen   uint64         // counts changes

	busy    bool         // notifying
	again   bool         // the value changed while notifying
	from    *valueSub[T] // the subscriber that made the latest change, not told of it
	running *valueSub[T] // the subscriber being called

	mu     sync.Mutex // guards posted and pend (PostSet)
	posted bool
	pend   T
}

type valueSub[T any] struct {
	fn   func(T)
	dead bool
	// view marks a binding's subscription: a Set made while it runs
	// (by the app's code reacting to the widget's setter) is not its own
	// change, so it is told of it, and the widget ends up showing the
	// final value. A binding's own edits name it explicitly (set).
	view bool
}

// Poster runs functions on a UI goroutine. *Root is one: its Post runs
// a function at the Root's next Frame. Value.PostSet takes one, so a
// view model that is updated from other goroutines can be given its
// Root, or in tests anything that runs the functions in order on one
// goroutine.
//
// Experimental: new in 0.3, with Value.
type Poster interface {
	Post(fn func())
}

// NewValue returns a Value holding x, whose Set does nothing when the
// new value == the current one. For a T whose == is not the equality
// you want (time.Time, which compares the location and monotonic
// reading; a float that may be NaN, which never equals itself and so
// always notifies), use NewValueFunc.
//
// Experimental: see Value.
func NewValue[T comparable](x T) *Value[T] {
	return &Value[T]{v: x, equal: func(a, b T) bool { return a == b }}
}

// NewValueFunc returns a Value holding x, whose Set does nothing when
// equal(old, new) reports true. A nil equal makes every Set notify,
// which suits slices and structs that are replaced, not changed in
// place (slices.Equal is a good equal for a []T of comparable T).
//
// Experimental: see Value.
func NewValueFunc[T any](x T, equal func(a, b T) bool) *Value[T] {
	return &Value[T]{v: x, equal: equal}
}

// Get returns the value.
func (v *Value[T]) Get() T { return v.v }

// Set stores x and, unless it equals the current value, calls every
// subscriber with it, in the order they subscribed. A subscriber is
// not told of a change it makes itself: a Set of the Value made while
// a subscriber runs, whether it calls Set directly, calls a setter of a
// widget bound to the Value (whose binding reports the edit), or calls
// other code that ends up setting it, counts as that subscriber's
// change, so the others are told of the new value and it is not, which
// keeps two-way bindings from echoing. A Set made while subscribers are
// being called stores the value at once and starts the round again with
// it once the subscriber returns, so every subscriber's last call is
// with the final value.
//
// Subscribers that keep changing the value back and forth would never
// end: after 1000 rounds for one Set, Set panics.
func (v *Value[T]) Set(x T) {
	from := v.running
	if from != nil && from.view {
		from = nil
	}
	v.set(x, from)
}

func (v *Value[T]) set(x T, from *valueSub[T]) {
	if v.equal != nil && v.equal(v.v, x) {
		return
	}
	v.v = x
	v.gen++
	v.from = from
	if v.busy {
		v.again = true
		return
	}
	v.busy = true
	defer func() { v.busy, v.again, v.running, v.from = false, false, nil, nil }()
	for pass := 0; ; pass++ {
		if pass == maxValuePasses {
			panic("widget: Value.Set: subscribers keep changing the value")
		}
		v.again = false
		skip := v.from
		for _, s := range v.subs {
			if s.dead || s == skip {
				continue
			}
			v.running = s
			s.fn(v.v)
			if v.again {
				break
			}
		}
		v.running = nil
		if !v.again {
			return
		}
	}
}

// Subscribe calls fn with the new value each time the value changes,
// until cancel is called. fn is not called with the current value (Bind
// does that). Cancel may be called more than once, and from fn itself;
// a subscriber added or cancelled while subscribers are being called
// is first called, or no longer called, from the next change.
func (v *Value[T]) Subscribe(fn func(T)) (cancel func()) {
	s := v.subscribe(fn, false)
	return func() { v.unsubscribe(s) }
}

func (v *Value[T]) subscribe(fn func(T), view bool) *valueSub[T] {
	s := &valueSub[T]{fn: fn, view: view}
	v.subs = append(v.subs[:len(v.subs):len(v.subs)], s)
	return s
}

func (v *Value[T]) unsubscribe(s *valueSub[T]) {
	if s.dead {
		return
	}
	s.dead = true
	subs := make([]*valueSub[T], 0, len(v.subs))
	for _, o := range v.subs {
		if o != s {
			subs = append(subs, o)
		}
	}
	v.subs = subs
}

// PostSet sets the value to x on p's goroutine (p.Post), and may be
// called from any goroutine: it is how a worker, a network reply or a
// file watcher updates a Value that widgets are bound to. While an
// earlier PostSet is still waiting to run, x replaces its value instead
// of posting another update, so a producer faster than the frame rate
// (a live counter, a playback position) costs one Set per frame. Give
// every PostSet of one Value the same Poster.
//
// Like Root.Post, a waiting update never runs once the app's loop has
// ended.
func (v *Value[T]) PostSet(p Poster, x T) {
	v.mu.Lock()
	v.pend = x
	queued := v.posted
	v.posted = true
	v.mu.Unlock()
	if queued {
		return
	}
	p.Post(func() {
		v.mu.Lock()
		x := v.pend
		var zero T
		v.pend, v.posted = zero, false
		v.mu.Unlock()
		v.Set(x)
	})
}

// Bind keeps a view and v in step both ways, for any widget with an
// On... callback and a setter (or anything else that shows a value):
//
//	edited, unbind := widget.Bind(v, seek.SetPosition)
//	seek.OnSeek = edited
//
// Bind calls apply with v's value at once and again each time v
// changes, while the binding lasts. Call edited with the new value when
// the user changes the view, usually by setting it as the widget's
// On... callback: it sets v, and every other binding and subscriber of
// v is told. Calls to edited made while apply runs are ignored, so a
// setter that calls its On... callback (TextField.SetText does) does
// not echo back into v, and apply is not called with a change that
// edited made. If code the setter calls changes v (a subscriber, or an
// On... callback that normalizes with v.Set), apply is called again
// with the new value, so the view always ends up showing v. Normalize
// with v.Set here: a change made by calling the widget's setter again
// while apply runs is ignored too (a widget's own Bind... method does
// take it as an edit). After unbind, apply is no
// longer called and edited does nothing; unbind may be called more
// than once. While bound, change v, not the widget: a setter that does
// not call its On... callback leaves v stale, and a later v.Set of the
// old value then does nothing.
//
// Bind takes the widget's callback field; to keep it free for the
// application, use the widget's own Bind... method where it has one
// (Switch.BindOn, Slider.BindValue). For a view that only shows v
// (a Label of a number), ignore edited:
//
//	widget.Bind(count, func(n int) { label.SetText(strconv.Itoa(n)) })
//
// The binding holds the view through v until unbind: it does not end
// when the widget leaves the tree. Use it on the UI goroutine, like v.
//
// Experimental: see Value.
func Bind[T any](v *Value[T], apply func(T)) (edited func(T), unbind func()) {
	b := newBinding(v, apply, nil)
	return b.edited, b.unbind
}

// binding is one Bind: v's changes go to apply, edits to v.
type binding[T any] struct {
	v        *Value[T]
	sub      *valueSub[T]
	apply    func(T)
	applying bool
	done     bool

	// For a widget's Bind... slot (report):
	editing bool // an edit is being reported: v's subscribers are running
	inOn    bool // the widget's On... callback runs, called within the current apply
	echo    T    // the value of the setter's report on was called with, while inOn
}

// newBinding binds v to apply; slot, if not nil, gets the binding
// before its first apply, so that reports made by it are the binding's.
func newBinding[T any](v *Value[T], apply func(T), slot *bindSlot[T]) *binding[T] {
	b := &binding[T]{v: v, apply: apply}
	b.sub = v.subscribe(b.show, true)
	if slot != nil {
		slot.b = b
	}
	ok := false
	defer func() {
		if !ok {
			v.unsubscribe(b.sub)
			if slot != nil && slot.b == b {
				slot.b = nil
			}
		}
	}()
	// Show the value now. A change the app's code makes meanwhile (an
	// On... callback the setter calls) reaches the binding as its
	// subscriber: at once when v is idle, or in v's next round when
	// Bind is called from a subscriber. Running as the binding's own
	// subscriber, such a change is not credited to the subscriber that
	// called Bind, so that one is told of it too.
	prev := v.running
	v.running = b.sub
	b.show(v.v)
	v.running = prev
	ok = true
	return b
}

// show applies x to the view; edits it reports meanwhile are ignored,
// but for those report forwards.
func (b *binding[T]) show(x T) {
	was, wasOn := b.applying, b.inOn
	b.applying, b.inOn = true, false
	defer func() { b.applying, b.inOn = was, wasOn }()
	b.apply(x)
}

func (b *binding[T]) edited(x T) {
	if b.done || b.applying {
		return
	}
	b.set(x)
}

// set sets v to x, a change the view made.
func (b *binding[T]) set(x T) {
	from := b.sub
	if r := b.v.running; b.v.busy && r != nil && !r.view {
		// A subscriber set the widget (f.SetText from a subscriber of
		// the Value the field is bound to): the change is that
		// subscriber's, so it is not told of it, and this binding is,
		// which leaves the widget as it is.
		from = r
	}
	b.v.set(x, from)
}

func (b *binding[T]) unbind() {
	if b.done {
		return
	}
	b.done = true
	b.v.unsubscribe(b.sub)
}

// bindSlot is where a widget keeps the binding of one of its
// properties (Switch.BindOn), so that the binding hears the user's
// edits without taking the On... field the application sets.
type bindSlot[T any] struct {
	b *binding[T]
}

// report tells the bound Value, if any, that the widget's value became
// x (the user's edit, or a setter that reports its change, such as
// TextField.SetText), then calls on, the widget's On... callback (and
// any internal hooks; nil for none), once with the widget's value as
// get returns it after v's subscribers ran: a subscriber that changes
// v (normalizing it, say) has had its value applied by then, so on is
// told what the widget shows and v holds (#311). When the subscribers
// put back exactly the value v had before the edit (a refused choice),
// on is not called: nothing changed. A Value without an equality
// cannot tell, and on is called.
//
// Reports made while the binding applies v's value to the widget are
// not edits: the setter's own report of the applied value (with its
// display transform, such as a single-line field's line breaks made
// spaces) is dropped, and on is called with it as the setter would
// unbound, unless the apply runs for this widget's own edit, whose
// report calls on once at its end. But a report of another value made
// from inside that on, by the app's code calling the widget's setter
// again (OnChange normalizing with SetText), is a real change and sets
// v (#294).
func (s *bindSlot[T]) report(x T, get func() T, on func(T)) {
	b := s.b
	if b == nil || b.done {
		if on != nil {
			on(x)
		}
		return
	}
	call := func(y T) {
		if on == nil {
			return
		}
		was := b.inOn
		b.inOn = true
		defer func() { b.inOn = was }()
		on(y)
	}
	switch {
	case b.applying && b.editing:
		// Applying a subscriber's change during this widget's own
		// edit: the edit's report calls on with the final value.
		return
	case b.applying && (!b.inOn || b.v.equal != nil && b.v.equal(x, b.echo)):
		// The echo of the value being applied (or the same text
		// set again from on): not an edit.
		prev := b.echo
		b.echo = x
		call(x)
		b.echo = prev
		return
	}
	v := b.v
	old, gen := v.v, v.gen
	nested := b.editing
	b.editing = true
	b.set(x)
	b.editing = nested
	if nested {
		// A subscriber called the widget's setter during its edit:
		// v has the change, and the edit's report calls on.
		return
	}
	if v.gen > gen+1 && v.equal != nil && v.equal(v.v, old) {
		return // the subscribers put the old value back
	}
	call(get())
}

// bind replaces the slot's binding with one of v (none for nil v).
func (s *bindSlot[T]) bind(v *Value[T], apply func(T)) (unbind func()) {
	if s.b != nil {
		s.b.unbind()
		s.b = nil
	}
	if v == nil {
		return func() {}
	}
	b := newBinding(v, apply, s)
	return func() {
		b.unbind()
		if s.b == b {
			s.b = nil
		}
	}
}
