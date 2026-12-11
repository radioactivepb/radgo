# script/js: engine design and embedding API sketch

Status: API sketch for review, 2026-12-08 9:30 PM CST, revised 9:36 PM CST
for the documentation gate and web/eventloop (branch
`sketch/js-engine`). It supersedes the earlier design in this file
(2026-12-08). Section 18 lists what changed and why. The Go skeleton is
`script/js/*.go` (embedding API) and `script/js/parser` (parser API).
Every body panics with "unimplemented". The inputs are PLAN.md
("JavaScript engine", "Browser readiness"), `script/js/ast`, and the
strict review `script/js/ast/DESIGN-REVIEW.md` on `au/js-ast` with its
binding corrections. The web/dom sketch (`sketch/web-dom`) agreed the
wrapper-slot shape (section 10.2).

Rules: pure Go, no cgo, stdlib plus radlib-go only. radlib-go never
imports radui-go. Every exported identifier has a doc comment. Zero values
and errors fail closed.

## 1. Goals and non-goals

- `script/js/ast`: syntax tree, tokens, scopes/bindings, WTF-8 helpers.
  Done; reviewed 2026-12-08, see `ast/DESIGN-REVIEW.md` for what must
  change before the parser and compiler build on it.
- `script/js/parser`: lexer, recursive-descent parser, early errors, and a
  resolver pass that builds scopes and resolves identifiers. Not started.
- `script/js`: runtime. Values, objects, realms, the bytecode compiler,
  the interpreter, built-ins, modules, job queue and embedding API. The
  compiler lives here too, so it can use runtime types directly.
- `script/js/internal/test262`: test262 runner (realm per test, harness
  includes, strict/sloppy double run, module fixtures, async tests via
  `print`, negative phases). Reports pass rates by directory.
Goals for the first release:
- ECMA-262 2026 (ES2026) in full, including Annex B and explicit resource
  management (`using`, `await using`, DisposableStack,
  AsyncDisposableStack).
- An embedding API that niton's WebIDL bindings can be generated against:
  platform objects, wrapper identity, exotic hooks, a WindowProxy global,
  host-driven jobs, module loading and incumbent tracking.
- Safe on hostile code. Steps, memory, call depth and an Interrupt bound
  every resource. No input crashes the process: there is no reachable Go
  stack overflow and no unbounded allocation.
- Conformance is measured with test262, per directory, with no
  regressions allowed.

Non-goals (first release):
- Stage 3 proposals: decorators, import defer, export defer, source phase
  imports, import text and bytes, immutable ArrayBuffer, ShadowRealm,
  legacy RegExp statics as proposed (`legacy-regexp`), error stack
  accessor, Iterator.prototype.join, await dictionary,
  nonextensible-applies-to-private.
- Temporal and ECMA-402 (Intl, test262 `intl402/`). There is a hook for
  Intl (section 10.5).
- A JIT, or any second tier. Bytecode and inline caches are kept so a
  later tier has a clean input.
- Multi-agent shared memory. A SharedArrayBuffer works inside one agent,
  and `Atomics.wait` on the main thread throws, as browsers do. Sharing
  with workers and `$262.agent` come later (section 14, stage 7).
- Proper tail calls (`tail-call-optimization`). V8 and SpiderMonkey do not
  ship them. See open question 6.
- Reflection-based Go value conversion (`ValueOf(any)`). Bindings convert
  explicitly, typed per WebIDL.
- Isolated worlds (extension content scripts). Each wrapper slot holds one
  wrapper.

Josh said "start simpler", so this sketch fixes the public API and the
internal layout. Each internal package gets its own review when its branch
lands (section 15).

## 2. Spec sections

- ECMA-262 2026: https://tc39.es/ecma262/2026/
  - 6.1 language types, 6.2.6 property descriptors, 7.1-7.4 abstract
    operations, 9.3 realms, 9.4 execution contexts (incumbent support),
    9.5 jobs and host hooks (HostEnqueuePromiseJob, HostMakeJobCallback,
    HostCallJobCallback, HostEnqueueFinalizationRegistryCleanupJob),
    9.6 InitializeHostDefinedRealm, 9.7 agents, 9.10 ClearKeptObjects,
    10 ordinary and exotic objects, 16.1 scripts, 16.2 modules
    (LoadRequestedModules, Link, Evaluate, HostLoadImportedModule,
    FinishLoadingImportedModule, HostGetImportMetaProperties,
    HostFinalizeImportMeta, HostGetSupportedImportAttributes),
    19.2.1.2 HostEnsureCanCompileStrings, 20.2.3.5
    HostHasSourceTextAvailable, 27.2.1.9 HostPromiseRejectionTracker,
    Annex B.
- WebIDL: https://webidl.spec.whatwg.org/ §3.7 (interface objects,
  [LegacyUnforgeable], [Global], named properties object), §3.9 (legacy
  platform objects), §3.2 (brand checks, "this" steps).
- HTML: https://html.spec.whatwg.org/ §7.2.3 (WindowProxy, cross-origin
  objects), §8.1.4 (incumbent, backup stack), §8.1.6 (JS host hooks),
  §8.1.7 (event loop, microtask checkpoint), §4.12.1 [[IsHTMLDDA]]
  (document.all).
- ECMA-262 Annex B.3.6 [[IsHTMLDDA]].

## 3. Packages

