# script/js/ast: design review (2026-12-08, revised 9:30 PM CST)

Input to the engine API sketch (branch au/js-ast). Question: can a
conforming, hostile-input-safe engine be built on this tree? Where this
review and script/js/DESIGN.md disagree (call stack, throws), this review
is newer and the API sketch should settle it.

## What it is

Types only, about 1,000 lines: nodes (ast.go), tokens, Scope and Binding,
WTF-8 helpers. There is no lexer, parser, walker or printer, so test262
cannot run yet. Instead, using test262 d138987 (test/language and
test/annexB/language), all 19,862 positive tests that acorn 8.19 accepts
were parsed to ESTree, and each of their 819 distinct parent.field ->
child-type edges was mapped to an ast field. The 271 that acorn rejects
are stage 3 (import defer, source phase, decorators). The mapping found
one gap (rest parameters). Reading the spec and the package found three
more (acorn drops parentheses; no test exports "*" or ""). All are fixed.

Stage-1 targets on that checkout (built-ins/ adds its positive tests):

| test262 | script | module |
| --- | --- | --- |
| positive: must parse | 19,556 | 577 |
| negative phase parse: syntax and early errors (not split by test262) | 4,279 | 198 |
| negative phase resolution: linking | 0 | 34 |
| negative phase runtime | 32 | 8 |

Flags: noStrict 2,334, onlyStrict 569, raw 32; other script tests run
twice. By area (positive/parse-negative): asi 67/35, literals/regexp
52/188, template-literal 43/16, tagged-template 27/0, identifiers
(escapes and Unicode) 152/116, directive-prologue 51/11, module-code
394/166. test262 covers identifiers up to Unicode 17. text/regex's
Unicode 18 ID_Start/ID_Continue tables hold all 53,941 code points in
start-/part-unicode-*.js; a predicate on Go's unicode package (Unicode
15) misses 9,768.

## What is solid

- Interface nodes with a Span; a type switch walks them. Nodes are small
  (amd64: Ident 32 B, Member 48, CallExpr 56, Property 72, Func 136).
- Cover grammars: patterns are also Exprs, ParenExpr is kept,
  Property.Init holds CoverInitializedName, TemplateLit keeps raw, cooked
  and invalid flags, Directive is raw, StrLit.HasOctal feeds the
  retroactive "use strict" error.
- Engine data has a home: Captured, NeedsTDZ, Dynamic, UsesArgs,
  UsesThis, HasDirectEval, BodyScope, FuncNameScope, the Annex B binding,
  SrcFrom/SrcTo for toString, OptionalChain as the short-circuit target,
  and *TemplateLit identity as the template-object key.
- ES2026 syntax, including using/await using (explicit-resource-management
  is Standard in test262), plus import phases and auto-accessor.
  Decorators (stage 3) are out.
- WTF-8 helpers: correct, canonical output (FuzzWTF8, 2.3M execs, clean).

## Fixed in this audit (add-only API)

1. Func.Rest: rest parameters had no representation.
2. ParenExpr is a Pattern: (fn) = function () {} must not name fn
   (fn-name-lhs-cover.js), and dropping the parentheses lost that.
3. ImportSpec.Namespace, ExportDecl.HasStarName: export names "*" and ""
   are legal (node and bun agree) and collided with the sentinels.
4. WithStmt.Scope: ScopeWith was the only scope kind with no owning node.
5. Scope.Lookup on a nil *Scope returns nil (it panicked).
6. Docs: canonical WTF-8, Program.Source is WTF-8, Pos limits a source to
   MaxInt32 bytes; Rest/SimpleParam/length; ParenExpr operands; Annex B
   if-function in a synthetic BlockStmt; shorthand shares one *Ident.

## Must change before an interpreter is built on it

1. BigIntLit.Digits is "normalised to base 10". Go 1.24 big.Int.SetString
   is quadratic: 1M decimal digits take 2.5 s and 4M hex digits 47 s.
   Keep the raw digits and radix (radix 2/8/16 through SetBytes: 2.7 ms
   for 1M hex digits) and cap the literal length.
2. Add ast.Walk/Inspect, children in evaluation order, iterative (below).
3. Positions: a line-start table on Program, plus line and UTF-16 column
   lookup (stack traces, source maps). Give Binding a declaration Pos and
   Scope a Span for redeclaration and TDZ messages.
4. Delete Binding.Index. Compiler state lives in the compiler's own
   tables, so one resolved tree can be compiled by many realms at once.
   Bytecode is realm-independent too: constants hold no realm objects,
   and template objects, inline caches and global lookups are per realm.
5. Import attributes are a map. The spec sorts them by key and the parser
   reports duplicates, so a map is not wrong, but use a key-sorted
   []{Key, Value, Span} for error spans and deterministic output (or
   document "sort before use").
