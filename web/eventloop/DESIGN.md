# web/eventloop design (API sketch, revision 2, 2026-12-09 1:30 AM CST)

Status: sketch, revised after independent review of d2c431c and aligned
with sketch/web-dom (13b76de) and sketch/js-engine (2328c6c). The `.go`
files hold the documented API. `TaskSource`, `PriorityPolicy`,
`VirtualClock` and the owner checks are implemented and tested; every
other body panics with "sketch". Nothing may import the package until
the sketch is approved.

Sources: WHATWG HTML (living standard, December 2026): 8.1.7 Event loops
(8.1.7.1 Definitions, 8.1.7.2 Queuing tasks, 8.1.7.3 Processing model,
8.1.7.4 Generic task sources), the JavaScript host hooks, 8.6 Timers,
8.7 Microtask queuing, Animation frames, "unload a document", "update
the visibility state", 13.2.7 The end. Also requestIdleCallback, Long
Tasks, Resize Observer, Intersection Observer, Paint Timing. Section
numbers drift; names are authoritative. The spec site was not reachable
from the sandbox for this revision, so the rendering step order (section
8) follows the review and must be rechecked against the spec text when
implementing.

## 1. Purpose

The event loop is the single scheduler of a niton renderer. It decides
when parser input, network callbacks, input, timers, microtasks and
rendering run, and runs them on one goroutine so the DOM needs no locks.
Stage 1 has no JavaScript, but the loop already has the shape the engine
needs, so DOM, layout and fetch code is written against it now.

Not a general Go scheduler or worker pool (one task at a time by
design). Not here: fetching, parsing, DOM event dispatch, session
history, bindings. Those call into it.

## 2. Placement

- `web/eventloop` in radlib-go, as "Where things live" decides. Package
  name is the spec's term; no stutter (`eventloop.Loop`, `Global`).
- Imports the standard library only. It does not import radui-go,
  web/dom, script/js or image/gfx/displaylist. web/dom and script/js do
  not import it either. niton's binding glue joins them (section 10).

## 3. Ownership, posting and back-pressure

- One goroutine owns a `Loop` at a time: the one in `Run`, or the test
  driving `Step`, `RunUntilIdle`, `Advance`. Ownership moves only between
  turns; `Run` may be called again from another goroutine after the
  previous `Run` returned (the caller supplies the happens-before edge).
- All tasks, microtasks, callbacks and rendering hooks run on the owner.
- Safe from any goroutine: `Loop.Post`, `Loop.Frame`, `Loop.Wake`,
  `Loop.Close`, `Global.Post`, `Global.PostWait`, the `DelayLoad` done
  func, `Lifecycle.LoadContext`, and the getters `Kind`, `Clock`,
  `Global.Document`, `Parent`, `Loop`, `TimeOrigin`, `Context`.
- Checks: an always-on atomic turn flag panics if a driver method is
  called during a turn (re-entry or a second driver). The goroutine-ID
  check (stack header parse) runs on every owner-only call in `-race`
  builds and with `Options.CheckOwner`; a header that does not parse
  panics, so the check cannot silently turn off. Both panic with an
  error wrapping `ErrWrongGoroutine`, and task recovery re-panics them.
- `Loop.Post(src, fn)` is for tasks with no document. Document tasks go
  through `Global.Post`. Post never blocks.
- Budgets count only external posts: `MaxPending` (65,536) across the
  loop, `MaxPendingPerGlobal` (4,096) per document, and a separate
  `InputReserve` (1,024) for user interaction so input still gets in
  under a flood. Over a budget, Post returns `ErrQueueFull` (wraps
  `ErrTooLarge`).
- Loop-internal queueing is never counted or refused: due timers,
  `PostAfter` tasks, lifecycle tasks (DOMContentLoaded, load), the
  rendering task, `DelayLoad` done (an atomic decrement plus `Wake`).
- Producers wait with `Global.PostWait(ctx, src, fn)`, which blocks
  until there is room or ctx ends (it panics on the owner, where it would
  deadlock). The alternative reader pattern: keep one chunk task in
  flight and fetch the next chunk when that task runs.

## 4. API overview

