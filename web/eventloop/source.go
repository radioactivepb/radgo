package eventloop

import (
	"strconv"
	"time"
)

// TaskSource names a task source (8.1.7.4 Generic task sources, and the
// sources other sections define). The loop keeps one FIFO task queue per
// source, so tasks from one source always run in the order they were
// queued. The zero TaskSource is invalid.
type TaskSource uint8

// Task sources. The order of the constants is the tie-break order of the
// default policy; it carries no other meaning.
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
	// SourceTimer: setTimeout and setInterval callbacks (8.6 Timers).
	SourceTimer
	// SourceIdle: requestIdleCallback callbacks. The default policy runs
	// it only when no other queue has a runnable task.
	SourceIdle

	numSources // one past the last source
)

var sourceNames = [...]string{
	SourceUserInteraction: "user interaction",
	SourceRendering:       "rendering",
	SourceNavigation:      "navigation and traversal",
	SourceNetworking:      "networking",
	SourceDOMManipulation: "DOM manipulation",
	SourcePostedMessage:   "posted message",
	SourceMediaElement:    "media element",
	SourceWebSocket:       "WebSocket",
	SourceRemoteEvent:     "remote event",
	SourceFileReading:     "file reading",
	SourceJSEngine:        "JavaScript engine",
	SourceTimer:           "timer",
	SourceIdle:            "idle",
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
// task, as handed to a Policy.
type QueueState struct {
	Source TaskSource
	// Runnable is the number of runnable tasks (tasks held for documents
	// that are not fully active are not counted).
	Runnable int
	// Wait is how long the oldest runnable task has been queued, by the
	// loop's clock.
	Wait time.Duration
}

// Policy chooses which task queue the loop services next, the choice
// 8.1.7.3 leaves to the user agent ("in an implementation-defined
// manner"). The loop then runs the first runnable task of that queue.
// Pick runs on the loop goroutine.
type Policy interface {
	// Pick returns an index into queues, which is never empty and is
	// ordered by Source. An index out of range makes the loop fall back
	// to the first entry.
	Pick(queues []QueueState) int
}

// DefaultMaxWait is the starvation limit of a PriorityPolicy whose MaxWait
// is zero.
const DefaultMaxWait = 100 * time.Millisecond

// DefaultOrder is the priority order of a PriorityPolicy whose Order is
// nil: user input first, then rendering, then navigation, networking and
// so on, timers late and idle callbacks last. Do not modify it; copy it.
var DefaultOrder = []TaskSource{
	SourceUserInteraction,
	SourceRendering,
	SourceNavigation,
	SourceNetworking,
	SourceDOMManipulation,
	SourcePostedMessage,
	SourceMediaElement,
	SourceWebSocket,
	SourceRemoteEvent,
	SourceFileReading,
	SourceJSEngine,
	SourceTimer,
	SourceIdle,
}

// PriorityPolicy is the default Policy: strict priority with a starvation
// guard. Any queue other than SourceIdle whose oldest runnable task has
// waited longer than MaxWait is picked first (the longest wait wins);
// otherwise the queue earliest in Order is picked. The zero value is
// ready to use. A PriorityPolicy must not be changed while a loop uses it.
type PriorityPolicy struct {
	// Order lists sources from highest to lowest priority. Sources not
	// listed rank below all listed ones, in TaskSource order. Nil means
	// DefaultOrder.
	Order []TaskSource
	// MaxWait is the starvation limit. Zero means DefaultMaxWait; a
	// negative value turns the guard off.
	MaxWait time.Duration
}

// Pick implements Policy.
func (p *PriorityPolicy) Pick(queues []QueueState) int {
	maxWait := p.MaxWait
	if maxWait == 0 {
		maxWait = DefaultMaxWait
	}
	if maxWait > 0 {
		best := -1
		for i, q := range queues {
			if q.Source != SourceIdle && q.Wait > maxWait && (best < 0 || q.Wait > queues[best].Wait) {
				best = i
			}
		}
		if best >= 0 {
			return best
		}
	}
	order := p.Order
	if order == nil {
		order = DefaultOrder
	}
	rank := func(s TaskSource) int {
		for i, o := range order {
			if o == s {
				return i
			}
		}
		return len(order) + int(s)
	}
	best := 0
	for i := 1; i < len(queues); i++ {
		if rank(queues[i].Source) < rank(queues[best].Source) {
			best = i
		}
	}
	return best
}
