package eventloop

import (
	"strconv"
	"time"
)

// TaskSource names a task source: the HTML Standard's label for where a
// task came from (8.1.7.4 Generic task sources, and the sources other
// sections and specifications define). The loop keeps one task queue per
// source, so tasks from one source always run in the order they were
// queued; tasks from different sources may run in any order the Policy
// picks. The zero TaskSource is invalid.
type TaskSource uint8

// Task sources. The order of the constants carries no meaning beyond a
// stable tie-break.
const (
	// SourceUserInteraction: input events (8.1.7.4).
	SourceUserInteraction TaskSource = iota + 1
	// SourceRendering: the "update the rendering" task (8.1.7.3). Only the
	// loop queues it, from Loop.Frame; Post rejects it with ErrBadSource.
	SourceRendering
	// SourceNavigation: the navigation and traversal task source
	// (8.1.7.4), which absorbed the old history traversal task source.
	SourceNavigation
	// SourceNetworking: fetch callbacks ("queue a fetch task") and
	// parser input (8.1.7.4).
	SourceNetworking
	// SourceDOMManipulation: DOM changes made asynchronously, including
	// DOMContentLoaded (8.1.7.4).
	SourceDOMManipulation
	// SourcePostedMessage: postMessage and MessagePort (9.4).
	SourcePostedMessage
	// SourceMediaElement: media element events. Stage 3.
	SourceMediaElement
	// SourceWebSocket: WebSocket events.
	SourceWebSocket
	// SourceRemoteEvent: server-sent events.
	SourceRemoteEvent
	// SourceFileReading: FileReader.
	SourceFileReading
	// SourceJSEngine: the JavaScript engine task source, used for
	// FinalizationRegistry cleanup jobs.
	SourceJSEngine
	// SourceTimer: setTimeout and setInterval callbacks (8.6 Timers),
	// and idle callbacks whose timeout passed.
	SourceTimer
	// SourcePerformanceTimeline: PerformanceObserver callbacks.
	SourcePerformanceTimeline
	// SourceFontLoading: CSS Font Loading (FontFaceSet events, promise
	// settlement).
	SourceFontLoading
	// SourceCanvasBlob: canvas blob serialization (canvas.toBlob).
	SourceCanvasBlob
	// SourceIdle: requestIdleCallback callbacks run in an idle period.
	// The default policy runs it only when no other queue has a runnable
	// task.
	SourceIdle

	numSources // one past the last source
)

var sourceNames = [...]string{
	SourceUserInteraction:     "user interaction",
	SourceRendering:           "rendering",
	SourceNavigation:          "navigation and traversal",
	SourceNetworking:          "networking",
	SourceDOMManipulation:     "DOM manipulation",
	SourcePostedMessage:       "posted message",
	SourceMediaElement:        "media element",
	SourceWebSocket:           "WebSocket",
	SourceRemoteEvent:         "remote event",
	SourceFileReading:         "file reading",
	SourceJSEngine:            "JavaScript engine",
	SourceTimer:               "timer",
	SourcePerformanceTimeline: "performance timeline",
	SourceFontLoading:         "font loading",
	SourceCanvasBlob:          "canvas blob serialization",
	SourceIdle:                "idle",
}

// Valid reports whether s is one of the sources defined above.
func (s TaskSource) Valid() bool { return s > 0 && s < numSources }

// String returns the spec name of the source, such as "DOM manipulation",
// or "TaskSource(N)" for an invalid one. The zero source prints as
// "microtask", since PanicError uses zero for microtasks.
func (s TaskSource) String() string {
	if s == 0 {
		return "microtask"
	}
	if s.Valid() {
		return sourceNames[s]
	}
	return "TaskSource(" + strconv.Itoa(int(s)) + ")"
}

// QueueState describes one task queue that has at least one runnable
// task, as handed to a Policy. It is a value; the Policy may keep it.
type QueueState struct {
	// Source is the queue's task source.
	Source TaskSource
	// Runnable is the number of runnable tasks. Tasks held for documents
	// that are not fully active are not counted.
	Runnable int
	// Wait is how long the oldest runnable task has been queued, by the
	// loop's clock.
	Wait time.Duration
}