| Group | API |
|---|---|
| Loop | `New(kind, *Options)`, `Run(ctx)`, `Close`, `Wake`, `Kind`, `Clock`, `CurrentSource` |
| Tasks | `Loop.Post`, `Loop.PostAfter`, `Global.Post`, `Global.PostWait`, `Global.PostAfter` |
| Policy | `Policy`, `QueueState`, `PriorityPolicy`, `DefaultHigh`, `DefaultLow`, `DefaultMaxWait` |
| Microtasks | `QueueMicrotask`, `MicrotaskCheckpoint`, `ScriptHost` |
| Globals | `NewGlobal(doc, parent)`, `SetFullyActive`, `FullyActive`, `Close`, `Context`, `TimeOrigin` |
| Timers | `SetTimeout(delay, fn)`, `SetInterval`, `ClearTimer`, `SetTimerAlignment`, `TimerID` |
| Frames | `RequestAnimationFrame`, `CancelAnimationFrame`, `FrameCallbackID` |
| Idle | `RequestIdleCallback(timeout, fn)`, `CancelIdleCallback`, `IdleDeadline` |
| Rendering | `Frame`, `FrameSource`, `Loop.Frame`, `SetNeedsRendering`, `RenderStep`, `RenderSteps`, `StyleUpdater`, `LayoutUpdater`, `Painter`, `Rendering`, `UpdateStyleAndLayout` |
| Lifecycle | `Document`, `ReadyState`, `LifecycleEvent`, `Lifecycle` (`LoadContext`, `DelayLoad`, `ParserFinished`, `Abort`, `SetHidden`, `Unload`) |
| Testing | `Step`, `RunUntilIdle`, `Advance`, `Clock`, `SystemClock`, `VirtualClock` |
| Errors | `ErrClosed`, `ErrBadSource`, `ErrBadFrame`, `ErrTooLarge` (wrapped by `ErrQueueFull`, `ErrTooManyCallbacks`, `ErrMicrotaskBudget`, `ErrStepLimit`), `ErrScriptTimeout`, `ErrNotVirtual`, `ErrGlobalClosed`, `ErrUnsupported`, `ErrWrongGoroutine`, `*PanicError`, `LongTask` |

Zero values fail closed: a zero `Loop`, or one made with a zero `Kind`,
is closed and runs nothing; a zero `Global` returns `ErrGlobalClosed`; a
zero `TaskSource`, `LifecycleEvent` or `Frame` is rejected. A nil
`*Options`, zero fields and a zero `PriorityPolicy` mean the defaults.
The zero `ReadyState` is "loading", a new document's real state.

`Global.Context` stores a context, against API.md's rule; it is the
document's lifetime, which callers cannot know, so the exception is
documented on the method.

## 5. Task queues, held tasks and the policy

- One logical FIFO per `TaskSource` (16 sources: user interaction,
  rendering, navigation and traversal, networking, DOM manipulation,
  posted message, media element, WebSocket, remote event, file reading,
  JavaScript engine, timer, performance timeline, font loading, canvas
  blob serialization, idle). Tasks of one source run in queue order.
- Storage: each source queue is a set of sub-queues, one per Global plus
  one for document-less tasks. Every task gets a loop-wide sequence
  number. A per-source min-heap holds the head sequence of each
  sub-queue whose Global is fully active. Picking the next task is
  O(log n); held tasks are never scanned. Sub-queues are keyed by the
  concrete `*Global`, never by an interface value.
- `Global.SetFullyActive(false)` (pushed by navigation; the loop never
  polls the document) removes the Global's sub-queues from the heaps;
  `true` puts them back, so held tasks run in their original order.
- `Global.Close` drops the sub-queues; a task already picked is checked
  again at dequeue and skipped if its Global closed.
- Each turn (8.1.7.3): poll the ScriptHost if woken; queue due timers;
  build a `QueueState` per source with runnable tasks; ask the `Policy`;
  run that source's first runnable task; microtask checkpoint; long-task
  report.