6. PrivateName has no link to its declaration. Class.PrivateNames should
   be a slice (deterministic order) of *PrivateBinding with a static flag
   (the brand checks differ).
7. Scope.Declare on a duplicate replaces the map entry but appends to
   Bindings, so both stay listed. The resolver must check before it
   declares (now documented).
8. Add a Program flag for top-level await (module [[HasTLA]]), set by
   await, for await and top-level await using.
9. Say whether ExprStmt.Directive includes the quotes. Otherwise ""
   cannot be told from "not a directive".

## Recommended package layout

- script/js/ast: the tree, Walk, line table.
- script/js/parser: lexer.go (the parser picks regex or divide, rescans
  template continuations, flags line-terminator-before and escaped
  keywords), parse_*.go, early.go, and resolve.go (scopes, Ident.Ref,
  Captured, Dynamic, Annex B). Options: Goal (Script, Module, Eval,
  FunctionBody), Strict, eval context (function, method, derived ctor,
  field), MaxDepth, MaxSourceBytes. Errors: *SyntaxError{Pos, Line, Col}.
- Identifier tables: text/regex's Unicode 18 tables, shared through a
  small internal package. Never Go's unicode package.
- script/js/internal/bytecode: opcodes, operand encoding, disassembler.
- script/js: value, string, object, shape, realm, agent, compile_*, vm_*,
  builtin_*, module, embed. The compiler stays here for the runtime types.
- script/js/internal/test262: the runner. DOM bindings live in the
  browser, or in a later WebIDL generator.

Call stack: an explicit frame stack. JS-to-JS calls push a frame and stay
in one run loop, so they never grow the Go stack. Only native re-entry
(a native calling back into JS: callbacks, getters, Proxy traps, valueOf)
recurses in Go, and it is charged to the same depth counter. Natives
return (Value, error), never panic; a JS throw is an error value carrying
the thrown Value. A suspended generator or async function is then just a
saved frame, with no goroutine and no Go stack to keep.

Strings: property keys get an array-index fast path (a uint32 form beside
the WTF-8 string, used by arrays, typed arrays and indexed host objects).
A UTF-16 string caches its WTF-8 key form, so repeated o[s] does not
re-encode.

GC: Go's GC owns every JS value (no refcounts, no heap of our own).
WeakRef uses weak.Pointer and FinalizationRegistry runtime.AddCleanup,
with cleanups posted as jobs. weak.Pointer cannot express ephemerons, and
a weak-keyed map leaks when a value refers to its key. So WeakMap and
WeakSet use an inverted table: each entry lives on the key object (or
symbol) in a small map keyed by a per-WeakMap token, not by the WeakMap
itself, which would then be kept alive by its keys. The WeakMap keeps
weak pointers to its keys and an AddCleanup that drops its entries from
keys still alive.

Wrapper identity (decided, below): one JS wrapper per Go DOM object
needs a wrapper slot on the DOM type; a map in the realm either keeps
every wrapper alive (strong) or loses expandos when the wrapper is
collected while the node lives (weak). So web/dom node types carry the
slot and there is no realm-side map. The engine sees it as an interface:

    type Wrappable interface{ JSWrapper() *js.Object; SetJSWrapper(*js.Object) }

realm.Wrap(cls, node) returns the slot's wrapper or creates one and
stores it. The node holds its wrapper strongly and the wrapper holds the
node, a cycle Go's GC collects. The slot holds one wrapper, created in
the realm that first wraps the node. Adoption into another realm's
document never replaces it: the wrapper stays the same object (so
document.adoptNode(n) === n holds) and keeps its original realm and
prototype. That follows WebIDL, where a platform object's realm is fixed
when it is created, matches Blink and WebKit, and needs no wrapper
transplant.

Intl hook: no Intl in the first release (decided, below). Locale-aware
methods (toLocaleString, localeCompare, toLocaleUpperCase) use the
spec's implementation-defined fallback. RealmOptions takes an optional
Intl provider interface, nil now, so intl402 can later sit on radlib's
unicode/ and intl/ packages without changing the core.

Embedding API (starting point for the sketch):

    agent := js.NewAgent(js.Limits{Steps: 1e9, HeapBytes: 512 << 20, CallDepth: 5000})
    realm := agent.NewRealm(js.RealmOptions{GlobalThis: windowProxy, Intl: nil})
    cls := realm.DefineClass(js.ClassSpec{Name: "Node", Parent: eventTarget,
        Construct: nil /* illegal constructor */, Methods: ..., Accessors: ...})
    v := realm.Wrap(cls, goNode)           // goNode implements Wrappable
    n, ok := js.HostData[*dom.Node](v)     // brand check along the interface chain
    p, resolve, reject := realm.NewPromise()
    res, err := realm.EvalScript(src, url) // err: *js.Throw or *parser.SyntaxError
    agent.RunJobs()                        // HTML microtask checkpoint
    agent.Interrupt()                      // from any goroutine