| Package | Contents | Imports |
|---|---|---|
| `script/js/ast` (exists) | tree, tokens, Scope/Binding, WTF-8; Walk and line table to come (au/js-ast) | stdlib |
| `script/js/parser` (public) | lexer, parser, early errors, resolver | ast, text/regex, internal/jsident |
| `script/js/internal/bytecode` | opcodes, operand encoding, `Unit`/`Code`, constant pool, handler and line tables, verifier, disassembler | ast (positions only) |
| `script/js/internal/compiler` | ast to bytecode, realm-independent | ast, bytecode |
| `script/js/internal/bigint` | subquadratic parse/format, size-charged ops over math/big | stdlib |
| `script/js/internal/numconv` | Number::toString, toFixed, toPrecision, toExponential, StringToNumber | strconv |
| `script/js` (public) | Value, strings, keys, objects, shapes, realms, agent, frame stack and run loop (`vm_*.go`), built-ins (`builtin_*.go`), modules, jobs, limits, WebIDL support | all of the above, text/regex, unicode/norm |
| `script/js/internal/test262` | runner (`go test -test262=DIR`) | js, parser, encoding/yaml |
| `script/js/intl` (later) | `IntlProvider` on intl/* and unicode/* | js |
| `internal/jsident` (new, module root) | ID_Start and ID_Continue for Unicode 18 as `rtable` tables | internal/rtable |

The VM and the built-ins live in `script/js`, not in their own packages.
They read and write shapes, slots, frames and string internals on every
instruction, and Go has no friend packages. The alternatives cost too
much. An internal core package behind type aliases would move every doc
comment users read into an internal package. Wrapper types would cost an
allocation or an indirection per crossing, and DOM bindings cross
constantly. The parser, compiler and bytecode are separate because they
are realm-independent. They never import `script/js`, so compiled code can
be cached and shared across agents. The built-ins are split by file per
stage-4 worker (`builtin_array.go`, `builtin_promise.go`, ...), so the
workers do not collide.

The test262 runner uses only exported API (plus `parser`). It doubles as
the acceptance test of the embedding API: `$262.createRealm`,
`evalScript`, `detachArrayBuffer`, `gc` and `IsHTMLDDA` all go through
NewRealm, Realm.Eval, DetachArrayBuffer and ClassSpec.IsHTMLDDA.

## 4. Data model

### 4.1 Values

`Value` is `struct{ p unsafe.Pointer; u uint64 }`, 16 bytes:
- undefined: p == nil (so the zero Value is undefined);
- null, booleans: p points at a package sentinel and u holds the bit;
- numbers: p points at the number sentinel and u holds the float64 bits.
  Numbers never allocate. NaN is canonicalised;
- BigInt, String, Symbol, Object: p is the heap pointer and u is a type
  tag.

1. Lexer and parser for the full ES2026 grammar (including classes with
   private names, async generators, destructuring, optional chaining,
   modules, import attributes, using and await using), early errors,
   resolver. Check against the
   test262 parse-phase negative tests and the positive tests' parse step.
2. Compiler and interpreter for the language core.
3. Object model and core built-ins: Object, Function, Array, String,
   Number, Boolean, Symbol, Error types, Math, JSON.
4. Iterators, generators, Promise and the job queue, async functions.
5. RegExp (on `text/regex`), Date, Map/Set/WeakMap/WeakSet, WeakRef,
   FinalizationRegistry, Proxy, Reflect, ArrayBuffer, TypedArrays,
   DataView, Atomics, BigInt.
6. Modules (static and dynamic import, top-level await).
7. Embedding API, then Intl glue to `intl/`.
unsafe is only used for the pointer and tag pair. Every p is a real Go
pointer, so the GC sees it, and there is no uintptr arithmetic. The
pointer is cast to the type the tag names. One place does that cast, in
`value.go`, and it is fuzzed together with the property operations. The
earlier design used 24 bytes (kind, float64, pointer). 16 bytes halves
operand stack and slot traffic.

### 4.2 Strings

- Representations: Latin-1/ASCII byte string (index = byte), UTF-16
  `[]uint16`, and a rope node (left, right, length). The binding
  correction says "WTF-8 and UTF-16 ropes": a rope's leaves may be either
  kind, and flattening picks UTF-16 if any leaf needs it.
- Flattening is iterative, with an explicit stack and no recursion, so
  `s = x + s` prepend loops that build right spines millions deep are
  safe. Concatenation charges steps per new node, and flattening charges
  steps and memory per unit copied.
- A UTF-16 string caches its property-key form (WTF-8 string or array
  index) on first use as a key, so a repeated `o[s]` does not re-encode.
- MaxStringLength (2^30 - 1 units) bounds strings script builds. Going
  past it is a RangeError, checked before allocation.
- The AST and PropertyKey use WTF-8 Go strings (canonical, as the ast
  package defines). The host API takes WTF-8 (`String`) or UTF-16
  (`StringUTF16`).

### 4.3 Property keys

`PropertyKey{name string; sym *Symbol; index uint32; kind uint8}` is
comparable. Canonical array indices (0 to 2^32 - 2) are held as
`index+1`, so `Key("7") == IndexKey(7)`. Arrays, typed arrays, arguments
objects and WebIDL indexed objects switch on the kind and never parse
digits. The zero key is invalid and every method rejects it
(ErrInvalidKey).

### 4.4 Objects

- Hidden classes (shapes) with slot arrays. Shapes are per agent, rooted
  per realm and prototype, and transitions are cached. Dictionary mode
  takes over after 64 transitions or any delete in a large object.
- Arrays have dense element storage beside the shape. Holes and
  non-default attributes drop to sparse storage.
- Exotic objects plug in through an internal handler table (a struct of
  function pointers, not an interface, so the common nil case is one
  compare). Array, String, arguments (mapped), bound function, Proxy,
  TypedArray, module namespace, WebIDL legacy platform objects,
  WindowProxy, cross-origin objects and [[IsHTMLDDA]] all use it.
- Internal slots ([[DateValue]], [[MapData]], host data, ...) live in one
  typed `internal` field per object kind, not in a map.
- Every object knows its agent through its shape, at no per-object cost.
  This is how the API checks ErrWrongAgent.

### 4.5 Code and functions

- Compile is realm-independent (binding correction). `bytecode.Unit` holds
  a tree of `Code`, one per function. A `Code` holds:
  - instructions;
  - constants that are only primitives (numbers, WTF-8 strings, BigInt
    digits and radix, regexp source and flags, template-site ids);
  - handler and line tables;
  - register counts and flags.

  Nothing in a Unit points at a realm or agent. `Script` and
  `ModuleSource` wrap a Unit and are immutable and shareable across
  goroutines.
- Per realm and per Unit, a `unitState` holds:
  - inline caches (shape-keyed, so per agent);
  - template objects ([[TemplateMap]] is per realm);
  - compiled `*regex.Regexp` values;
  - global-binding caches.

  Closures point at their `(Code, unitState)` pair, so a call needs no map
  lookup.
- `ast.Binding.Index` goes away (binding correction; the change is on
  au/js-ast). The compiler keeps binding-to-slot tables of its own, so one
  resolved tree can be compiled in parallel.
- Registers hold uncaptured locals. Captured bindings live in heap
  environment records. Dynamic scopes (with, sloppy direct eval) use
  by-name lookup.

### 4.6 Call stack (binding correction)

- One run loop per entry, over an explicit frame stack: a growable slice
  of frames plus one shared operand and register stack. JS-to-JS calls,
  returns, throws, generator resumption and await never use the Go
  stack.
- Native functions are `func(*Call) (Value, error)`. A native that calls
  back into JS (Realm.Call, getters, Proxy traps, valueOf, sort
  comparators, iterator protocols) re-enters: a nested run loop on the Go
  stack. Each re-entry is charged to the same depth counter as JS frames
  (Limits.CallDepth). Past the limit the throw is a catchable RangeError.
- Go recursion that input controls, without going through JS, is charged
  to the same counter: Proxy target chains (proxy of proxy of ...),
  JSON.stringify nesting, Array.prototype.flat, structured nesting in
  `join` and `toString`, and the internal methods of WindowProxy
  forwarding. Bound function chains are walked by a loop instead.
- Go stack budget: one re-entry level is measured and must stay under
  8 KiB (a test checks it with `runtime.Stack` sizes). At MaxCallDepth
  (100,000), the worst case is under 800 MiB, still below Go's 1 GB
  default maximum. At the default 10,000 it is under 80 MiB. A Go stack
  overflow is fatal and cannot be recovered, so this budget is a review
  gate, not a hope.
- Throws are values, not panics. The run loop unwinds through handler
  tables. A native's `*Exception` enters the same path.
- Generators and async functions are saved frames: a frame slice segment
  plus pc and registers, with no goroutine and no Go stack. `yield` and
  `await` pop the segment and resume pushes it back.
- Engine bugs that panic are recovered once, at the outermost entry. The
  agent is then dead (`*InternalError`), because its state cannot be
  trusted. No panic/recover is used for control flow.

### 4.7 Errors across the Go boundary

| Go sees | Meaning | Script sees |
|---|---|---|
| `*Exception` | a JS throw | catchable |
| `ErrStepLimit`, `ErrInterrupted` | entry terminated, agent usable | nothing: no catch or finally runs |
| `ErrOutOfMemory` | agent dead; later entries return it | nothing |
| `*HostError` | a native returned a foreign error; entry terminated, agent usable | nothing; host error text never leaks |
| `*InternalError` | panic in engine or native; agent dead | nothing |
| `*parser.SyntaxError`, `*parser.LimitError` | from CompileScript and CompileModule | as SyntaxError or RangeError via Realm.Eval |

Termination is sticky inside an entry. A native that swallows
ErrInterrupted cannot run more JS: the next call fails again, and the
engine returns the termination when the native returns, whatever the
native returned. When an entry is terminated, generators whose frames
were on the stack are marked completed, and async functions on the stack
leave their promises pending forever. Both are outside the spec, the same
as V8.

## 5. Jobs and the event loop

Aligned with the event-loop sketch (`be/sketch-eventloop`,
`web/eventloop`) and with web/dom (`sketch/web-dom` 13b76de), which pairs
one `dom.Agent` with one `eventloop.Loop`. That loop's goroutine is also
the js.Agent's goroutine.

- Jobs are `*js.Job` values with `Realm()` and `Run() error`. The engine
  never runs a job on its own initiative. Each job goes to a host hook,
  or to the agent's own FIFO queue when that hook is nil:

  | Spec hook | `HostHooks` field | niton glue (web/eventloop) | nil default |
  |---|---|---|---|
  | HostEnqueuePromiseJob | `EnqueuePromiseJob(job)` | `loop.QueueMicrotask(func(){ prepare; job.Run(); clean up })` | own queue, `Agent.RunJobs` |
  | HostEnqueueFinalizationRegistryCleanupJob | `EnqueueCleanupJob(job)` | `loop.Post(SourceJSEngine, …)` | own queue |
  | HostEnqueueTimeoutJob (Atomics.waitAsync) | `EnqueueTimeoutJob(job, delay)` | `loop.PostAfter` | held until due; `Agent.NextTimeout`, `Poll` |

- With the hooks set, HTML's microtask queue is the loop's queue, so
  promise jobs, queueMicrotask and MutationObserver delivery share one
  FIFO. The engine has no microtask API of its own (the earlier draft's
  `EnqueueMicrotask` is dropped): queueMicrotask is a binding over
  `loop.QueueMicrotask`.
- The checkpoint is the loop's `MicrotaskCheckpoint`. It ends with
  `ScriptHost.NotifyRejectedPromises` (glue over the
  `PromiseRejectionTracker` records) and `ScriptHost.ClearKeptObjects`,
  which is `Agent.ClearKeptObjects`. `ScriptHost.Interrupt` is
  `Agent.Interrupt`, which is safe from any goroutine as the loop
  requires.
- HTML's per-job steps (realm settings, "scripting is enabled", "prepare
  to run script", "clean up after running script") go in the glue around
  `job.Run()`. The glue may drop a job for a document that is not fully
  active.
- `job.Run` refuses to run with JavaScript on the stack (ErrAgentBusy).
  The loop's checkpoint runs only on an empty stack, and the bindings
  call it when the stack empties ("clean up after running script"), so
  this holds by construction.
- Simple embedders and the test262 runner leave the hooks nil and call
  `Agent.RunJobs()` then `ClearKeptObjects()`. Realm.Eval never drains
  jobs.
- Budgets: each `job.Run` is an outermost entry with its own step
  budget. The loop's `MaxMicrotasks` bounds the count, and Go microtasks
  that re-queue themselves are the loop's concern.
- `HostHooks.MakeJobCallback` and `CallJobCallback` carry the incumbent
  settings object (binding correction). The engine exposes what HTML's
  incumbent algorithm needs: `Agent.TopmostScriptContext()` with the
  per-context skip-when-determining-incumbent counter
  (`AddSkipIncumbent`). HTML keeps the backup incumbent stack itself.
  Also exposed: `ActiveScriptOrModule()` and `CurrentRealm()`.
- Work from other goroutines: `runtime.AddCleanup` callbacks
  (FinalizationRegistry cells, dead WeakMaps, memory credits). The
  callbacks do one of two things:
  - an atomic subtract, for memory credits;
  - a push onto a mutex-guarded inbox, then a call to
    `AgentOptions.Wake`.

  The host then calls `Agent.Poll()` on the agent goroutine (niton: a task
  posted by Wake on the JS engine source), which queues the cleanups
  through `EnqueueCleanupJob`. No AddCleanup callback ever touches agent
  state.
- Promises from Go: `Realm.NewPromise` gives a `PromiseResolvers` with
  Resolve and Reject. `PromiseResolve` and `Then` are WebIDL's "a promise
  resolved with" and "react to a promise". `MarkPromiseHandled` and
  `PromiseStateOf` are also provided. All of them run on the agent
  goroutine, so a fetch that completes elsewhere queues a host task first.

## 6. Modules

- `CompileModule` gives a shareable ModuleSource, and `ModuleSource.Requests`
  lets the host prefetch before linking. `Realm.NewModule` makes the
  per-realm Source Text Module Record.
- Loading follows ES2026's LoadRequestedModules. The engine calls
  `HostHooks.LoadImportedModule(req)` at most once per (referrer,
  specifier, attributes) and caches the result in [[LoadedModules]]. The
  host answers with `req.Finish(m, err)` exactly once, now or later on the
  agent goroutine. A non-Exception error becomes a TypeError without its
  text. A second Finish is an error.
- `Link`, then `Evaluate` (a promise; top-level await; cycles and async
  graphs per spec). Script errors reject the promise. Go errors are only
  termination and ErrNotReady.
- Synthetic modules (`NewSyntheticModule`) cover host modules (CSS
  modules later). `NewJSONModule` covers `with { type: "json" }`.
  Supported attributes default to `["type"]`.
- import.meta uses the two host hooks. Dynamic import() from a script
  uses the Script Record's HostDefined (EvalScript's argument) as the
  referrer.
- Module namespace objects are exotic objects per spec. Their
  [[OwnPropertyKeys]] is cached per module once linked.

## 7. Limits for untrusted input

### 7.1 Steps and Interrupt

- One step is charged at each function entry and backward jump. The check
  in the hot path is a decrement and a sign test.
- Natives charge in proportion to their work (`Call.Charge`, at least
  every 4,096 units): join, repeat, pad, sort (per comparison), indexOf on
  long strings, JSON, typed array copies, BigInt (7.3), rope flattening.
  RegExp runs with a budget (7.5). eval and Function charge the source
  length.
- `Limits.Steps` is a budget per outermost entry. Each `Job.Run` (from
  RunJobs or the host's queue) is its own entry. 0 means DefaultSteps (2^32) and NoLimit (-1)
  disables the budget. Running out terminates the entry (ErrStepLimit).
- `Agent.Interrupt()` is the wall-clock limit (binding correction). The
  host or `InterruptAfter` arms a timer. It is an atomic flag, polled
  wherever steps are charged. It is sticky until `ClearInterrupt`, so a
  watchdog that fires between two entries still stops the next one.
  Interrupt and Interrupted are the only methods that may be called from
  any goroutine.
- Latency target: under 1 ms from Interrupt to the entry's return on a
  busy core, for any input. Every native charge site honours it. The
  test262 runner's watchdog asserts it.

### 7.2 Memory (binding correction)

Go has no per-heap limit. Accounting has two parts:
- Tracked, exact: every input-sized allocation is charged before it is
  made and credited through `runtime.AddCleanup` on its owner (an atomic
  subtract, safe off-goroutine). That covers ArrayBuffer stores, string
  data and flattening over 4 KiB, array and dictionary backing stores,
  Map and Set tables, BigInt magnitudes, and eval'd bytecode. A request
  the spec lets fail (`new ArrayBuffer(n)`, a string past MaxStringLength)
  throws RangeError before allocating if it would pass the limit.
- Estimated, for the many small objects: the agent counts estimated bytes
  allocated since the last GC cycle. At safe points (every 64 KiB of
  counted allocation) it reads `runtime/metrics`
  `/gc/heap/live:bytes` and `/gc/cycles/total:gc-cycles`. After each
  completed cycle the agent's small-object estimate is the process live
  heap, minus all agents' tracked bytes, times this agent's share of
  small allocations in that cycle (a process-wide atomic sum).
  - In a dedicated renderer process (niton's plan) the estimate is close
    to exact.
  - With several agents in one process (tests, workers) it is a
    proportional attribution, documented as approximate.

Usage = tracked + estimate. Going past `Limits.HeapBytes` terminates the
agent for good (ErrOutOfMemory). It is not a catchable RangeError, so a
page cannot catch it and keep allocating. `debug.SetMemoryLimit` stays the
host's process-wide backstop, and the engine never sets it.

### 7.3 BigInt (binding correction)

- Size cap MaxBigIntBits = 2^30. The result size is checked before
  computing: `**`, `<<`, multiplication and `BigInt.asUintN` compute an
  upper bound first and throw RangeError without allocating.
- Steps in proportion to size: add, sub and bitwise ops cost words;
  multiply costs words(a) × words(b) / 32 (math/big uses Karatsuba, so
  this over-charges, which is safe); division costs the same; toString
  costs words².
- Literal parsing is subquadratic. `internal/bigint` parses decimal by
  divide and conquer: split the digits, parse the halves, combine with a
  cached 10^k. That is O(M(n) log n). Radix 2, 8 and 16 go through
  `SetBytes`. `math/big.SetString` is never used on untrusted decimal
  input, because Go 1.24's is quadratic (1M digits take 2.5 s). The AST
  must keep the raw digits and radix (au/js-ast item 1), and the parser
  caps literal length at what MaxBigIntBits allows.

### 7.4 Tree depth (binding correction)

The two options are combined, so neither alone has to carry everything:
- The parser's `MaxDepth` (default 1,000) counts recursion on every
  recursive production. That includes brackets, unary chains, the
  right-associative `=`, `**` and `?:`, statements, functions, classes and
  templates. Past it the parser returns a LimitError, which script sees
  as RangeError.
- Left-associative chains (`a+a+…`, `a.b.c…`, `f()()…`, `a,b,…`, `??`,
  `||`, optional chains, tagged-template chains) are loops in the parser
  and are not counted, because minified code has chains thousands long.
  Every later pass walks them iteratively:
  - `ast.Walk` uses an explicit stack;
  - the resolver uses Walk;
  - the compiler collects a Binary, Logical, Member or Call spine into a
    slice and emits code from it;
  - `Function.prototype.toString` slices the source and never prints the
    tree.
- Acceptance test: a 10 MB `a+a+…`, `a.b.b…` and `f()()…` each parse,
  resolve, compile and run on a goroutine with a 64 KiB starting stack
  and `debug.SetMaxStack(16 MiB)`, in a subprocess.
- Rope flattening is iterative (4.2).

### 7.5 Other bounds

- Parser input is linear time for every token class (10 MB tests).
  Duplicate checks use maps. MaxSourceBytes defaults to 64 MiB for the
  parser. The tree can cost up to 40 bytes per source byte, so eval
  charges memory for it.
- RegExp: text/regex has BacktrackLimit and SearchLimit but no interrupt.
  Add-only proposal: `(*Regexp).ExecUTF16Budget(input, lastIndex, budget)
  (m, used, err)`, so the engine charges the work used as steps and
  re-checks Interrupt between budget slices. Until that lands, RegExp
  execs run with `SearchLimit` set from the remaining steps.
- Array length, string length and BigInt size are spec-visible
  RangeErrors. Memory termination is separate.

## 8. Weak collections, WeakRef, FinalizationRegistry

- WeakRef uses `weak.Pointer`. ClearKeptObjects drops the kept list.
- FinalizationRegistry uses `runtime.AddCleanup` on each target. The
  callback pushes onto the agent's inbox (section 5) and calls Wake.
  Cleanup callbacks run as jobs or host tasks, never on the runtime's
  goroutine.
- WeakMap and WeakSet use ephemerons through an inverted table (binding
  correction). Each key (an object or a non-registered symbol) carries a
  small map `token → value`. Each WeakMap has a token, and the token is
  not the WeakMap itself: keys pointing at their maps would keep the maps
  alive. The WeakMap keeps `weak.Pointer`s to its keys only for clear-up.
  When the WeakMap dies, its AddCleanup posts its token to the inbox, and
  Poll removes that token's entries from keys that are still alive. A
  value is then reachable only while both key and map are, which is the
  ephemeron rule, with no weak-keyed Go map and no leak when a value
  refers to its key.
- Symbols can be weak keys (ES2023), so well-known symbols are per agent
  and not process globals. A shared global symbol would carry entries
  from several agents and race.
- `$262.gc` calls `runtime.GC` twice and then Poll. Tests with the
  `host-gc-required` tag run.

## 9. Concurrency and ownership

- One agent, one goroutine at a time. An agent may move between
  goroutines with a happens-before edge (a worker pool). Objects, Values
  of heap kinds, Realms, Classes, Modules, ModuleRequests and Calls
  belong to their agent's goroutine.
- Safe from any goroutine: `Agent.Interrupt`, `Agent.Interrupted`,
  `CompileScript`, `CompileModule`, `*Script`, `*ModuleSource`,
  `NewInterface` and `*Interface`, plus Values of kind undefined, null,
  boolean, number and BigInt. A `*ClassSpec` is safe to share once it is
  no longer modified.
- Strings are not tied to an agent but carry lazy caches, so they are not
  safe for concurrent use. Create one per agent.
- Misuse detection is best effort. An outermost entry flips an atomic
  busy flag, and a concurrent outermost entry gets ErrAgentBusy. A
  concurrent call during a native call cannot be told apart from
  re-entry. The race detector in CI catches those.
- Every API that takes an Object, Class or Module of another agent
  returns ErrWrongAgent. The check costs one compare (4.4).
- `AgentOptions.Wake` and AddCleanup callbacks are the only engine code
  that runs off the agent goroutine.

## 10. Embedding

### 10.1 Sketch of use

```go
agent, _ := js.NewAgent(js.AgentOptions{
	Limits: js.Limits{HeapBytes: 512 << 20},
	Host:   hooks, // HTML's host hooks
	Wake:   loop.Wake,
})
wp := agent.NewWindowProxy()
realm, _ := agent.NewRealm(js.RealmOptions{
	HostDefined: settings,
	CreateGlobal: func(r *js.Realm) (*js.Object, *js.Object, error) {
		cls, _ := r.DefineClass(&bindings.WindowSpec) // after its parents
		win, _ := r.NewPlatformObject(cls, nil, window)
		return win, wp, agent.SetWindowProxyTarget(wp, win)
	},
})
script, err := js.CompileScript(src, js.CompileOptions{Name: url}) // any goroutine, cacheable
stop := agent.InterruptAfter(10 * time.Second) // slow-script watchdog
v, err := realm.EvalScript(script, scriptRecord)
stop()
// No RunJobs: hooks.EnqueuePromiseJob queued the jobs on loop.QueueMicrotask,
// and the loop's checkpoint runs them and calls agent.ClearKeptObjects.
```

The package comment of script/js has the non-browser quick start
(NewAgent, NewRealm, NewFunction, Eval, *Exception), and
`example_test.go` has it as compile-checked Examples.

### 10.2 Wrapper slot (agreed with sketch/web-dom; final)

- web/dom types embed an unexported slot type that provides
  `ScriptWrapper() any` and `SetScriptWrapper(w any)`. They are promoted
  onto Node (every kind, Attr included), Event, NodeList, HTMLCollection,
  TokenList (DOMTokenList), NamedNodeMap, MutationObserver,
  MutationRecord, AbortSignal, and Range later. web/dom does not import
  script/js. All of them satisfy `js.Wrappable`.
- `Realm.Wrap(cls, w)` returns the existing wrapper, or creates one in
  cls's realm and sets the slot. SetScriptWrapper panics on nil and on a
  different second value, and is a no-op for the same value. Wrap reads
  the slot first, so the engine never trips that panic. A slot holding a
  non-*Object or an object of another agent fails closed (error, never
  overwritten).
- Identity survives everything: adoption, moves between documents or
  realms, and removal never touch the slot, so `document.adoptNode(n) ===
  n` holds. The prototype stays the one from creation, as in browsers.
  Layout's own slot (RenderData) is separate and is cleared on
  disconnect. The script slot never is.
- Lifetime: the node holds its wrapper strongly and the wrapper's host
  data holds the node. Go's GC collects the cycle, and expandos live as
  long as the node does. There is no realm-side map.
- An `any` slot rather than `*js.Object`, so web/dom (used by layout and
  static rendering without JS) does not import the engine. The engine
  type-checks the slot on every read, which costs one type assertion.

### 10.3 WebIDL hooks (binding corrections)

| Need | API |
|---|---|
| interface identity, brand checks along the chain | `NewInterface(name, parent)`, O(1) `Inherits`; `HostData[T](v, iface)`; `This[T](c, iface)` (undefined→global, WindowProxy→Window, TypeError) |
| per-realm interface and prototype objects | `ClassSpec` (plain, shareable data); `Realm.DefineClass`, `ClassOf`, `Class.Constructor/Prototype` |
| constructors and subclassing (custom elements) | `ClassSpec.Construct`, `Realm.NewPlatformObject(cls, newTarget, data)` |
| indexed and named properties | `ExoticHooks` (Length/Item/SetItem, Names/Named/SetNamed/DeleteNamed, OverrideBuiltins, UnenumerableNames). The engine implements WebIDL §3.9's internal methods |
| [LegacyUnforgeable] | `UnforgeableMethods/Attributes`, built into the instance shape |
| [Global], named properties object | `ClassSpec.Global`, `NamedProperties` |
| WindowProxy as global this | `Agent.NewWindowProxy`, `SetWindowProxyTarget`, `RealmOptions.CreateGlobal` returning `thisValue` |
| cross-origin Window and Location | `ClassSpec.CrossOrigin` (properties plus SameOrigin hook); the engine implements HTML 7.2.3's CrossOrigin* operations |
| [[IsHTMLDDA]], legacycaller | `ClassSpec.IsHTMLDDA`, `LegacyCaller` |
| Promise create and resolve from Go | `NewPromise`, `PromiseResolvers.Resolve/Reject`, `PromiseResolve`, `Then`, `MarkPromiseHandled` |
| throwing host values (DOMException) | a native returns `js.Throw(domExceptionWrapper)` |
| incumbent realm | `MakeJobCallback`/`CallJobCallback`, `TopmostScriptContext`, `AddSkipIncumbent` |
| CSP | `HostHooks.EnsureCanCompileStrings` |
| lazy exposure, cheap realms | `Realm.DefineLazyProperty` |
| BufferSource | `BufferSourceOf`, `NewArrayBuffer`, `DetachArrayBuffer` |

### 10.4 Code generation (later)

ClassSpec is data and NativeFunc is a plain function, so the generator
emits:
- one `*Interface` variable and one `ClassSpec` variable per interface;
- one NativeFunc per member. Each one calls `This[T]`, converts the
  arguments per WebIDL type (ConvertToInt with [EnforceRange] and [Clamp],
  DOMString through `Realm.ToString`, dictionaries, sequences, unions,
  callbacks as JobCallback), calls the web/dom Go method and converts the
  result back (`Realm.Wrap` for platform objects).

The conversions go in a small support package next to the generated code,
not in the engine. Proposed home: `web/idl` (a WebIDL parser) and
`web/bindings` (generator and generated code) in radlib-go, as PLAN's
"binding glue". iterable<>, maplike<> and setlike<> are generated over
`Intrinsic(IntrinsicIteratorPrototype)`. Hand-written bindings use the
same API, so the generator can replace them file by file.

### 10.5 Intl hook

`RealmOptions.Intl` takes an `IntlProvider` with
`InstallIntl(r *Realm) error`. The provider defines `Intl` and replaces
the locale-sensitive methods through `Realm.Intrinsic`, using only public
API, so a later `script/js/intl` can sit on intl/collate, intl/number,
intl/datetime, intl/plural, intl/locale and unicode/segment without
touching the core. With nil, the ES2026 fallbacks apply:
localeCompare is code-unit order after NFC via unicode/norm,
toLocaleString is toString, and toLocaleUpperCase is toUpperCase.

## 11. How it plugs into radlib

- `script/js/ast`: the parser's output, used as is plus au/js-ast's
  pending changes: BigIntLit raw digits and radix, `Walk`, line table,
  `Binding.Index` removed, import attributes as a slice, PrivateName
  links, TLA flag, Directive quotes.
- `text/regex`: `CompileUTF16(pattern []uint16, flags string)` for
  literals (early errors) and RegExp. `ExecUTF16(input, lastIndex)` for
  RegExpBuiltinExec, with `Match.Groups`, `Named` and `GroupNames` for
  groups, indices (d) and duplicate names. `ParseFlags` and `Flags` cover
  flag validation. `BacktrackLimit`/`SearchLimit` cover budgets until the
  add-only `ExecUTF16Budget` lands. `*regex.SyntaxError` becomes a
  SyntaxError. A Regexp's exported limit fields are mutable and
  concurrency is not documented, so compiled regexps are cached per
  realm (4.5), never shared.
- `unicode/norm`: `String.prototype.normalize` (NFC, NFD, NFKC, NFKD).
- Identifier tables: text/regex's Unicode 18 ID_Start and ID_Continue are
  unexported, and Go's unicode package (Unicode 15) misses 9,768 of the
  test262 identifier code points. Add-only proposal: a new
  `internal/jsident` at the module root, generated with `internal/rtable`
  from the same UCD 18 data text/regex's gen.go uses. text/regex may
  switch to it later, which is not part of this sketch.
- `encoding/yaml`: test262 frontmatter in the runner.
- `intl/*`, `unicode/segment`: only through the later IntlProvider.
- `web/dom` (sketch/web-dom): the slot methods above.

No existing package changes in this sketch. The only proposals are add-only:
`regex.ExecUTF16Budget`, `internal/jsident`, and the au/js-ast changes
already listed.

## 12. Realm cost

test262 creates a fresh realm about 90,000 times per full run (binding
correction: measure it). Targets, measured from branch 2 with a
benchmark:
- `NewRealm` under 100 µs and 100 KiB allocated;
- intrinsics created lazily, by constructor group (Array and its
  prototype and iterators together) through the same mechanism as
  `DefineLazyProperty`. Only Object, Function, Error and the global
  object are eager.

Shapes for built-in prototypes are built once per agent, not per realm.
For niton, a Window with about 700 interfaces must stay cheap, so the
bindings define interface objects lazily too.

## 13. Conformance and tests

### 13.1 test262 runner (`script/js/internal/test262`)

- Checkout: a sparse clone of tc39/test262 (`test`, `harness`), never
  committed, passed as `-test262=DIR`. Results are pinned to a test262
  commit recorded with the expected-failures file.
- Frontmatter through encoding/yaml: includes, flags, negative {phase,
  type}, features.
- Includes (binding correction): `assert.js` and `sta.js` always,
  `doneprintHandle.js` for `async` tests, then the test's own. `raw`
  tests get no includes and no strict prefix.
- Runs:
  - script tests run sloppy, then strict with a `"use strict";` prefix,
    unless `onlyStrict` or `noStrict` says otherwise;
  - module tests run once (always strict);
  - `negative.phase: parse` parses only and expects SyntaxError;
  - `resolution` links only;
  - `async` waits for `Test262:AsyncTestComplete` with RunJobs;
  - `_FIXTURE` imports resolve relative to the test.
- A new Agent per test, with a step budget plus an Interrupt watchdog
  (wall clock, 10 s default). A watchdog firing is reported, and it also
  checks the 1 ms interrupt-latency target.
- Fresh-realm creation time is measured and reported in every run (13.2).
- Features: a checked-in table classifies every features.txt tag as
  ES2026-in or excluded. The excluded list is the stage-3 list, Temporal,
  every `Intl*` tag, `tail-call-optimization`, and any tag in the
  "Standard" section that is newer than the ES2026 edition (to confirm
  against the edition: iterator-chunking, joint-iteration,
  iterator-includes, canonical-tz). `intl402/` is skipped. An unknown tag
  fails the run, so a new test262 checkout cannot pass silently.
- `$262`: createRealm, evalScript, detachArrayBuffer, gc, global and
  IsHTMLDDA now. `agent` is skipped (CanBlockIsTrue tests) until stage 7.
- Output: pass rate per directory against a checked-in expected-failures
  list. A new failure fails, and an unexpected pass must be removed from
  the list. Parallel over GOMAXPROCS (low on the shared machine).

### 13.2 Other tests

- `FuzzParse`, `FuzzEval` (with small limits; must never panic, hang or
  pass a limit) and `FuzzPropertyOps` (random define, get, delete and
  preventExtensions against a simple reference model of the ordinary
  object algorithms).
- Linear-time tests for each parser and runtime hazard in section 7,
  each with a time bound relative to a 1 MB baseline.
- Differential runs against `node` (V8) and `bun` (JSC) in the sandbox,
  for Number formatting, Date parsing, sort stability, RegExp and the
  property order of built-ins.
- Embedding API tests: wrapper identity across adoption (with a fake
  Wrappable), brand checks across realms, exotic hooks against WebIDL's
  own examples, WindowProxy retargeting, promise from Go, termination
  stickiness, ErrWrongAgent, and the per-level Go stack budget.
- Vet linux/amd64, linux/386, darwin/arm64, windows/amd64. Race-test the
  API packages.
- Performance (stage 6): Octane's richards, deltablue, navier-stokes and
  raytrace (BSD), plus a DOM-binding microbenchmark. The yardstick is
  `node --jitless` (V8 Ignition). See open question 5.

### 13.3 Targets

| Stage | test262 target (ES2026 tags only) |
|---|---|
| 1 parser | every positive test parses (language/ 19,556 script + 577 module at d138987, plus built-ins/); 99%+ of 4,477 parse-phase negatives rejected; resolution negatives (34) at stage 5 |
| 2+3 core | language/ 90%+ excluding module-code; built-ins/Object, Function, Symbol, Error, NativeErrors 90%+ |
| 4a | Array, String, Number, Boolean, Math, JSON, global functions 95%+ |
| 4b | Promise, Iterator, GeneratorPrototype, AsyncGeneratorPrototype, AsyncFunction, DisposableStack, AsyncDisposableStack, statements/using 95%+ |
| 4c | Map, Set, WeakMap, WeakSet, WeakRef, FinalizationRegistry, ArrayBuffer, SharedArrayBuffer (single agent), TypedArray*, DataView, Atomics (non-blocking) 90%+ |
| 4d | RegExp, Date, Proxy, Reflect 95%+; annexB 90%+ |
| 5 | language/module-code, import, export, expressions/dynamic-import 95%+ |
| 6 | everything above held; overall ES2026 pass rate reported per directory |

## 14. Stage plan

As PLAN.md's stages, updated for this design. Stages 1 and 3 start
together. Stage 2 needs the resolver and stage 3's object API.
- 1 Parser and AST hardening: lexer, parser, early errors, resolver;
  au/js-ast's AST changes; test262 runner in parse-only mode.
- 2 Bytecode, compiler, run loop: the frame stack, handler-table throws,
  generators and async as saved frames, classes, destructuring, eval,
  with, arguments.
- 3 Runtime base: Value, strings and ropes, keys, symbols, shapes,
  ordinary objects, descriptors, realms with lazy intrinsics, agent,
  limits and accounting, the job queue, errors.
- 4a-4d Built-ins in parallel (files under script/js).
- 5 Modules, the full embedding API (WebIDL support, WindowProxy,
  cross-origin, incumbent).
- 6 Hardening: conformance sweep, performance pass, full review.
- 7 (after the first release) multi-agent: workers, SharedArrayBuffer
  across agents, Atomics.wait, `$262.agent`; then Intl on intl/*.

## 15. First three implementation branches

1. **`feat/js-parser`**: lexer, parser, early errors, resolver,
   `internal/jsident`, test262 runner in parse-only mode. It needs
   au/js-ast's AST changes merged first.
   - Gate: every ES2026 positive test262 test parses and resolves.
   - Gate: 99%+ of parse-phase negatives are rejected, with the
     expected-failures list reviewed.
   - Gate: `FuzzParse` runs 30 minutes clean, with its corpus checked in.
   - Gate: the linear-time and deep-spine tests of 7.4 and 7.5 pass on a
     small Go stack.
   - Gate: resolver output agrees with eslint-scope (npm, in the
     sandbox) on reference→declaration for all positive tests, with
     listed and explained differences only.
   - Gate: the documentation gate (section 16); the parser Example runs
     with `// Output:`.
   - Gate: Fable review at high.
2. **`feat/js-runtime-base`** (starts with 1): Value, strings, ropes,
   keys, symbols, shapes, ordinary objects, descriptors, Realm, Agent,
   Limits, memory accounting, the job queue, errors, and the exported API
   of this sketch for those types.
   - Gate: `FuzzPropertyOps` agrees with the reference model.
   - Gate: the realm-cost targets (section 12) are met.
   - Gate: memory accounting tests pass: tracked buffers credited after
     GC, termination on passing the limit, RangeError for an oversized
     ArrayBuffer.
   - Gate: the iterative flattening test (10M-deep rope) passes.
   - Gate: race tests pass.
   - Gate: there is no API drift from this sketch without a recorded
     reason.
   - Gate: the documentation gate (section 16).
   - Gate: Fable review at high.
3. **`feat/js-vm`**: `internal/bytecode`, `internal/compiler`, the run
   loop with the frame stack, generators and async frames, try/finally,
   classes, eval, and the minimal built-ins the harness needs (Error
   types, Function.prototype.call/apply/bind, Array basics, String
   concatenation, Promise core). The goal is that test262 runs end to
   end.
   - Gate: language/ at 60%+ as a checkpoint toward stage 2's 90%.
   - Gate: deep JS recursion gives a RangeError, never a Go stack
     overflow.
   - Gate: native re-entry costs under 8 KiB of Go stack per level.
   - Gate: Interrupt latency is under 1 ms on the hazard set.
   - Gate: the bytecode verifier rejects malformed units.
   - Gate: bytecode is shared across two agents under -race.
   - Gate: the documentation gate; the three script/js Examples run with
     `// Output:`.
   - Gate: Fable review at high.

## 16. Documentation (PLAN.md "Documentation gate")

- **Package docs are in the sketch.** `script/js/doc.go` has the
  following, readable without opening any other package:
  - what the package is for, and when to use it and when not;
  - a quick start that makes an agent and a realm, exposes a Go
    function, runs a script and handles an `*Exception`;
  - sections on agents and realms, concurrency, errors and termination,
    jobs and the event loop, limits, wrapper identity, WebIDL bindings
    and conventions (WTF-8, UTF-16 units, nil means null, zero values).

  `script/js/parser` has the same parts.
- **Canonical pages.** The script/js package comment is the one place
  that defines these concepts. Other packages link to it instead of
  restating it:
  - agent and realm ("Agents and realms"): web/dom's `Agent` and
    web/eventloop's ScriptHost link there;
  - wrapper slot ("Wrapper identity" plus the full contract on
    `js.Wrappable`): web/dom's `ScriptWrapper` doc links there and keeps
    only its own side, the panic rules;
  - jobs and the checkpoint ("Jobs and the event loop").
- **Godoc.** Every exported identifier states its behaviour and errors.
  Each type states its zero value, ownership and lifetime (no Close;
  GC-owned; what keeps what alive) and concurrency (the agent rule, with
  the exceptions named). Units are given where a number has one: steps,
  bytes, frames, nesting levels, UTF-16 code units, 1-based lines and
  columns, byte offsets.
- **Examples.** `script/js/example_test.go` (Example: embed, Go function,
  exception; `Agent.InterruptAfter`; `Agent.RunJobs`) and
  `script/js/parser/example_test.go` (`ParseScript` errors) compile now.
  They carry "Planned output" comments. The branch that makes each one
  run turns it into `// Output:`, so they become tests. Later branches
  add Examples for ClassSpec/Wrap, modules with a loader, and promises
  from Go.
- **Gate in every branch (section 15).** New exported API arrives with
  its godoc complete. The package doc's Status and quick start are kept
  true. At least one Example per package runs with `// Output:` from
  branch 3 on. A reviewer rejects API that needs DESIGN.md or another
  package's source to be understood.

## 17. Risks

- Interpreter speed. Without a JIT, heavy sites will be slow. The
  bytecode with inline caches is the mitigation, along with registers for
  locals and a later tier. There is no target yet (open question 5).
- Memory attribution in a shared process is approximate (7.2). A wrong
  estimate kills an agent early or late. A process-per-site layout makes
  it close to exact.
- The Go stack per re-entry may grow as natives are written. The 8 KiB
  test runs in CI, and MaxCallDepth bounds the worst case.
- `unsafe` in Value (4.1) is a reviewed, fuzzed hot spot.
- Lazy intrinsics must stay unobservable: ordering of OwnKeys on the
  global, and identity of intrinsics across lazy groups. Covered by
  test262's built-ins property-order tests and a differential check of
  `Object.getOwnPropertyNames(globalThis)` against node.
- Steps are not time. A natively expensive operation that is not charged
  is a denial of service. Every native's review checks its Charge sites.
- ES2026 feature boundary in test262 tags (13.1). Misclassified tags skew
  the numbers, so the tag table is reviewed against the edition.
- Termination leaves generators completed and promises pending. A page
  that catches nothing is fine. Host code must not assume promises
  settle after a terminated entry.

## 18. Changes from the previous design

- **Stack.** "JS-to-JS calls recurse on the Go stack, with a depth limit
  that throws RangeError" (old line 70) is replaced by the explicit frame
  stack (4.6). Only native re-entry recurses in Go, and it is charged to
  the same counter.
- **Throws.** "Throws are Go panics carrying a `*Throw`. The run loop
  recovers…" (old lines 72-73) is replaced by error returns. Throws are
  values unwound through handler tables, and natives return `(Value,
  error)`. The only recover is at the outermost entry, for engine bugs.
  PLAN.md stage 2 ("handler tables and panic/recover") is updated to
  match.
- **Value** is 16 bytes, not 24 (4.1).
- **WeakMap** uses ephemerons through an inverted table, not weak.Pointer
  maps (8).
- **Compiler** moves to `internal/compiler`, realm-independent, and
  `Binding.Index` is deleted.
- **Scope**: ES2026 instead of ES2025, Intl out of the first release, and
  the DOM wrapper slot is decided.

## 19. Open questions

1. **CallDepth default and native re-entry weight.** One counter, as
   required. Recommendation: DefaultCallDepth 10,000, where each native
   re-entry counts as 1. Measure the per-level Go stack in branch 3. If
   it is over 8 KiB, charge re-entries more than 1 rather than add a
   second counter.
2. **Memory in shared processes.** Recommendation: ship the proportional
   attribution of 7.2 and document it as approximate. niton should run
   one agent per renderer process where it can. Revisit if workers share
   a process.
3. **Step budget per entry or per task.** Recommendation: per outermost
   entry (as sketched). The browser's slow-script policy is wall clock
   through Interrupt anyway. test262 uses both.
4. **HostError policy.** A native returning a foreign error terminates
   the entry instead of throwing. Recommendation: keep it (fail closed;
   no host text leaks to pages). Generated bindings always convert to
   DOMException or TypeError explicitly.
5. **Performance target.** PLAN has none. Recommendation: within 3x of
   `node --jitless` on the four Octane benchmarks at stage 6, and DOM
   attribute get under 50 ns through the bindings. Josh to confirm.
6. **Proper tail calls.** They are in the spec, and the frame stack
   makes them feasible. V8 and SpiderMonkey skip them, and they cost
   stack traces. Recommendation: out of the first release (skip the
   tag). Revisit after stage 6.
7. **Where WebIDL bindings live.** Recommendation: `web/idl` (parser) and
   `web/bindings` (generator plus generated code) in radlib-go. Needs
   Josh's package approval under the package policy.
8. **`internal/jsident` vs exporting from text/regex.** Recommendation: a
   new internal package (add-only, no public API growth). text/regex can
   switch to it later.
9. **`regex.ExecUTF16Budget`.** An add-only change to text/regex for
   interruptible, charged matching. Recommendation: accept it, landing
   with branch 3 or 4d.
10. **ES2026 tag boundary.** The test262 "Standard" section already holds
    post-ES2026 tags. Recommendation: a reviewed table pinned to the
    ES2026 edition (13.1). Confirm iterator-chunking, joint-iteration,
    iterator-includes and upsert against the edition before branch 1's
    numbers count.
11. **Assumptions about sketch/web-dom.** The slot is final as in 10.2.
    I assume web/dom also gives the binding layer a way to find a node's
    relevant realm (node document → Window realm), for Wrap's realm
    argument. Recommendation: a typed per-Document host slot in web/dom
    (like ScriptWrapper, holding the realm as `any`), not a map in the
    bindings.
12. **Cross-origin objects in Stage 1.** Recommendation: keep
    `ClassSpec.CrossOrigin` in the API now and implement it in stage 5,
    because even with site isolation a same-process cross-origin
    WindowProxy exists (about:blank, sandboxed frames).
13. **Event-loop glue (be/sketch-eventloop).** I assume the following:
    - `Loop.QueueMicrotask(func())` takes promise jobs through
      `HostHooks.EnqueuePromiseJob`;
    - `Post(SourceJSEngine, …)` takes cleanup jobs and the task that
      calls `Agent.Poll` after Wake;
    - `PostAfter` takes timeout jobs;
    - `ScriptHost.ClearKeptObjects` and `Interrupt` map to the agent
      methods of the same names.

    That answers the event-loop sketch's open question 1: the engine
    does not keep its own queue in a browser. Recommendation: the
    bindings glue package owns this wiring, and neither web/eventloop
    nor script/js imports the other.
14. **Canonical concept pages.** Recommendation: the script/js package
    comment is canonical for agent, realm, wrapper identity and jobs.
    web/dom and web/eventloop link to it. The HTML-level "agent"
    (`dom.Agent`) should say it pairs with exactly one `js.Agent` and
    link to the same section rather than define the term again.