- `PriorityPolicy` (zero value = default): High (user interaction, then
  rendering), Low (idle), everything else normal. Normal queues run
  oldest task first across sources, so `setTimeout(0)` is not stuck
  behind a network burst. A normal queue waiting over `MaxWait` (100 ms)
  beats High (starvation guard; `NoStarvationGuard` turns it off). Low
  runs only when nothing else can.
- Background throttling is per Global: `SetTimerAlignment(d)` rounds
  timer deadlines of a hidden document up to multiples of d.

## 6. Microtasks and the JavaScript engine

Decision (resolving review finding 6 against the js-engine sketch): there
is exactly one microtask FIFO per loop. Without an engine the loop keeps
it. With an engine it is the script/js `Agent`'s job queue, as the
engine's DESIGN section 5 defines, and the loop drives it. The engine
has no HostEnqueuePromiseJob hook for the host to implement; promise
jobs go straight onto its queue. `ScriptHost` uses the engine's names:

| ScriptHost | script/js | Used for |
|---|---|---|
| `EnqueueMicrotask(fn)` | `Agent.EnqueueMicrotask(realm, fn)` | every `Loop.QueueMicrotask` while an engine is set |
| `RunJobs()` | `Agent.RunJobs()` (calls `Poll` first) | step 1 of the checkpoint |
| `Poll()` | `Agent.Poll()` | after `Loop.Wake` (wired to `AgentOptions.Wake`) |
| `ClearKeptObjects()` | `Agent.ClearKeptObjects()` | last checkpoint step |
| `Interrupt()` | `Agent.Interrupt()` (sticky, any goroutine) | watchdog, cancellation, Close |
| `ClearInterrupt()` | `Agent.ClearInterrupt()` | before the next task after an interrupt |
| `NotifyRejectedPromises()` | glue over `HostHooks.PromiseRejectionTracker` | HTML step after RunJobs |

Ordering with Go microtasks: web/dom's `Agent.QueueMicrotask` hook is
set to `Loop.QueueMicrotask`, which forwards to `EnqueueMicrotask`. So a
MutationObserver notification and promise reactions sit in one FIFO in
the order they were queued, as HTML requires (queueMicrotask and promise
jobs keep their relative order too).

The checkpoint ("perform a microtask checkpoint"):

