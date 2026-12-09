# web/eventloop design (API sketch, 2026-12-08 9:30 PM CST)

Status: sketch for review. The `.go` files hold the documented types and
signatures. `TaskSource`, `PriorityPolicy`, `VirtualClock` and the owner
check are implemented and tested; every other body panics with "sketch".
Nothing may import the package until the sketch is approved.

Sources: WHATWG HTML (living standard, December 2026): 8.1.7 Event loops
(8.1.7.1 Definitions, 8.1.7.2 Queuing tasks, 8.1.7.3 Processing model,
8.1.7.4 Generic task sources), the JavaScript host hooks section, 8.6
Timers, 8.7 Microtask queuing, Animation frames, the document lifecycle
sections ("unload a document", "update the visibility state"), and
13.2.7 The end. Also requestIdleCallback, Long Tasks, Resize Observer,
Intersection Observer. Section numbers drift; names are authoritative.

## 1. Purpose

The event loop is the single scheduler of a niton renderer: it decides
when parser input, network callbacks, input events, timers, microtasks
and rendering run. Stage 1 has no JavaScript, but the loop must already
have the shape the engine needs, so DOM, layout and fetch code is written
against it from the start and JS slots in without changing callers.

## 2. Placement

- Package `web/eventloop` in radlib-go, as "Where things live" decides
  (the event loop belongs to the library). Name: the spec's term; no
  stutter (`eventloop.Loop`, `eventloop.Global`).
- Imports: the standard library only. No radui-go, no `web/dom`, no
  `script/js`, no `image/gfx/displaylist` (all unapproved or unwritten).
  Each is reached through a small interface at the seam (section 10).
- Not here: session history and navigation, the HTML parser, fetch,
  event dispatch (web/dom), bindings. They call into this package.

## 3. Ownership model

- One goroutine owns each `Loop`. It is the goroutine that calls `Run`,
  or, in tests, the one calling `Step`, `RunUntilIdle` and `Advance`.
  Ownership binds on the first such call.
- Every task, microtask, timer callback, animation frame callback and
  rendering hook runs on the owner. Documents, the DOM, style and layout
  data are touched only there, so none of them need locks.
- Safe from any goroutine: `Loop.Post`, `Global.Post`, `Loop.Frame`,
  `Loop.Close`, the `done` func from `Loading.DelayLoad`, and the
  accessors `Kind`, `Clock`, `Global.Document`, `Global.Loop`,
  `Global.TimeOrigin`, `Global.Context`. Everything else is owner-only,
  and its doc comment says so.
- Misuse check: owner-only methods compare the caller's goroutine ID
  (parsed from `runtime.Stack`) with the owner. The check is on in
  `-race` builds (the `race` build tag) and with `Options.CheckOwner`.
  A mismatch panics with an error wrapping `ErrWrongGoroutine`; it is a
  programmer error, as API.md allows. The cost (one stack read) keeps it
  out of release builds.
- Post never runs the function itself and never blocks. The queue is
  bounded (`MaxPending`); over it, Post returns `ErrQueueFull`.
  Back-pressure for streams is "one task in flight": the body reader
  posts the next chunk from the task that parsed the previous one.
- One window loop per similar-origin window agent, so same-origin
  iframes share a loop. Cross-origin frames get their own loop once there
  is a process model (open question 3).

## 4. API overview

