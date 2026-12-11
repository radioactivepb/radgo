package eventloop

import "context"

// Document is the loop's view of a DOM document. Browser glue implements
// it over web/dom's *dom.Document (this package does not import web/dom);
// tests supply their own. The loop owns the document's lifecycle state
// (fully active, visibility, readiness) and pushes it to the Document
// through these methods; it never reads that state back. Every method is
// called on the loop goroutine, inside a task or the rendering update.
type Document interface {
	// SetReadyState sets document.readyState and fires readystatechange
	// at the document. Glue: dom.Document.SetReadyState plus a dispatch.
	SetReadyState(s ReadyState)

	// SetHidden mirrors the loop's visibility state into
	// document.visibilityState ("hidden" or "visible"). It fires
	// nothing; the loop asks for visibilitychange separately with Fire.
	SetHidden(hidden bool)

	// NeedsStyleUpdate reports whether style is dirty, so the rendering
	// update can skip documents with nothing to do. Glue:
	// dom.Document.NeedsStyleUpdate.
	NeedsStyleUpdate() bool

	// Fire fires the lifecycle event ev (a plain Event, or a
	// PageTransitionEvent for pageshow and pagehide) at the document or
	// its Window, as the event's definition says. persisted is the
	// PageTransitionEvent persisted flag (always false without bfcache).
	// Glue: dom.Dispatch on the right target.
	Fire(ev LifecycleEvent, persisted bool)
}

// ReadyState is document.readyState, the "current document readiness".
// The zero value is ReadyStateLoading, a new document's state, matching
// web/dom's dom.ReadyState values.
type ReadyState uint8

// Ready states.
const (
	ReadyStateLoading     ReadyState = iota // "loading": the parser is running
	ReadyStateInteractive                   // "interactive": parsing finished
	ReadyStateComplete                      // "complete": the load event is due or fired
)

// String returns the readyState string: "loading", "interactive" or
// "complete", or "" for an unknown value.
func (r ReadyState) String() string {
	switch r {
	case ReadyStateLoading:
		return "loading"
	case ReadyStateInteractive:
		return "interactive"
	case ReadyStateComplete:
		return "complete"
	}
	return ""
}

// LifecycleEvent names an event the loop asks the Document to fire. The
// zero value is invalid.
type LifecycleEvent uint8

// Lifecycle events.
const (
	EventDOMContentLoaded LifecycleEvent = iota + 1 // at the document
	EventLoad                                       // at the Window
	EventPageShow                                   // at the Window
	EventPageHide                                   // at the Window
	EventVisibilityChange                           // at the document
	EventUnload                                     // at the Window
)

// String returns the event type, such as "DOMContentLoaded", or "" for an
// unknown value.
func (e LifecycleEvent) String() string {
	switch e {
	case EventDOMContentLoaded:
		return "DOMContentLoaded"
	case EventLoad:
		return "load"
	case EventPageShow:
		return "pageshow"
	case EventPageHide:
		return "pagehide"
	case EventVisibilityChange:
		return "visibilitychange"
	case EventUnload:
		return "unload"
	}
	return ""
}

// Lifecycle is the lifecycle state of one document: readiness, the
// "delay the load event" count, the page-showing flag, visibility, and
// the load context. It is the entry point the HTML parser and loaders
// call. Get it from Global.Lifecycle; it lives as long as its Global. A
// zero Lifecycle belongs to no document and its methods do nothing.
// Methods are owner-only unless their doc says otherwise.
type Lifecycle struct {
	_ [0]func()
}

// Lifecycle returns the lifecycle of g's document, or nil for a worker
// global. Owner-only.
func (g *Global) Lifecycle() *Lifecycle { panic("sketch") }

// ReadyState returns the document's current readiness. Owner-only.
func (lc *Lifecycle) ReadyState() ReadyState { panic("sketch") }

// Hidden reports the document's visibility state as the loop holds it.
// A new document is visible. Owner-only.
func (lc *Lifecycle) Hidden() bool { panic("sketch") }

// LoadContext returns a context cancelled by Abort, by Unload and when
// the Global closes. Pass it to the document's own load (the navigation
// response body, parser-inserted subresources) so stopping the load
// cancels those fetches. Safe for concurrent use.
func (lc *Lifecycle) LoadContext() context.Context { panic("sketch") }

// DelayLoad increments the document's load-event delay count, for a
// resource that delays the load event (images, stylesheets, iframes,
// scripts). The returned done decrements it once; later calls do
// nothing. done is safe for concurrent use: it is an atomic decrement
// plus a Wake, never a posted task, so it is never refused by
// MaxPending. After the load event has fired, or after Abort, DelayLoad
// returns a done that does nothing. Owner-only.
func (lc *Lifecycle) DelayLoad() (done func()) { panic("sketch") }

// ParserFinished runs the loop's part of the HTML parser's "the end"
// steps (13.2.7): set readiness to interactive; (Stage 2: run the scripts
// that execute when parsing finishes); queue a SourceDOMManipulation task
// that fires DOMContentLoaded; once that task ran and the delay count is
// zero, queue a SourceDOMManipulation task that sets readiness to
// complete, fires load, sets the page-showing flag and fires pageshow.
// These tasks are internal and never refused by MaxPending. No step
// blocks; waiting is done by continuing from later tasks, never by a
// nested loop. Calls after the first, and calls after Abort, do nothing.
// Owner-only.
func (lc *Lifecycle) ParserFinished() { panic("sketch") }

// Abort runs "abort a document" for the loop's part: it cancels
// LoadContext (stopping the document's own fetches), drops pending load
// delays, and the load event will not fire. Readiness stays where it is.
// Owner-only.
func (lc *Lifecycle) Abort() { panic("sketch") }

// SetHidden runs "update the visibility state". The loop is the only
// owner of visibility. If the state changes, it calls Document.SetHidden,
// fires visibilitychange (the caller is already in a task), and changes
// whether the document takes part in rendering and timer alignment.
// Owner-only.
func (lc *Lifecycle) SetHidden(hidden bool) { panic("sketch") }

// Unload runs the basic "unload a document" steps without bfcache. If the
// page is showing, it clears the flag, fires pagehide (persisted false)
// and, if visible, sets hidden and fires visibilitychange. It then fires
// unload, cancels LoadContext and closes the Global. A microtask
// checkpoint follows each event. Owner-only.
func (lc *Lifecycle) Unload() { panic("sketch") }