1. If the performing flag is set, return; set it.
2. Without an engine: run Go microtasks FIFO, up to `MaxMicrotasks`
   (over it: `ErrMicrotaskBudget`, rest left queued). With an engine:
   arm a watchdog (`ScriptTimeout`, 10 s, on the loop's clock) that calls
   `Interrupt`, then `RunJobs`. A termination error goes to `OnError`
   (never stops the loop); remaining jobs stay queued and run in the next
   checkpoint after `ClearInterrupt`.
3. `NotifyRejectedPromises`. (IndexedDB cleanup: out of scope.)
4. `ClearKeptObjects`.
5. Clear the flag.

The same watchdog covers each task that runs script. "Can run script" is
checked by promise jobs themselves, in the glue's `HostHooks.RunJob`
(skip when the Global is not fully active or scripting is off; prepare
and clean up to run script around the job). `HostHooks.EnqueueCleanupJob`
glue uses `Global.PostAfter(0, SourceJSEngine, run)`, which is internal
and never refused. "Clean up after running script" calls
`MicrotaskCheckpoint` when the JS stack empties; inside `RunJobs` the
performing flag makes that a no-op.

## 7. Timers

Per Global, the "map of active timers" (8.6):

- `SetTimeout(delay, fn)`, `SetInterval(delay, fn)` (duration first,
  like `time.AfterFunc` and `PostAfter`) return a positive `TimerID`.
  IDs count from 1 and skip IDs in use on wrap; `ClearTimer` serves both
  clear functions.
- Negative delay is 0. Nesting: let L be the current task's timer
  nesting level (0 if it is not a timer task; microtasks reset the
  current task, so they count as 0). If L > 5 and delay < 4 ms, delay =
  4 ms. The new timer's level is L+1. Intervals reapply the rule.
- "Run steps after a timeout" orders by (deadline, start sequence), so
  equal deadlines run in call order. A min-heap feeds due timers to the
  timer queue as internal tasks.
- The queued timer task checks the map: a timer cleared after it fired
  but before its task ran does not call fn.
- Idle callbacks whose timeout passes are queued on `SourceTimer`.
- WebIDL `long` conversion of milliseconds is the bindings' job.

## 8. Update the rendering

Rendering is a task on the rendering task source, queued by
`Loop.Frame` when the loop wants a frame (frames coalesce; newest wins).
The loop calls `FrameSource.SetNeedsFrames(true)` only while animation
frame callbacks are pending, a Global was marked with
`SetNeedsRendering`, or a document `NeedsStyleUpdate`.

Docs: the loop's fully active, visible Globals with a document, in tree
order (`NewGlobal`'s parent, parents first), minus those with no work.
Every step runs for all docs before the next step starts (step-major),
with a microtask checkpoint after each step that runs callbacks.
`CurrentSource` reports `SourceRendering` throughout.

1. `StepReveal`, `StepAutofocus`, `StepResize`, `StepScroll`,
   `StepMediaQueries`, `StepAnimations`, `StepFullscreen`,
   `StepContextLost` via `RenderSteps.RunStep`.
2. Animation frame callbacks, per doc: snapshot the IDs, call each
   still in the map with `Frame.Time - TimeOrigin`.
3. Style (`StyleUpdater.UpdateStyle`; glue calls web/dom's
   `Document.UpdateStyle(cascade, UpdateStyleOptions{Hints, Changed})`),
   then layout (`LayoutUpdater.UpdateLayout`, web/layout; `Changed` tells
   it what to relayout).
4. `StepResizeObservers`; while any doc reports more, repeat 3 and 4.
5. `StepFocusFixup`, `StepViewTransitionOps`,
   `StepIntersectionObservers`, `StepPaintTiming`.
6. One `Painter.Paint(docs, frame)` for all docs: one display-list
   Transaction per frame, so no frame is half-updated. `Frame.Seq`
   travels with it beside the display list's own epoch.
7. `StepTopLayerRemovals`.

Style and layout stay two interfaces (review suggested merging): web/dom
owns style and web/layout owns layout, and step 4 repeats both. Hook
errors go to `OnError` and never stop the loop; a doc whose style or
layout failed is left out of this frame's paint.
`UpdateStyleAndLayout(g)` is the forced path for layout reads.

Idle periods: when nothing is runnable and the next frame and timer are
far enough away, the loop starts an idle period (at most 50 ms) and
queues idle callbacks on `SourceIdle`. Optional for Stage 1.

## 9. Document lifecycle and loading

- The loop owns lifecycle state and pushes it to `Document`
  (`SetReadyState`, `SetHidden`, `Fire`) and reads only
  `NeedsStyleUpdate`. Fully active comes from navigation through
  `Global.SetFullyActive`. `ReadyState` values equal web/dom's
  `dom.ReadyState` (Loading, Interactive, Complete); glue converts.
- `Global.Lifecycle()` is the entry point for loaders and the parser.
  `LoadContext()` is cancelled by `Abort`, `Unload` and Global close;
  the navigation body fetch and parser-inserted subresources use it.
- Fetch: `fetch.Callbacks` run on fetch goroutines (fetch sketch,
  section 12). Glue wraps each step in `g.Post` or `g.PostWait` on
  `SourceNetworking`: that is "queue a fetch task".
- Parser: web/dom's `HTMLParser` (`Write`, `Run(maxTokens)`, `Close`).
  A networking task writes a chunk and runs a bounded number of tokens;
  if tokens remain it re-queues itself with
  `Global.PostAfter(0, SourceNetworking, ...)`, so input and rendering
  interleave. At EOF the glue calls `Lifecycle.ParserFinished`.
- `DelayLoad` returns done for images, stylesheets, iframes; done is
  callable from any goroutine.
- `ParserFinished` (13.2.7 The end, loop part): interactive; (Stage 2:
  deferred scripts); queue DOMContentLoaded; when the delay count is zero,
  queue complete, load, page showing, pageshow. All internal tasks.
- No nested loops. "Spin the event loop" is always a continuation in a
  later task. Parser-blocking scripts (Stage 2) pause the parser and
  resume it from the script's task.
- `SetHidden`: the loop is the only owner of visibility; it updates the
  Document, fires visibilitychange, and changes rendering and timer
  alignment.
- `Unload` (no bfcache): if page showing, clear it, fire pagehide and,
  if visible, hide and fire visibilitychange; then unload; cancel
  LoadContext; close the Global.
- Navigation and session history stay in niton or a later package.

## 10. Seams

| Seam | Here | Implemented by (glue) |
|---|---|---|
| Agent | one `dom.Agent` per `Loop` | niton glue sets `agent.QueueMicrotask = func(fn func()) { _ = loop.QueueMicrotask(fn) }` |
| Document | `Document` | glue over `*dom.Document` (`SetReadyState`, `NeedsStyleUpdate`, `dom.Dispatch`) |
| Rendering steps | `RenderSteps` | glue over web/dom (resize, scroll, observers) |
| Style | `StyleUpdater` | `dom.Document.UpdateStyle` |
| Layout | `LayoutUpdater` | web/layout (no sketch yet) |
| Paint | `Painter` | paint phase emitting one displaylist `Transaction` |
| Frames | `FrameSource`, `Loop.Frame` | radui vsync adapter |
| JS | `ScriptHost`, `Wake` | glue over `*js.Agent` (section 6) |

web/dom's own DESIGN (open question 13) recommends exactly this split:
neither package imports the other, and this loop's `-race` owner check
is what enforces web/dom's single-goroutine rule.

## 11. Errors, panics, budgets, shutdown

- A panic in a task, microtask or callback becomes `*PanicError` and
  goes to `OnError`; the loop keeps running. With `OnError` nil, only a
  `*PanicError` stops `Run`/`Step` (a Go bug, state may be broken);
  page-caused errors (hook errors, script termination, budgets) are
  dropped and the loop goes on. `ErrWrongGoroutine` panics are re-raised,
  never recovered.
- Long tasks over `LongTask` (50 ms) go to `OnLongTask`.
- Bounds (zero = default): `MaxPending`, `MaxPendingPerGlobal`,
  `InputReserve`, `MaxCallbacks` (65,536 per Global per kind),
  `MaxMicrotasks` (1,048,576 per checkpoint), `MaxMicrotaskQueue`
  (1,048,576), `MaxIdleSteps` (1,048,576 per `RunUntilIdle`, then
  `ErrStepLimit`), `ScriptTimeout` (10 s).
- `Run(ctx)`: on cancellation, `Interrupt`, finish the current task,
  return an error wrapping `ctx.Err()`; the loop stays usable.
- `Close` from any goroutine only marks closed, cancels every Global's
  contexts, calls `Interrupt` and wakes the owner. Teardown (dropping
  tasks, microtasks, timers) happens on the owner, in `Run` or the next
  `Step`.

## 12. Workers

`KindWorker` shares the core (queues, policy, microtasks, timers,
owner model): one Global with no Document, no rendering, no Lifecycle.
rAF there returns `ErrUnsupported`. Worker creation, MessagePort and
shared or service workers come later. `KindWorklet` is reserved.

## 13. Testing plan

- Deterministic: `VirtualClock` (container/heap; stop removes at once)
  with `Step`, `RunUntilIdle`, `Advance`; frames by calling `Loop.Frame`.
  No test sleeps.
- Ordering tests transcribed to Go (no JS yet), logging from tasks,
  microtasks and callbacks: task, microtask, next task; microtask from a
  microtask runs in the same checkpoint; nested checkpoint is a no-op;
  timer order by deadline then call; 4 ms clamp once the setting task's
  level is above 5; microtasks reset nesting; clear after fire but before
  run; interval clearing itself; rAF added during rAF waits a frame;
  cancelling a later rAF in the same frame; step-major order across two
  documents; one Paint per frame; held tasks keep order across
  SetFullyActive; starvation guard; setTimeout(0) under a network flood;
  DOMContentLoaded then load; load waits for DelayLoad; Unload event
  order; budgets never refuse internal tasks.
- WPT to transcribe: `html/webappapis/timers`,
  `html/webappapis/update-rendering`, `html/webappapis/microtask-queuing`,
  readiness tests under `html/dom/documents`, and
  `html/browsers/browsing-the-web/unloading-documents`. With the engine,
  run the JS originals through testharness.js.
- Race tests: many goroutines `Post`/`PostWait` while running; `Close`
  during `Run`, `Frame`, `Post`; done funcs from other goroutines;
  concurrent `VirtualClock` use. `-race` also enables the owner check.
- Fuzz: random Post, SetTimeout, Clear, Frame, SetFullyActive and Close
  sequences against invariants (per-source FIFO, timer order, nothing of
  a closed Global runs, nothing runs off the owner).
- Before push: gofmt; go vet on linux/amd64, 386, arm64, darwin/arm64,
  windows/amd64; `go test -race -count=1`.

## 14. For the Library Manager (script/js)

The review asked for a HostEnqueuePromiseJob hook that feeds this loop's
FIFO, with `agent.RunJobs` only for test262. The js-engine sketch instead
owns the FIFO and lets the host drive it, and this revision follows the
engine. Changes to record in `script/js/ast/DESIGN-REVIEW.md` (embedding
section): `agent.RunJobs()` is step 1 of web/eventloop's checkpoint,
followed by NotifyRejectedPromises and `agent.ClearKeptObjects()`;
"can run script" lives in `HostHooks.RunJob`; `AgentOptions.Wake` is
wired to `Loop.Wake`; Interrupt is sticky and cleared by the loop before
the next task. Mismatches to decide (no engine API is invented here):

1. `Agent.EnqueueMicrotask` needs a `*Realm`, but web/dom's
   `Agent.QueueMicrotask(fn func())` and other Go microtasks have none.
   Allow a nil realm for host microtasks, or which realm should glue use?
2. A Go panic in a host microtask becomes `*InternalError` and kills the
   agent. Should host microtask panics be reported (as `*HostError`)
   instead, so a DOM bug does not kill all script on the page?
3. Interrupt is polled at step charges. A Go microtask that re-queues
   itself charges no steps, so `RunJobs` never returns. Should RunJobs
   check `Interrupted` between jobs?
4. Confirm the reviewer's finding 6 is superseded by the engine's
   section 5 model.

## 15. Open questions

1. Agents and processes: cross-origin iframes need their own loop and
   goroutine before site isolation. Is one loop per tab enough for
   Stage 1?
2. The initial about:blank Window reuse (one Window, two Documents) does
   not fit one Global per Document. Add `Global.SetDocument`?
3. Input: does web/dom post `SourceUserInteraction` tasks, or does the
   loop own an input queue that coalesces pointermove and wheel per
   frame?
4. Should Post return a cancel handle ("remove all tasks" for one source
   of one document, such as an aborted media load)?
5. Rendering step order (section 8) must be rechecked against the spec
   text; the sandbox could not reach it.
6. web/layout has no sketch yet: `LayoutUpdater` and `Painter`'s
   iframe nesting are guesses at its shape.
7. Owner-check cost in race builds: one stack read per owner-only call.
   Sample if large race tests slow down.

## Pick-up notes (work paused by Josh, 2026-12-09 5:45 AM CST)

- **Done:** API sketch (this file, stubs, package doc, two runnable Examples); TaskSource, PriorityPolicy, VirtualClock and the owner check implemented and tested; independent review (approve with changes), all 14 findings handled; aligned with sketch/web-dom 13b76de and sketch/js-engine 2328c6c. Sent to the Library Manager for approval 2026-12-09 5:40 AM CST; no answer yet.
- **Review status:** sketch reviewed once; Library Manager review pending.
- **Next:** on approval, implement on be/eventloop: queues and policy, Post/PostWait and budgets, timers, microtask checkpoint over ScriptHost, Lifecycle, update the rendering, then Run/Step/RunUntilIdle; tests transcribed from WPT html/webappapis (timers, update-rendering) with VirtualClock.
- **Open questions:** section 14 (realm for host microtasks, host-microtask panics, interrupting self-requeuing Go microtasks, confirm finding 6 superseded) and section 15; recheck the rendering step order against the HTML spec text.