| Group | API |
|---|---|
| Loop | `New(*Options)`, `Run(ctx)`, `Close`, `Kind`, `Clock`, `CurrentSource` |
| Tasks | `Post(src, doc, fn)`, `PostAfter(d, src, doc, fn)`, `Global.Post` |
| Policy | `Policy`, `QueueState`, `PriorityPolicy`, `DefaultOrder`, `DefaultMaxWait` |
| Microtasks | `QueueMicrotask`, `MicrotaskCheckpoint`, `ScriptHost` |
| Globals | `NewGlobal(doc)`, `Global.Close`, `Context`, `TimeOrigin` |
| Timers | `SetTimeout`, `SetInterval`, `ClearTimer`, `TimerID` |
| Frames | `RequestAnimationFrame`, `CancelAnimationFrame`, `FrameCallbackID` |
| Idle | `RequestIdleCallback`, `CancelIdleCallback`, `IdleDeadline` |
| Rendering | `Frame`, `FrameSource`, `Loop.Frame`, `SetNeedsRendering`, `RenderStep`, `RenderSteps`, `StyleUpdater`, `LayoutUpdater`, `Painter`, `Rendering`, `UpdateStyleAndLayout` |
| Documents | `Document`, `Readiness`, `LifecycleEvent`, `Loading` (`DelayLoad`, `ParserFinished`, `Abort`, `SetHidden`, `Unload`) |
| Testing | `Step`, `RunUntilIdle`, `Advance`, `Clock`, `SystemClock`, `VirtualClock` |
| Errors | `ErrClosed`, `ErrBadSource`, `ErrQueueFull`, `ErrTooManyCallbacks`, `ErrMicrotaskBudget`, `ErrNotVirtual`, `ErrGlobalClosed`, `ErrUnsupported`, `ErrWrongGoroutine`, `*PanicError`, `LongTask` |

Zero values fail closed. A zero `Loop`, and a loop made with a zero
`Kind`, is closed: `Run`, `Step` and `Post` return `ErrClosed`, nothing
runs. A zero `Global` returns `ErrGlobalClosed`. A zero `TaskSource`,
`LifecycleEvent` or `Frame` is rejected. Zero `Options` fields mean the
documented defaults; a zero `PriorityPolicy` is the default policy; a
zero `VirtualClock` works from the zero time. The zero `Readiness` is
"loading", which is a new document's readiness, not a failure.

## 5. Task sources and the selection policy

- One FIFO queue per `TaskSource`: user interaction, rendering,
  navigation and traversal (the old history traversal source merged into
  it), networking, DOM manipulation, posted message, media element,
  WebSocket, remote event, file reading, JavaScript engine, timer, idle.
  Tasks from one source run in queue order, as 8.1.7.1 requires.
