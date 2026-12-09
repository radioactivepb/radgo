# script/js: ECMAScript engine design

Status (2026-12-08): design and AST only. Paused at Josh's request while
the other radlib-go workstreams go first. Resume point is the "JavaScript
engine" section of the repository PLAN.md.

Rules: pure Go, no cgo, no dependencies outside the Go standard library
and radlib-go. The engine is for the niton browser, so it needs the full
language, the full built-ins and an embedding API for DOM objects.

## Packages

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

## Strings

- ECMAScript strings are UTF-16 and may contain lone surrogates.
- In the AST, names and literal values are Go strings in WTF-8 (UTF-8
  extended to lone surrogates), so they can be map keys and compared
  cheaply. `ast.EncodeWTF8` and `ast.DecodeWTF8` convert.
- At run time, a string value is either an ASCII Go string (index = byte)
  or a `[]uint16`, with a lazy rope for `+=` loops. Property keys are WTF-8
  Go strings or a `*Symbol`, held in a comparable struct so they can key
  maps and shapes.
- `text/regex` already takes UTF-16 input and implements ECMAScript
  RegExp (checked against V8 and JSC). The parser calls it to validate
  regex literals as early errors, and `RegExp` built-ins call it to match.

## Values and objects

- `Value` is a small struct: a kind byte, a float64 and an
  `unsafe.Pointer` to the heap payload (`*String`, `*Object`, `*Symbol`,
  `*big.Int`). Numbers never allocate. unsafe is pure Go, so this keeps
  the no-cgo rule.
- Numbers are float64 throughout. The interpreter may add int fast paths.
- BigInt uses `math/big`.
- Objects use hidden classes (shapes) with slot arrays, so a later JIT or
  inline caches can key on shape. Exotic objects (Array, String, Proxy,
  arguments, TypedArray, module namespace, bound functions) plug in
  through an internal handler on `Object`. Built-in internal slots
  (`[[DateValue]]`, Map data, and so on) go in a typed `internal` field.
- Go's GC owns memory. WeakRef and FinalizationRegistry hold their
  targets through `weak.Pointer` and `runtime.AddCleanup` (Go 1.24), and
  cleanup jobs are queued back onto the agent's job queue so callbacks run
  on the JS thread, never on a Go finaliser goroutine. `$262.gc` calls
  `runtime.GC`.

## Compiler and interpreter

- The resolver marks each binding as captured or not. Uncaptured locals
  live in frame registers; captured ones live in heap environment records.
  A `with` statement or a sloppy direct eval makes the affected scopes
  dynamic, and references through them compile to by-name lookups.
- Bytecode is a stack machine with per-instruction inline cache slots for
  property access. This is the interface a later optimising tier would
  consume; no JIT now.
- Each frame owns its operand stack and pc, so generators and async
  functions suspend by returning from the run loop and resume by
  re-entering it with the saved frame.
- JS-to-JS calls recurse on the Go stack, with a depth limit that throws
  RangeError. Native functions can call back into JS directly.
- Throws are Go panics carrying a `*Throw`. The run loop recovers, looks
  up the frame's handler table and resumes at the handler, or re-panics.
  Embedders see errors as Go `error` values at the API boundary.

## Agents, jobs and embedding

- An `Agent` owns a job queue (promise reactions, finalisation cleanup).
  The embedder drains it from its own event loop, so the browser decides
  when microtasks run (HTML's microtask checkpoint).
- Host hooks: module loading (`HostLoadImportedModule`), promise
  rejection tracking, `import.meta` population, and the call/construct
  hooks for host objects.
- Embedding API: create realms, evaluate scripts and modules, define
  native functions and classes whose instances carry host data (DOM
  nodes), and wrap or unwrap Go values.

## Testing

- test262 (cloned shallow from github.com/tc39/test262; the cloud sandbox
  can reach it) is the measure. Report pass rates per area:
  language/*, built-ins/*, annexB, intl402. intl402 uses the radlib-go
  `intl/` packages.
- `node` (V8) and `bun` (JSC) exist in the cloud sandbox for differential
  checks.
- Fuzz the parser with Go's native fuzzing (`FuzzParse`): it must never
  panic or hang on any input.
- Vet for linux/amd64, 386 and darwin before each push.

## Build order (staged for parallel workers in PLAN.md)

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