WebIDL needs, beyond that: indexed and named property exotic hooks
(getOwnProperty, define, delete, ownKeys); [LegacyUnforgeable] own
accessors; a WindowProxy as the global this (the NewRealm option above);
[[IsHTMLDDA]] for document.all; brand checks that accept subclasses along
the interface chain; Promise creation and resolution from Go; natives
that throw host values (DOMException) through the error return; and
HostMakeJobCallback/HostCallJobCallback that carry the incumbent realm.
Host hooks: LoadImportedModule, PromiseRejectionTracker, ImportMeta, and
EnsureCanCompileStrings (CSP).

## Running test262 end to end

- git clone --depth 1 --filter=blob:none --sparse
  https://github.com/tc39/test262; git sparse-checkout set test harness.
  Never commit it. Pass its path with -test262=DIR.
- Frontmatter via encoding/yaml: includes, flags (onlyStrict, noStrict,
  raw, module, async, CanBlockIs*), negative {phase, type}, features.
- Includes: assert.js and sta.js always, doneprintHandle.js for async,
  then the test's own. raw tests get no includes and no strict prefix.
- New Agent per test. Script tests run sloppy, then strict with a
  "use strict"; prefix, unless flagged; module tests run once (always
  strict). phase parse: parse only and expect SyntaxError. resolution:
  link only. async: wait for Test262:AsyncTestComplete. Module imports
  resolve relative to the test (_FIXTURE files).
- $262: createRealm, evalScript, detachArrayBuffer, gc, global; agent
  later (skip CanBlock tests until then).
- A step budget per test, with an Interrupt watchdog (wall clock) as the
  backstop. Measure fresh-realm creation time early: it is paid ~90k
  times per full run. Parallel over GOMAXPROCS. Skip stage-3 features by
  tag. Report per directory against a checked-in expected-failures list;
  a new failure fails. Stage 1: parse-only mode.

## Resource limits

Parser (stage 1 acceptance; each case gets a linear-time test):
- MaxDepth (say 1,000) counts parser recursion on every recursive
  production: ((( [[[ {{{ !!! a=a= a**a** a?b:a?b: if-if, nested
  functions, classes, templates. A Go stack overflow is fatal and cannot
  be recovered.
- Left-associative chains (a+a+..., a.b.b..., f()()(), a,b,c) are loops in
  the parser and are not limited by MaxDepth, because minified code has
  long ones. A 10 MB a+a+... builds a left spine millions of nodes deep,
  so Walk, the resolver, the compiler and rope flattening must walk left
  spines iteratively (Walk with an explicit stack; the compiler collects
  a Binary/Logical/Member/Call spine into a slice and emits from it).
  Test: 10 MB a+a+... parses, resolves and compiles with a small Go stack.
- Arrow and async-arrow heads parse once and convert to patterns. No
  re-parse: nested (a = (b = (c = ...)) => heads would go exponential.
- 10 MB tokens (identifier, string, comment, template, number) are
  linear. ParseFloat is linear (4M digits, 5 ms); BigInt see above.
  Duplicate checks use maps. MaxSourceBytes is at most MaxInt32; the
  tree costs about 40 bytes per source byte at worst, so size it.

Runtime:
- Steps: decrement at backward jumps and function entry. O(n) natives
  (join, repeat, sort, JSON, regex BacktrackLimit) charge too, and BigInt
  operations charge in proportion to operand size. Exhaustion or
  Interrupt unwinds uncatchably (no catch or finally), like V8's
  TerminateExecution.
- Stack: the frame stack above, with one depth counter for JS frames and
  native re-entry. Over the limit: RangeError.
- BigInt: cap at about 2^30 bits (V8's limit); larger results throw
  RangeError.
- Memory: Go has no per-heap limit, so accounting is approximate. Charge
  large buffers (ArrayBuffer stores, big strings) when allocated and
  credit them back through runtime.AddCleanup; sample runtime/metrics
  (live heap) for the rest. Past the agent's limit the agent terminates
  (uncatchable, like Steps); it is not a catchable RangeError. Spec
  limits (string length 1<<30 units, array length) stay RangeErrors.
  debug.SetMemoryLimit process-wide is the backstop.

## Decisions (lead PM for Josh, 2026-12-08, PLAN.md cc3f9ec)

1. First-release scope: ES2026, including using and await using. Out:
   stage-3 features (decorators, import defer, source phase imports),
   Temporal, and Intl (intl402). Keep the Intl provider hook above so
   intl402 can later sit on radlib's unicode/ and intl/ packages. The
   test262 runner skips the Temporal, intl402 and stage-3 tags.
2. DOM wrapper slot: yes. web/dom node types carry a JS wrapper slot (one
   wrapper per node, expandos kept, no realm-side map), and the embedding
   API is built around it (Wrappable above).