- A task carries its document (`Post`'s `doc`). A task is runnable when
  it has no document or its document is fully active. Non-runnable tasks
  stay in place; later runnable tasks of the same queue may run first, as
  the spec's "first runnable task" allows. `Global.Close` discards a
  document's tasks ("remove all tasks").
- Each iteration (8.1.7.3): move due timers into the timer queue, build
  a `QueueState` per queue with runnable tasks, ask the `Policy`, run the
  first runnable task of the chosen queue, then perform a microtask
  checkpoint, then report a long task if any.
- Default `PriorityPolicy`: strict priority in `DefaultOrder` (user
  interaction, rendering, navigation, networking, DOM manipulation,
  posted message, media, WebSocket, remote event, file reading, JS
  engine, timer, idle). Starvation guard: a non-idle queue whose oldest
  runnable task waited over `MaxWait` (100 ms) runs first, longest wait
  first. Idle runs only when nothing else is runnable.
- The policy is the `Policy` interface (`Pick([]QueueState) int`), so
  niton can try Chrome-like schedulers (input bursts, frame-deadline
  aware) without changing the loop.

## 6. Microtasks and JavaScript hooks

- One microtask queue per loop. `QueueMicrotask(fn)` appends. Without
  JS, microtasks are Go funcs: MutationObserver delivery, `queueMicrotask`
  glue, slot-change and custom-element reactions later.
- `MicrotaskCheckpoint` follows "perform a microtask checkpoint": a
  re-entrancy flag; drain FIFO (microtasks queued meanwhile run in the
  same checkpoint); notify about rejected promises; ClearKeptObjects;
  clear the flag. IndexedDB transaction cleanup is out of scope.
- It runs after every task, after each rendering step that runs
  callbacks, and when the JS stack empties ("clean up after running
  script"; the bindings call it).
- Engine to host (no interface needed; glue in the bindings package):
  HostEnqueuePromiseJob is `QueueMicrotask(func(){ run job })`,
  HostEnqueueFinalizationRegistryCleanupJob is
  `Post(SourceJSEngine, ...)`, HostEnqueueTimeoutJob is `PostAfter`.
  This matches script/js/DESIGN.md: the embedder drains the agent's jobs
  from its own loop. With jobs funnelled into our queue, `agent.RunJobs`
  is not needed; if the engine keeps its own job queue, the glue runs
  `agent.RunJobs` as one microtask (open question 1).
- Host to engine: `ScriptHost` with `NotifyRejectedPromises`,
  `ClearKeptObjects` (both at checkpoint end) and `Interrupt` (from
  cancellation and `Close`, any goroutine; maps to `agent.Interrupt`).
- Budget: `MaxMicrotasks` per checkpoint (default 1<<20). Over it the
  loop reports `ErrMicrotaskBudget` and returns to tasks; the rest run
  at the next checkpoint. This bounds a Go microtask that re-queues
  itself. JS loops are bounded by the engine's step budget.
- Incumbent and entry realms: HostMakeJobCallback and
  HostCallJobCallback carry them inside the glue's closure; the loop
  stores nothing per realm.

## 7. Timers

Go form of 8.6 Timers, per `Global` ("map of active timers"):

- `SetTimeout(fn, delay)` and `SetInterval(fn, delay)` return a
  positive `TimerID`. IDs increase from 1 per global and skip IDs still
  in use when they wrap. `ClearTimer` serves both clear functions.
- Negative delay is 0. Nesting: every timer task carries a nesting
  level. Let L be the current task's level if it is a timer task, else
  0. If L is above 5 and the delay is under 4 ms, the delay becomes
  4 ms. The new timer's level is L+1. Intervals re-run the initialization steps with the same ID, so
  the clamp applies to them too.
- Ordering: "run steps after a timeout" orders by (deadline, start
  sequence), so equal deadlines run in call order, and a shorter timer
  set later but due earlier runs first. A min-heap on that pair feeds the
  timer queue when the clock passes the deadline.
- When the queued timer task runs, it checks the ID is still in the
  map; a timer cleared after it fired but before its task ran does not
  call `fn`. A callback that clears its own interval stops it.
- Timer tasks for documents that are not fully active are held like any
  task. Throttling hidden documents (Chrome's 1 s budget) is allowed by
  the spec and left to a later `Policy` or option.
- Clock: `Clock` (`Now`, `AfterFunc`). `SystemClock` is real time.
  `VirtualClock` moves only on `Advance`; its callbacks fire in deadline
  then registration order on the calling goroutine.
- `PostAfter` is the general "run steps after a timeout" for other
  specs (HostEnqueueTimeoutJob, `<meta refresh>` later).
- Millisecond conversion and WebIDL `long` wrapping are the bindings'
  job; this API takes `time.Duration`.

## 8. Update the rendering

Current HTML queues "update the rendering" as a task on the rendering
task source when a navigable has a rendering opportunity. Here:

1. The `FrameSource` (radui's window vsync in the browser; a test or
   headless timer elsewhere) delivers `Frame{Seq, Time, Interval}` with
   `Loop.Frame`, from any goroutine. The loop calls
   `SetNeedsFrames(true)` only while it has pending animation frame
   callbacks or a document marked by `SetNeedsRendering`, so an idle page
   costs no wakeups.
2. `Frame` queues one rendering task; newer frames replace a queued one
   (coalescing). The policy ranks it right after user input.
3. The rendering task: take the loop's fully active documents in tree
   order (container before content); drop hidden ones and ones with no
   pending work ("unnecessary rendering"; also render-blocked ones
   later). For each remaining document, in order:
   - `RenderSteps.RunStep`: reveal, autofocus, resize, scroll, media
     queries, animations, fullscreen (each followed by a microtask
     checkpoint);
   - run the animation frame callbacks: snapshot the IDs, call each one
     still in the map with `Frame.Time - TimeOrigin`, checkpoint after
     each, so callbacks added meanwhile wait one frame and cancelled ones
     are skipped;
   - `StyleUpdater.UpdateStyle` (web/css/cascade over web/dom), then
     `LayoutUpdater.UpdateLayout` (web/layout); then
     `StepResizeObservers`, repeating style, layout and the step while it
     reports more (depth rule is the DOM side's job);
   - `StepPaintTiming`, `StepIntersectionObservers`;
   - `Painter.Paint(doc, frame)`: record changed pictures and layers as
     an `image/gfx/displaylist` Transaction and commit it. The
     compositor applies it to its Scene and presents on the next vsync.
     The transaction's epoch is the display list's; `Frame.Seq` travels
     with it so the renderer can match frames.
4. Errors from hooks go to `OnError`; a style error skips layout and
   paint of that document for that frame only.

`UpdateStyleAndLayout(doc)` is the forced, synchronous path for
`getComputedStyle`, layout reads and hit testing.

The idle period (requestIdleCallback): when no queue is runnable and the
next frame (from `Frame.Interval`) and next timer are at least a few
milliseconds away, the loop starts an idle period of up to 50 ms and
queues due idle callbacks on `SourceIdle`. Timeouts queue them anyway.
Optional; may ship after Stage 1.

## 9. Document lifecycle and loading

- `Document` (implemented by web/dom): `FullyActive`, `Hidden`,
  `SetReadiness` (also fires readystatechange), `Fire(ev, persisted)`.
- Readiness: loading, interactive, complete (`Readiness`).
- Loading entry points, per document (`Global.Loading()`):
  - Fetch: navigation and subresource fetches run on fetch goroutines.
    `fetch.Callbacks` run there (fetch sketch, section 12); the glue
    wraps each step as `g.Post(SourceNetworking, ...)`, which is "queue
    a fetch task". Pass `g.Context()` to `Fetcher.Fetch` so unloading the
    document aborts its fetches.
  - Parser: each body chunk is a networking task that feeds web/html's
    incremental parser (not yet written). At EOF the parser calls
    `ParserFinished`.
  - Subresources that delay the load event call `DelayLoad` and the
    returned `done` when finished (any goroutine).
- `ParserFinished` runs the loop's part of 13.2.7 The end: interactive;
  (Stage 2: deferred scripts); queue DOMContentLoaded (DOM manipulation);
  when the delay count reaches zero, queue a task that sets complete,
  fires load, then pageshow.
- No spinning. The spec's "spin the event loop" (in the end, in
  parser-blocking scripts, in `alert()` later) is never a nested loop.
  Each algorithm stops and resumes in a later task (a continuation),
  because a nested loop would re-enter DOM code mid-mutation and break
  the owner model. Parser-blocking scripts will pause the parser and
  resume it from the script's load task.
- Visibility: `SetHidden` runs "update the visibility state" and fires
  visibilitychange; hidden documents skip rendering.
- Unload: `Unload` fires pagehide (persisted false), sets hidden, fires
  unload, then closes the Global (tasks dropped, fetches aborted).
  bfcache is out of scope, so persisted is always false.
- `Abort` stops the load: no load event, delays dropped.
- Navigation and session history stay in niton or a later
  `web/navigation`; they create Documents and Globals and call these
  entry points.

## 10. Seams for packages that do not exist yet

No `sketch/web-dom`, `sketch/js-engine` or `sketch/web-layout` branch
existed on 2026-12-08 at 9:25 PM CST, so the seams are interfaces:

| Seam | Interface | Implemented by |
|---|---|---|
| DOM document | `Document` | web/dom |
| Rendering steps | `RenderSteps` | web/dom (resize, scroll, observers) |
| Style | `StyleUpdater` | web/css/cascade glue |
| Layout | `LayoutUpdater` | web/layout |
| Paint | `Painter` | paint phase, emitting displaylist Transactions |
| Frames | `FrameSource` + `Loop.Frame` | radui window vsync adapter (in radui or niton) |
| JS engine | `ScriptHost` + `QueueMicrotask`/`Post`/`PostAfter` | bindings glue over script/js |

## 11. Errors, panics, budgets, shutdown

- Errors follow API.md: sentinels for branchable conditions, one typed
  error (`*PanicError{Source, Value, Stack}`).
- A panic in a task, microtask or callback is recovered, wrapped in
  `*PanicError` and passed to `OnError`; the loop keeps running, since
  one bad callback must not kill a tab. With `OnError` nil, the loop
  stops and `Run`/`Step` return the error (fail closed: state may be
  inconsistent and nobody is told otherwise).
- Long tasks: a task plus its checkpoint over `LongTask` (50 ms) goes to
  `OnLongTask` with source, document, start and duration, for devtools
  and the Long Tasks API.
- Bounds: `MaxPending` tasks (1<<16), `MaxCallbacks` per global for
  each of timers, animation frames and idle callbacks (1<<16),
  `MaxMicrotasks` per checkpoint (1<<20). All configurable; zero means
  default.
- Run(ctx): on cancellation, `ScriptHost.Interrupt`, the current task
  finishes (Go cannot pre-empt it), and Run returns an error wrapping
  `ctx.Err()`. The loop is not closed; Run may be called again.
- Close: from any goroutine, idempotent. Run returns nil after the
  current task; all globals close (contexts cancelled); queued work is
  dropped unrun.

## 12. Workers

Worker loops (`KindWorker`) share the core: queues, policy, microtasks,
timers, `PostAfter`, owner model. They have one Global with no Document,
no rendering and no Loading. rAF on dedicated workers (OffscreenCanvas)
returns `ErrUnsupported` for now. Worker creation, MessagePort, the
"run a worker" algorithm and shared or service workers are later work.
Worklet loops (`KindWorklet`) are reserved only.

## 13. Testing plan

- Deterministic mode: `VirtualClock` plus `Step`, `RunUntilIdle` and
  `Advance`; frames delivered by calling `Loop.Frame` directly. No test
  sleeps.
- Event-loop ordering tests transcribed to Go (there is no JS): each
  test logs from tasks, microtasks and callbacks and compares the log.
  Cases: task then microtask then next task; microtask queued from a
  microtask runs in the same checkpoint; nested checkpoint is a no-op;
  timers ordering by deadline then call order; nested timers clamp to
  4 ms once the setting task's level is above 5; clearTimeout after fire but before the task runs;
  interval clearing itself; rAF callbacks added during rAF wait a frame;
  cancelAnimationFrame of a later callback in the same frame; held tasks
  for an inactive document; starvation guard; DOMContentLoaded before
  load and after interactive; load waits for `DelayLoad`.
- WPT sources to transcribe: `html/webappapis/timers` (nesting,
  ordering, negative and huge delays, clear semantics),
  `html/webappapis/update-rendering` (step order, unnecessary rendering,
  rAF timestamps), `html/webappapis/microtask-queuing`,
  `html/syntax/parsing` readiness tests and
  `html/browsers/browsing-the-web/unloading-documents` (event order).
  Once the engine exists, run the JS originals through `testharness.js`.
- Race tests: many goroutines `Post` while the loop runs; `Close` during
  `Run`, `Frame` and `Post`; `DelayLoad` done from other goroutines.
  `go test -race` also turns the owner check on, so wrong-goroutine
  calls in other packages' tests fail loudly.
- Fuzz the scheduler with random Post/SetTimeout/Clear/Frame sequences
  against invariants: per-source FIFO, timer order, no task for a closed
  global runs, no task runs off the owner.
- Before push: gofmt, go vet on linux/amd64, 386, arm64, darwin/arm64,
  windows/amd64, `go test -race`.

## 14. Open questions

1. JS job queue: should script/js put promise jobs straight into
   `QueueMicrotask` (one queue, spec-shaped), or keep `agent.RunJobs`
   and run it as a microtask? This sketch prefers the first.
2. The rendering task as a task on the rendering source vs. a fixed step
   after every task: the former matches the current spec; confirm
   frame-deadline handling with the radui vsync adapter.
3. Agents and processes: one window loop per similar-origin window
   agent means cross-origin iframes need their own loop and goroutine
   before site isolation exists. Is a loop per tab enough for Stage 1?
4. The initial about:blank Window reuse (one Window, two Documents) does
   not fit one Global per Document. Allow `Global.SetDocument`?
5. Event dispatch for input: does web/dom post `SourceUserInteraction`
   tasks, or does the loop own an input queue with coalescing of
   pointermove and wheel (Chrome does this per frame)?
6. Hidden-document timer throttling and background tab budgets: a
   `Policy` concern or a loop option?
7. Should `Post` return a cancel handle for tasks (needed by
   "remove all tasks" for one source, e.g. aborting a media load)?
8. Owner check cost in race builds: parsing `runtime.Stack` on every
   owner-only call may slow large race tests; sample it instead?
