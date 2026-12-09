package eventloop

// Document is the loop's view of a DOM document. web/dom implements it;
// until it exists, tests and glue supply their own. Every method is
// called on the loop goroutine.
type Document interface {
	// FullyActive reports whether the document is fully active (7.3.3).
	// Tasks for a document that is not fully active are held.
	FullyActive() bool

	// Hidden reports whether the document's visibility state is
	// "hidden". Hidden documents are skipped by the rendering update.
	Hidden() bool

	// SetReadiness sets the current document readiness
	// (document.readyState) and fires readystatechange at the document.
	SetReadiness(r Readiness)

	// Fire fires the lifecycle event ev at the document or its Window,
	// as the event's definition says. persisted is the pageshow and
	// pagehide persisted flag (always false without bfcache).
	Fire(ev LifecycleEvent, persisted bool)
}

// Readiness is the current document readiness. The zero value is
// ReadinessLoading, a new document's readiness.
type Readiness uint8

// Document readiness values.
const (
	ReadinessLoading     Readiness = iota // "loading"
	ReadinessInteractive                  // "interactive"
	ReadinessComplete                     // "complete"
)

// String returns the readyState string: "loading", "interactive" or
// "complete", or "" for an unknown value.
func (r Readiness) String() string {
	switch r {
	case ReadinessLoading:
		return "loading"
	case ReadinessInteractive:
		return "interactive"
	case ReadinessComplete:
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

// Loading is the loading state of one document: the parser's entry
// points into the loop and the "delay the load event" count. Get it from
// Global.Loading. A zero Loading belongs to no document and its methods
// do nothing. Methods are owner-only unless their doc says otherwise.
type Loading struct {
	_ [0]func()
}

// Loading returns the loading state of g's document, or nil for a worker
// global. Owner-only.
func (g *Global) Loading() *Loading { panic("sketch") }

// Readiness returns the document's current readiness. Owner-only.
func (ld *Loading) Readiness() Readiness { panic("sketch") }

// DelayLoad increments the document's load-event delay count, for a
// resource that delays the load event (images, stylesheets, iframes,
// scripts). The returned done decrements it once; later calls do nothing.
// done is safe for concurrent use: from another goroutine it posts the
// decrement as a SourceNetworking task. After the load event has fired,
// DelayLoad returns a done that does nothing. Owner-only.
func (ld *Loading) DelayLoad() (done func()) { panic("sketch") }

// ParserFinished runs the HTML parser's "the end" steps (13.2.7) that
// belong to the loop: set readiness to interactive; (Stage 2: run the
// list of scripts that will execute when the document has finished
// parsing); queue a SourceDOMManipulation task that fires
// DOMContentLoaded; once that task ran and the delay count is zero, queue
// a SourceDOMManipulation task that sets readiness to complete, fires
// load, then pageshow. No step blocks: waiting is done by continuing from
// later tasks, never by spinning a nested loop. Calls after the first do
// nothing. Owner-only.
func (ld *Loading) ParserFinished() { panic("sketch") }

// Abort runs "abort a document" for the loop's part: pending load delays
// are dropped, readiness stays where it is, and load does not fire.
// Fetches started with the Global's context are not cancelled by Abort;
// the navigation code cancels them. Owner-only.
func (ld *Loading) Abort() { panic("sketch") }

// SetHidden runs "update the visibility state": if the state changes, it
// fires visibilitychange synchronously (the caller is already in a task)
// and changes whether the document takes part in rendering. Owner-only.
func (ld *Loading) SetHidden(hidden bool) { panic("sketch") }

// Unload runs the basic "unload a document" steps without bfcache: fire
// pagehide (persisted false), set the visibility to hidden, fire unload,
// then close the Global. Microtasks are checkpointed between events.
// Owner-only.
func (ld *Loading) Unload() { panic("sketch") }
