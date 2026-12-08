# script/js/ast: design review (2026-12-08, 5:50 PM CST)

Input to the engine API sketch (branch au/js-ast). Question: can a
conforming, hostile-input-safe engine be built on this tree?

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

Flags: noStrict 2,334, onlyStrict 569, raw 32; the rest run twice.
By area (positive/parse-negative): asi 67/35, literals/regexp 52/188,
template-literal 43/16, tagged-template 27/0, identifiers (escapes and
Unicode) 152/116, directive-prologue 51/11, module-code 394/166.
test262 covers identifiers up to Unicode 17. text/regex's Unicode 18
ID_Start/ID_Continue tables hold all 53,941 code points in
start-/part-unicode-*.js. A predicate built on Go's unicode package
(Unicode 15) misses 9,768 of them.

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
- ES2025 syntax plus using/await using, import phases, auto-accessor.
- WTF-8 helpers: correct, canonical output (FuzzWTF8, 2.3M execs, clean).

## Fixed in this audit (add-only API)

1. Func.Rest: rest parameters had no representation.
2. ParenExpr is a Pattern: (fn) = function () {} must not name fn
   (fn-name-lhs-cover.js), and dropping the parentheses lost that.
3. ImportSpec.Namespace, ExportDecl.HasStarName: export names "*" and ""
   are legal (node and bun agree) and collided with the sentinels.
4. WithStmt.Scope: ScopeWith was the only scope kind with no owning node.
5. Docs: canonical WTF-8 and concatenation, Program.Source is WTF-8,
   and Pos limits a source to MaxInt32 bytes.

## Must change before an interpreter is built on it

1. BigIntLit.Digits is "normalised to base 10". Go 1.24 big.Int.SetString
   is quadratic: 1M decimal digits take 2.5 s and 4M hex digits 47 s.
   Keep the raw digits and radix (radix 2/8/16 through SetBytes: 2.7 ms
   for 1M hex digits) and cap the literal length. BigInt(string) at run
   time needs a divide-and-conquer conversion for the same reason.
2. Add ast.Walk/Inspect, with children in evaluation order, in stage 1.
3. Positions: a line-start table on Program, plus line and UTF-16 column
   lookup (stack traces, source maps). Give Binding a declaration Pos and
   Scope a Span for redeclaration and TDZ messages.
4. The compiler writes Binding.Index into the tree, so two realms
   compiling one cached tree at once race. Use a side table.
5. Import attributes are a map: source order is lost and duplicates must
   be caught earlier. Use a []{Key, Value, Span}.
6. PrivateName has no link to its declaration, and Class.PrivateNames has
   no static flag (the brand checks differ). Add a *PrivateBinding.
7. Scope.Lookup panics on a nil *Scope (BodyScope is often nil).
8. Say whether ExprStmt.Directive includes the quotes. Otherwise ""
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
- script/js: value, string (ASCII or []uint16, rope), object, shape,
  realm, agent, compile_*, vm_*, builtin_*, module, embed. The compiler
  stays here so it can use runtime types (DESIGN.md).
- script/js/internal/test262: the runner. DOM bindings live in the
  browser, or in a later WebIDL generator.

GC: Go's GC owns every JS value (no refcounts, no heap of our own), so
wrapper/DOM-node cycles are fine. The node holds its wrapper strongly, so
expandos survive. WeakRef, FinalizationRegistry and WeakMap use
weak.Pointer and runtime.AddCleanup. Cleanups post jobs to the queue.

Embedding API (starting point for the sketch):

    agent := js.NewAgent(js.Limits{Steps: 1e9, HeapBytes: 512 << 20, CallDepth: 5000})
    realm := agent.NewRealm()
    cls := realm.DefineClass(js.ClassSpec{Name: "Node", Proto: eventTarget,
        Construct: nil /* illegal constructor */, Methods: ..., Accessors: ...})
    v := realm.Wrap(cls, goNode)           // one wrapper per Go object
    n, ok := js.HostData[*dom.Node](v)     // unwrap with a brand check
    res, err := realm.EvalScript(src, url) // err: *js.Throw or *parser.SyntaxError
    agent.RunJobs()                        // HTML microtask checkpoint
    agent.Interrupt()                      // from any goroutine

Host hooks: LoadImportedModule, PromiseRejectionTracker, ImportMeta, and
EnsureCanCompileStrings (CSP).

## Running test262 end to end

- git clone --depth 1 --filter=blob:none --sparse
  https://github.com/tc39/test262; git sparse-checkout set test harness.
  Never commit it. Pass its path with -test262=DIR.
- Frontmatter via encoding/yaml: includes, flags (onlyStrict, noStrict,
  raw, module, async, CanBlockIs*), negative {phase, type}, features.
- New Agent per test. Run sloppy, then strict with a "use strict"; prefix,
  unless flagged. phase parse: parse only and expect SyntaxError.
  resolution: link only. async: wait for Test262:AsyncTestComplete.
  Module imports resolve relative to the test (_FIXTURE files).
- $262: createRealm, evalScript, detachArrayBuffer, gc, global; agent
  later (skip CanBlock tests until then).
- A step budget per test, not wall-clock kills. Parallel over GOMAXPROCS.
  Skip stage-3 features by tag. Report per directory against a checked-in
  expected-failures list; a new failure fails. Stage 1: parse-only mode.

## Resource limits

Parser (stage 1 acceptance; each case gets a linear-time test):
- MaxDepth (say 1,000) on every recursive production: ((( [[[ {{{ !!!
  a=a= a?b:a?b: if-if, nested functions, classes, templates. A Go stack
  overflow is fatal and cannot be recovered; later passes rely on this.
- Left-associative chains (a+a+..., a.b.b..., f()()()) loop.
- Arrow and async-arrow heads parse once and convert to patterns. No
  re-parse: nested (a = (b = (c = ...)) => heads would go exponential.
- 10 MB tokens (identifier, string, comment, template, number) are
  linear. ParseFloat is linear (4M digits, 5 ms); BigInt see above.
  Duplicate checks use maps. MaxSourceBytes is at most MaxInt32.

Runtime:
- Steps: decrement at backward jumps and function entry. O(n) natives
  (join, repeat, sort, JSON, regex BacktrackLimit) charge too. Exhaustion
  or Interrupt unwinds uncatchably (no catch or finally), like V8's
  TerminateExecution.
- Stack: one counter for JS calls, native-to-JS re-entry, Proxy trap and
  bound-function chains, and getters run by JSON and toString. Over the
  limit: RangeError, far below debug.SetMaxStack.
- Memory: approximate, since Go has no per-heap limit. Charge objects,
  slots, string units, elements and ArrayBuffer bytes to the agent, and
  throw RangeError past HeapBytes. Cap strings at 1<<30 units. Use
  debug.SetMemoryLimit process-wide as the backstop.