// Policy chooses which task queue the loop services next, the choice
// 8.1.7.3 leaves to the user agent ("in an implementation-defined
// manner"). The loop then runs the first runnable task of that queue.
// Pick runs on the loop goroutine and must not call into the loop.
type Policy interface {
	// Pick returns an index into queues, which is never empty, holds
	// each source at most once and is ordered by Source. An index out of
	// range makes the loop use the entry with the longest Wait.
	Pick(queues []QueueState) int
}

// DefaultMaxWait is the starvation limit of a PriorityPolicy whose MaxWait
// is zero.
const DefaultMaxWait = 100 * time.Millisecond

// DefaultHigh returns a new slice with the default high-priority sources,
// highest first: user interaction, then rendering.
func DefaultHigh() []TaskSource {
	return []TaskSource{SourceUserInteraction, SourceRendering}
}

// DefaultLow returns a new slice with the default low-priority sources:
// idle.
func DefaultLow() []TaskSource {
	return []TaskSource{SourceIdle}
}

// PriorityPolicy is the default Policy. It sorts sources into three
// classes: High, Low, and normal (every other source).
//
//  1. Starvation guard: if a normal queue's oldest task has waited longer
//     than MaxWait, the normal queue with the longest wait runs, ahead of
//     High.
//  2. Otherwise the first High source (in slice order) with a runnable
//     task runs.
//  3. Otherwise the normal queue with the longest wait runs (oldest task
//     first across sources, so setTimeout(0) is not stuck behind a burst
//     of network tasks), ties broken by TaskSource order.
//  4. Otherwise the first Low source with a runnable task runs.
//
// The zero value is ready to use and gives the defaults. A PriorityPolicy
// must not be changed while a loop uses it. Pick allocates nothing.
type PriorityPolicy struct {
	// High lists high-priority sources, highest first. Nil means
	// DefaultHigh(); a non-nil empty slice means none.
	High []TaskSource
	// Low lists low-priority sources, highest first. Nil means
	// DefaultLow(); a non-nil empty slice means none.
	Low []TaskSource
	// MaxWait is the starvation limit. Zero (or negative) means
	// DefaultMaxWait.
	MaxWait time.Duration
	// NoStarvationGuard turns rule 1 off.
	NoStarvationGuard bool
}

var (
	defaultHigh = DefaultHigh()
	defaultLow  = DefaultLow()
)

// Pick implements Policy.
func (p *PriorityPolicy) Pick(queues []QueueState) int {
	high, low := p.High, p.Low
	if high == nil {
		high = defaultHigh
	}
	if low == nil {
		low = defaultLow
	}
	in := func(list []TaskSource, s TaskSource) int {
		for i, o := range list {
			if o == s {
				return i
			}
		}
		return -1
	}
	normal := func(s TaskSource) bool { return in(high, s) < 0 && in(low, s) < 0 }
	oldest := -1
	for i, q := range queues {
		if normal(q.Source) && (oldest < 0 || q.Wait > queues[oldest].Wait) {
			oldest = i
		}
	}
	maxWait := p.MaxWait
	if maxWait <= 0 {
		maxWait = DefaultMaxWait
	}
	if !p.NoStarvationGuard && oldest >= 0 && queues[oldest].Wait > maxWait {
		return oldest
	}
	best, rank := -1, len(high)
	for i, q := range queues {
		if r := in(high, q.Source); r >= 0 && r < rank {
			best, rank = i, r
		}
	}
	if best >= 0 {
		return best
	}
	if oldest >= 0 {
		return oldest
	}
	rank = len(low)
	for i, q := range queues {
		if r := in(low, q.Source); r >= 0 && r < rank {
			best, rank = i, r
		}
	}
	if best >= 0 {
		return best
	}
	return 0
}
