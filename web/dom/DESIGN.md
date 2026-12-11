# web/dom: API sketch

Status: API sketch for review, 2026-12-08 9:30 PM CST (branch
`sketch/web-dom`). The Go files hold the exported API with doc
comments. Bodies are `panic("unimplemented")` or a line of trivial code.
The package is marked Experimental. It builds and vets on linux/amd64,
darwin/arm64 and windows/amd64.

Where it sits: PLAN.md "Browser readiness", build order step 4
("web/dom with events and invalidation", L-XL). It fills the DOM gap
row: "No events, no mutation notification or style invalidation, no
live collections, MutationObserver, Range/Selection, shadow roots,
custom elements, form-control state, `getElementById` index,
document/window objects."

## 1. Goals and non-goals (Stage 1, "start simpler")

Goals:
- The node tree of the DOM Standard: Node, Document, Element, Attr,
  CharacterData, Text (with CDATASection), Comment,
  ProcessingInstruction, DocumentType and DocumentFragment, with exact
  mutation algorithms. That covers pre-insert and replace validity,
  adopt, clone and normalize.
- One loading path through web/html's tree builder, built so that
  incremental parsing and script blocking can be added without
  redesign.
- Events: EventTarget, dispatch with capture, target and bubble phases,
  the event path, `once`, `passive`, `signal`, activation behaviour
  hooks. The path struct already has the shadow fields.
- Mutation records, MutationObserver, and a synchronous change hook for
  live ranges, NodeIterator, a11y and devtools.
- Invalidation that style (web/css/cascade) and layout (web/layout)
  consume: dirty bits, a selector-dependency oracle, and `:hover`,
  `:focus`, `:active` and `:target` state.
- A `selector.Element` adapter, an O(1) id index, cached class lists,
  and live HTMLCollection and NodeList without O(n²) loops.
- A JS wrapper slot on every object that needs JS identity, without
  importing the engine.
- Limits for untrusted input, and a documented single-thread ownership
  rule.

Non-goals for Stage 1. Each one has a hook so it can be added later
without an API break:
- Shadow DOM and slots. `DocumentFragment.host` and the shadow fields of
  `pathEntry` are reserved for it; `RootNode(composed)` takes the flag.
- Custom elements. `:defined` gives the static answer, and the parser
  sink's `CreateElement` takes the intended parent, which the
  definition lookup needs.
- Range, StaticRange, Selection, NodeIterator and TreeWalker. They will
  sit on [`Change`](mutation.go) hooks.
- The XML parser and XML serialization. XML documents can be created,
  but nothing parses into them.
- HTML element interfaces (HTMLInputElement and the others), focus
  steps and focus events, form submission and validation. Those live in
  the HTML and forms layers behind [`Hooks`](hooks.go) and
  [`FormControl`](hooks.go).
- Window, Location and History. These are the event-loop layer's;
  [`Document.SetDefaultView`](document.go) hooks the Window in as the
  document's event parent.
- `moveBefore` (the state-preserving atomic move): later, as one more
  mutation algorithm.

Stage 1 runs no JS, so the loader parses with scripting **disabled**
(the zero `ParseOptions`) and `<noscript>` renders.

## 2. Specifications

- DOM Standard (living, as of 2026-12), https://dom.spec.whatwg.org/:
  - §2 Events (#events), dispatch §2.9 (#concept-event-dispatch);
  - §3 AbortSignal (#interface-abortsignal);
  - §4.2.3 mutation algorithms (#mutation-algorithms), §4.2.4
    ParentNode, §4.2.8 ChildNode, §4.2.10 old-style collections
    (#old-style-collections);
  - §4.3 mutation observers (#mutation-observers);
  - §4.4 Node (#interface-node), §4.5 Document, §4.6 DocumentType,
    §4.7 DocumentFragment, §4.9 Element and §4.9.2 Attr, §4.10
    CharacterData, §4.11 Text, §4.13 ProcessingInstruction, §4.14
    Comment;
  - §7.1 DOMTokenList (#interface-domtokenlist).
- HTML Standard, https://html.spec.whatwg.org/multipage/:
  - parsing.html §13.2.6 tree construction, "create an element for a
    token", "insert a character", "stop parsing", "abort a parser";
  - scripting.html "prepare the script element" and parser-blocking
    scripts;
  - dynamic-markup-insertion.html (document.write and the insertion
    point);
  - webappapis.html "perform a microtask checkpoint" and "notify
    mutation observers" timing;
  - semantics-other.html §4.16 pseudo-classes;
  - scripting.html "template contents owner document";
  - dom.html getElementsByName.
- Selectors Level 4, https://drafts.csswg.org/selectors-4/.
- WebIDL `[SameObject]`, https://webidl.spec.whatwg.org/#SameObject
  (childNodes, children, attributes, classList).

## 3. Data model

**Node header** ([node.go](node.go)). Every kind embeds `Node`. It
holds `kind` and `flags`, the dirty bits, five tree links, `childCount`,
the node document, a `NodeID`, an `impl` back-reference, `scriptSlot`,
`renderData` and `rare`. Tree links are `*Node`. Kind types are reached
with `AsElement`, `AsText` and the other As* methods: a type assertion
on `impl`, safe Go, no unsafe. Rare data (listeners, registered
observers, the `childNodes` and `children` objects, cached collections)
sits behind one pointer that most nodes leave nil. The header is about
128 bytes on 64-bit. An Element adds names, compact attributes, cached
id and classes, state flags, style, inline declarations, form hook,
element hooks and rare data.

**Identity.** `NodeID` is a process-wide atomic counter. IDs are
non-zero, never reused, and unchanged by moves and adoption. The paint
phase uses it as the display-list `HitTag` and chunk key.
`image/gfx/displaylist` (sketch/displaylist) defines `HitTag uint64`
and `ChunkKey uint64` for "DOM node id and paint phase". Hit testing
maps a tag back with `Document.NodeByID`, whose index is built on first
use.

**Strings** are DOMStrings stored as WTF-8 Go strings. The parser
produces valid UTF-8, which is a subset of WTF-8. Lone surrogates
written by script round-trip, using the same convention as
`script/js/ast`. CharacterData offsets count UTF-16 code units, and
each node caches its UTF-16 length. HTML, SVG and MathML element and
attribute names are interned constants. Go's string equality then hits
the pointer-equal fast path.

**Attributes** are a compact `[]attribute` (namespace, prefix, local
name, value). `Attr` nodes are created on demand and cached in the
attribute entry, so `getAttributeNode(x) === getAttributeNode(x)`. An
owned Attr reads its value through to the element. `id` and `class`
are cached on the element when they change. `ClassNames()` is the
split, de-duplicated, interned list, so neither matching nor
`getElementsByClassName` re-splits the attribute.

**Template contents** belong to the inert "template contents owner
document", created lazily. It shares its document's agent, limits and
node budget.

**JS wrapper slot** (agreed with sketch/js-engine, relayed by the
coordinator 2026-12-08). An unexported `scriptSlot` is embedded in
Node, Event, NodeList, HTMLCollection, TokenList, NamedNodeMap,
MutationObserver, MutationRecord and AbortSignal, and later Range. Its
methods `ScriptWrapper() any` and `SetScriptWrapper(w any)` are
promoted, so each of these types satisfies script/js's `Wrappable`.
web/dom never imports script/js. The rules:
1. The slot is set once and never replaced or cleared. A second set
   with a different value, or a nil set, **panics**, because either one
   is a binding bug. Setting the same value again is a no-op.
2. Adoption, moves between documents or realms, and removal never touch
   the slot, so `adoptNode(n) === n` holds.
3. The slot holds a `*js.Object`, but web/dom treats it as opaque.
4. The node holds the wrapper strongly and the wrapper holds the node.
   Go's GC collects the cycle, so expandos live exactly as long as the
   node. No finalizers or cleanups may reference the other side, and
   there is no realm-side map.
5. The wrapper's realm is the node document's relevant realm at
   creation. The binding passes it to `js.Wrap`.
6. The slot is used on the owning goroutine only.

**Layout slot.** `RenderData()` and `SetRenderData()` hold an `any`
owned by web/layout. The DOM clears it on disconnect and on adoption,
so a detached subtree held by script doesn't keep boxes alive.

**Computed style** is stored on the Element (`Style() *cascade.Style`)
by `Document.UpdateStyle`. See section 7.

## 4. Tree mutation

`InsertBefore`, `AppendChild`, `ReplaceChild`, `RemoveChild`, the
ParentNode and ChildNode mixins (`Prepend`, `Append`,
`ReplaceChildren`, `Before`, `After`, `ReplaceWith`, `Remove`, with
`NodeOrString` arguments), `CloneNode`, `Normalize`, `SetTextContent`
and `AdoptNode` and `ImportNode` follow §4.2.3 step by step. The order
of work:

1. Validity checks: "ensure pre-insert validity" or the replace
   variant, including the Document element and doctype cases. Then the
   Limits pre-check: the depth of the inserted subtree plus the depth
   of the parent, and the node budget when the parent is connected.
   Nothing changes when a check fails. The error is an `*Error`
   ([errors.go](errors.go)) whose `Code` maps to the DOMException
   name.
2. Remove the node from its old parent. This runs the removing steps,
   the "pre-removing" `Change`, and a mutation record for the old
   parent.
3. Adopt the node into the new parent's document. The wrapper,
   listeners and `NodeID` are kept; render data is cleared; the
   adopting steps run.
4. Insert. Links and `childCount` change; connected flags, the id
   index, the node budget and the NodeID index (if built) are updated
   in one iterative walk of the inserted subtree. That walk is needed
   for the insertion steps anyway, so it costs nothing extra.
5. Queue the childList record, run the "children changed" steps,
   deliver `Change` hooks, set dirty bits, and bump the document
   version.
6. Run the post-connection steps, once per inserted node, after the
   whole batch is in place.

Inserting a node whose agent is not the parent's fails with
`ErrWrongAgent`. That cannot happen from JS, since objects of another
agent are unreachable; the check guards the Go API. Every walk is
iterative, never recursive. (`web/html`'s `Node.Descendants` and
renderer are recursive, which is one reason the bridge in section 5
does not use them.)

## 5. Parser integration: a tree-builder sink

**Decision: a sink**, in the style of html5ever's TreeSink. A
conversion from `html.Node` can't do incremental parsing or script
blocking: scripts must see the partial live DOM, `document.write`
inserts at the insertion point, and mutation observers and custom
elements must see parser insertions as they happen. A conversion is
kept only as the Stage 1 bridge and as a tool (`FromHTML`).

What web/html's tree builder reads from its nodes today (parse.go):
- local name and namespace through `IsHTML`;
- `Attrib` for `encoding` (annotation-xml), `type` (input in a table),
  `multiple`, `selected` and `disabled` (selectedcontent);
- `Parent` for foster parenting;
- `LastChild` and `PrevSibling` to merge text;
- whether the document has an element child;
- template `Content`;
- `onStack`.

Everything except `Parent` is information the parser already has from
the token, or can track in its own stack entries. That is what makes a
sink feasible.

**Add-only proposal for web/html.** The exported API is only added to.
`Parse` and `ParseString` keep their behaviour and are reimplemented on
a built-in `*Node` sink.

```go
type Sink[H comparable] interface {
	Document() H
	CreateElement(local, ns string, attrs []Attribute, intendedParent H) H
	CreateComment(data string) H
	CreateProcessingInstruction(target, data string) H
	AppendDoctype(name, publicID, systemID string)
	TemplateContents(template H) H
	Insert(parent, child, before H)          // zero before: append; moves an attached child
	InsertText(parent, before H, text string) // merges with an adjacent text node
	Remove(child H)
	ReparentChildren(from, to H)
	Parent(n H) (H, bool)
	AddAttributesIfMissing(el H, attrs []Attribute)
	SetQuirksMode(m QuirksMode)
	AssociateWithForm(el, form H)
	ElementPopped(el H)          // children-parsed steps (option/selectedcontent move here)
	PrepareScript(script H) bool // true: pause, parser-blocking script
	Stopped() bool               // limit reached; treat as end of input
}
type TreeBuilder[H comparable] struct{ ... }
func NewTreeBuilder[H comparable](s Sink[H], o *Parser) *TreeBuilder[H]
func NewFragmentBuilder[H comparable](s Sink[H], o *Parser, ctx H, ctxLocal, ctxNS string, quirks QuirksMode, form H) *TreeBuilder[H]
func (b *TreeBuilder[H]) Write(text string)   // decoded text; incremental
func (b *TreeBuilder[H]) Close()
func (b *TreeBuilder[H]) Run(maxTokens int) Status // NeedInput, Yielded, PausedForScript, EncodingChanged, Done
func (b *TreeBuilder[H]) InsertAtInsertionPoint(text string) error
func (b *TreeBuilder[H]) Abort()
```

Supporting changes in web/html:
- The stack of open elements and the list of active formatting
  elements hold `{h H, local, ns string, attrs}`. `onStack` and `open`
  stay in the parser.
- The `selectedcontent` cloning moves behind `ElementPopped`. The
  `*Node` sink keeps today's code, and the dom sink ports it.
- The Tokenizer gets `Feed`. At the end of the available input it
  suspends instead of emitting EOF, including mid-lookahead (`<!--`,
  `DOCTYPE`, `[CDATA[`, named character references up to 32 bytes).
  This is the largest piece of work and the main risk (section 10).
- A streaming decoder over `text/textenc.Decoder` buffers 1024 bytes
  for the `<meta>` prescan. A later mismatch returns `EncodingChanged`;
  today's `parseBytes` re-parses in that case too.

**web/dom side** ([parse.go](parse.go)):
- `HTMLSink` has exactly the method set above with `H = *Node`.
- `HTMLParser` is the loading API: `Write` (bytes), `Close`,
  `Run(maxTokens)`, `PendingScript`, `InsertAtInsertionPoint`,
  `Restart`, `Abort`. The event loop drives it as an HTML task and
  yields for rendering opportunities.
- `ParseHTML` is the one-shot Stage 1 API. Until the proposal lands,
  it is `html.Parser.Parse` plus `FromHTML`.
- `ParseFragment` backs innerHTML.

Limits in the sink: depth is clamped at `Insert` (Blink's approach),
attributes past the limit are dropped at `CreateElement`, and
`Stopped()` becomes true at `MaxNodes`.

## 6. Events

[event.go](event.go). `Target` is an interface: `EventTarget()` plus
`ParentForEvent(ev)`, the "get the parent" algorithm. Node, Document
and AbortSignal implement it; the Window does so outside this package.

Listeners are a `Listener` interface compared with `==` for the
standard's duplicate rule. Go funcs are not comparable, so
`ListenerFunc` wraps one in a fresh pointer. The bindings use a small
comparable struct holding the JS function pointer, so the same function
dedupes without a realm-side map.

`Dispatch` implements §2.9:
- The path is built through `ParentForEvent`, bounded by depth plus the
  window.
- The listener list is a snapshot, and entries carry a `removed` flag.
- `once` removes the entry before the call.
- `passive` sets the in-passive-listener flag, so `PreventDefault` is
  ignored.
- The default passive value applies for touch and wheel on the
  document, the document element and the body. The Window resolves its
  own.
- `Signal` removes the listener on abort.
- `stopPropagation` and `stopImmediatePropagation` follow the
  standard.
- Activation behaviour and the legacy pre-activation and
  canceled-activation steps come from `ElementHooks`.
- Re-dispatching an event that is already dispatching, or that was
  never initialized, returns `ErrInvalidState`.
- Event-handler IDL attributes (`onclick`) are the bindings'. They need
  an "insert in place" listener entry, which is added with them.

Derived events (MouseEvent and the others) embed `Event` and satisfy
`Eventer`. `isTrusted` is set only by the host (`SetTrusted`). The
timestamp comes from the host, because this package has no clock.

## 7. Style and layout invalidation

What the cascade really offers, read from web/css/cascade:
- `(*Cascade).Style(e selector.Element, Options{Parent, Inline, Hints,
  Animations, Transitions, Context, PseudoElement}) *Style` computes on
  demand. Values are memoized per Style, and the Style keeps a pointer
  to its parent Style.
- `StyleDocument(*html.Node)` works on html.Node only.
- `Context.PseudoClass` and `selector.StateMatcher` answer dynamic
  pseudo-classes.
- Rules are bucketed by id, class and tag, but nothing is exported
  about which selectors depend on what.
- `Add`, `Remove`, `Update` and `SetEnv` reset the index.
- `Style` is not safe for concurrent use. Cascade is, after setup.

So a restyle means calling `Style` again for an element with the new
parent style. Because a child's Style points at its parent's, **a
recomputed element recomputes its whole subtree in Stage 1**.

**Dirty bits** ([invalidate.go](invalidate.go)): `DirtyStyle`,
`DirtyStyleSubtree` and `DirtyChildStyle` (ancestor path), and
`DirtyContent` and `DirtyChildContent` (child list or text changed:
layout rebuilds boxes). Bits are set only on connected nodes.
`Document.UpdateStyle(c, opts)` walks the dirty paths top down. For
each element it reuses the parsed inline declarations (re-parsed only
when `style` changes), calls `c.Style(e.Selector(), Options{...})`,
stores the result, calls `opts.Changed(e, old)` so layout can diff, and
clears the bits. Layout clears the content bits itself.

**What gets marked.** The `StyleDependencies` oracle (`Attribute`,
`Class`, `ID`, `State`, `Structure`, each returning a `Scope`:
self, descendants, siblings, ancestors) decides:
- Self or descendants: the element's subtree.
- Siblings: the following siblings' subtrees.
- Ancestors (`:has`): the whole document in Stage 1.
- Child-list changes mark the parent `DirtyContent`, and the inserted
  nodes get `DirtyStyleSubtree`. `Structure()` decides whether
  siblings, which `:nth-*`, `:empty` and `+`/`~` affect, are marked.
- Attribute changes ask `Attribute`, or `ID` and `Class` with the
  tokens that were added or removed.
- `style` changes mark the element itself.
- With no oracle every answer is `ScopeAll`. That is correct, but every
  hover move restyles the page, at about 125 µs per element on a
  3,000-rule sheet (PLAN gap table). Stage 1 therefore needs the
  cascade proposal below.

**`:hover`, `:focus`, `:active`, `:target`.**
- The document keeps the deepest hovered and active elements and the
  focused and target elements.
- `SetHovered(e)` diffs the old and new ancestor chains and flips
  `StateHover` only where it changed. Each changed element is
  invalidated per `State(StateHover, "")`. The same applies to
  `SetActive`, and to `SetFocused` (with `StateFocusWithin` on
  ancestors, and `:focus-visible` when visible is true) and
  `SetTarget`.
- The adapter answers these from flags, so the cascade's
  `Context.PseudoClass` stays nil.
- Form state changes that aren't attribute changes come through
  `Element.InvalidateFormState()`.

**Add-only proposal for web/css/cascade:** `func (c *Cascade)
Dependencies() *Deps`. It is computed once per index build from the
subject and non-subject compounds of every selector: the classes, ids,
attribute names and pseudo-classes per position, whether any `+` or `~`
exists, `:has()` contents, and structural pseudo-classes. `*Deps` gets
methods matching `dom.StyleDependencies`. web/dom adds a one-line
adapter when it lands.

**Add-only proposal for web/css/selector:** optional fast-path
interfaces that the matcher tries before `EachAttr`:
- `interface{ HasClass(name string, fold bool) bool }`
- `interface{ ElementID() string }`
- the cascade's `bucket.candidates` would use the same interfaces.

Today each class check re-splits the class attribute, and `candidates`
allocates a `strings.Fields` slice and a map per element. Separately,
an exported Element-generic `selector.HTMLPseudoClass(e Element, s
*Simple)` would let web/dom reuse the attribute-based fallbacks that
are now unexported and tied to `*html.Node` (`isChecked`,
`isDisabled`, `htmlDir` and so on). Until then web/dom ports them.

**Layout** reads the DOM through:
- the tree links;
- `Element.Style()`;
- `CharacterData.Data()`;
- `FormControl().Value()`;
- `RenderData`;
- the content bits;
- `UpdateStyleOptions.Changed`.

Pseudo-element styles (`::before`, `::marker`) are computed by layout
with `c.Style(..., Options{PseudoElement, Parent: e.Style()})`.

## 8. Selectors, lookup and collections

**Selector adapter** ([selector.go](selector.go)). `SelectorElement`
is a one-pointer struct, so storing it in an interface doesn't allocate
and `==` works. Navigation follows `selector.Element` exactly: the
parent is nil for Document and fragment parents, and template contents
are not children. `MatchPseudoClass` implements `StateMatcher`, which
is consulted after `Context.PseudoClass` and before the built-ins.
`ElementOf` maps back. `Document.MatchContext()` gives the HTML and
quirks flags. querySelector parses with `selector.Parse`, caches
compiled lists per document (bounded, 64 entries), uses the id index
for a lone `#id`, and walks iteratively.

**getElementById.** `map[string]*idEntry` for connected elements, kept
current by insert, remove and id changes. A unique id is O(1). With
duplicates, the first element in tree order is found by one walk and
cached until that id's set changes. Fragments walk. Shadow roots will
get their own index.

**Classes.** There is no class index. Elements cache their parsed
class list, and `getElementsByClassName` collections cache their
results (below). Browsers don't index classes either.

**Live collections** ([collection.go](collection.go)):
- Collections do not register anywhere. Each remembers
  `(document, version)`. The document version bumps on any child-list
  change and on any change of an `id`, `class` or `name` attribute.
- A current collection answers from its cache.
- A stale one resumes or restarts a lazy walk: `Item(i)` walks only as
  far as i, and `Len` completes the walk.
- Looping `i < c.length` therefore costs O(n) in total.
- `childNodes` uses a last-index/last-node cursor plus the O(1)
  `childCount`.
- Filters that read other state must call `Invalidate`, as documented
  on `NewHTMLCollection`.
- Per root, a few recent `getElementsBy*` collections are cached (8
  entries), so repeated calls return the same object.
- `childNodes`, `children`, `attributes` and `classList` are
  `[SameObject]` and stored in rare data.
- No weak maps and no cleanup goroutines are involved.

## 9. Ownership and concurrency

- Each document is single-threaded. The `Agent` (HTML similar-origin
  window agent) owns all of its documents. Every node, event,
  collection and observer may be used only on the goroutine that runs
  that agent's event loop. That is also the JS goroutine, and layout
  and paint run on it during the rendering update.
- No locks. The only cross-goroutine state is the atomic `NodeID`
  counter. Strings and NodeIDs may leave the goroutine; the display
  list (serialized) is what crosses to the GPU side.
- Mutation-observer records queue synchronously, and callbacks run only
  from `Agent.NotifyMutationObservers`. The `Agent.QueueMicrotask` hook
  calls it in the microtask; without the hook, the host calls it.
- `Change` hooks and element hooks run synchronously and must not
  mutate the tree. Post-connection steps are the exception.
- The race detector is the enforcement in tests. Parallel style (a
  frozen read-only phase) is a later option (Q11).

## 10. Limits for untrusted input

[limits.go](limits.go). A zero field means the default; a negative
field means no limit (trusted input only), as DECISIONS.md (2026-12-09)
rules for size and count limits (#108). Nothing enforces `Limits` yet;
when enforcement is built, every comparison against a `Limits` field
must treat a negative value as no limit (`l.MaxNodes >= 0 && n >
l.MaxNodes`).

| Limit | Default | Parser | Script / Go API |
|---|---|---|---|
| `MaxDepth` | 512 (Blink's parser bound) | clamp: insert under the ancestor at depth 511 | `ErrQuotaExceeded`, nothing changes |
| `MaxAttributes` per element | 1024 | keep the first 1024 | `ErrQuotaExceeded` |
| `MaxNodes` connected (with template contents) | 2,097,152 | stop inserting; `ParseHTML` returns `ErrQuotaExceeded` with the partial tree | `ErrQuotaExceeded` |
| `MaxListeners` per target | 65,536 | n/a | `ErrQuotaExceeded` |

- Detached nodes are not counted. The JS heap limit bounds them, and
  counting created nodes would break long-lived pages.
- Text size is bounded upstream (fetch `MaxDecodedBytes`) and by the JS
  heap.
- Every algorithm is iterative, so depth protects style, layout and
  paint, not this package.
- Event paths are bounded by depth.
- The querySelector cache is bounded, and so are the per-root
  collection caches.

## 11. Plugging into existing packages (real APIs)

- **web/html**:
  - `Parser{ScriptingDisabled, Encoding, IframeSrcdoc}`,
    `(*Parser).Parse`, `ParseFragment(s, context *Node)`.
  - `Node{Type, Parent, FirstChild, ..., Data, Namespace, Attr
    []Attribute, PublicID, SystemID, Value, Content, Mode}`.
  - `Attribute{Namespace, Prefix, Key, Val}` and `QuirksMode`.
  - The namespace constants. web/dom re-declares them so callers need
    no web/html import.
  - Used by the `FromHTML` bridge now, and by the Sink proposal later.
- **web/css/selector**: the `Element` interface, `StateMatcher`,
  `Context{Scope, HTML, Quirks, PseudoClass}`, `Simple`, `Parse`,
  `List.Match`, `List.Select`. web/dom implements `Element` and
  `StateMatcher`.
- **web/css/cascade**: `Cascade.Style(selector.Element, Options)`,
  `Options{Parent, Inline, Hints, Context}`, and
  `Cascade.Context`/`UserAgentSheets(quirks)`. `DocumentSheets` takes
  `*html.Node`; a DOM version (collect `<style>` and `<link>` sheets
  and watch them through `ElementHooks`) belongs to the HTML layer and
  would be an add-only `cascade.Sheets(roots...)` helper only if
  needed.
- **web/css**: `css.Declaration`, `css.ParseDeclarations` (for the
  inline style).
- **net/url**: `*url.URL` for the document URL and base URL.
- **text/textenc**: `Decoder.Decode(dst, src, final)` for the
  incremental decode.
- **image/gfx/displaylist** (sketch): `HitTag` and `ChunkKey` come from
  `NodeID`.
- **web/origin** (sketch/fetch-origin): `origin.Origin` is a comparable
  value whose zero is invalid. The Document gets
  `DocumentConfig.Origin origin.Origin` and `Document.Origin()` once
  web/origin is on main. They are not in the skeleton, because the
  package must build against main today. The fetch client policy
  (`fetch.Client`, `PolicyContainer`, `ReferrerPolicy`) is derived
  from the Document by the HTML layer, not stored here.
- **script/js** (sketch/js-engine): `Wrappable` and the slot rules in
  section 3.
- **web/eventloop** (be/sketch-eventloop): one `Loop` per similar-origin
  window agent, owned by one goroutine. That matches `dom.Agent`. Glue
  sets `agent.QueueMicrotask = func(fn func()) { _ =
  loop.QueueMicrotask(fn) }`. Its `StyleUpdater.UpdateStyle(doc)` glue
  calls `Document.UpdateStyle(cascade, opts)`. Its `-race` owner check
  (`ErrWrongGoroutine`) is what enforces section 9 at the loop
  boundary. web/dom adds no goroutine checks of its own, to keep the
  hot paths free.

## 12. Conformance and test plan

Machine note: the box is shared, so run the suites per package.

1. **html5lib tree construction through the sink.** Use the existing
   corpus `web/html/testdata/tree/*.dat`: 1,967 cases plus fragments,
   with scripting on and off as each case says. Parse into a dom
   Document, dump it in html5lib format, and require all of them to
   pass, as web/html does. Run three ways: (a) now, through the
   `FromHTML` bridge; (b) through `HTMLSink` and `TreeBuilder` once
   they land; (c) incrementally, feeding one byte, then random chunk
   sizes. (c) must give trees identical to (b).
   `scripted_*.dat` waits for the JS engine. The 7,042 tokenizer cases
   also run with one-character feeding, to check that suspension is
   exact.
2. **WPT `dom/`.** Nearly all of it is testharness.js and needs JS. No
   `dom/` test runs as-is without JS. These are transcribed to Go table
   tests now (logic only; listeners become Go `Listener`s), with the
   WPT file named in each test:
   - `dom/nodes`:
     - insertion and removal: `Node-insertBefore`,
       `Node-appendChild`, `Node-replaceChild`, `Node-removeChild`,
       `pre-insertion-validation-hierarchy`,
       `pre-insertion-validation-notfound`;
     - tree operations: `Node-cloneNode`, `Node-normalize`,
       `Node-contains`, `Node-isEqualNode`,
       `Node-compareDocumentPosition` (with the tree from `common.js`);
     - values: `Node-textContent`, `Node-nodeValue`;
     - namespaces: `Node-lookupNamespaceURI`;
     - CharacterData: `CharacterData-appendData`, `-deleteData`,
       `-insertData`, `-replaceData` and `-substringData` (the UTF-16
       cases), `Text-splitText`;
     - mixins: `ChildNode-after`, `-before` and `-replaceWith`,
       `ParentNode-append`, `-prepend` and `-replaceChildren`;
     - documents and creation: `Document-adoptNode`,
       `Document-importNode`, `Document-createElement`,
       `Document-createElementNS` (its data file
       `Document-createElementNS.js` is a plain table we load
       directly), `DOMImplementation-createDocument`,
       `-createDocumentType` and `-createHTMLDocument`;
     - elements and attributes: `Element-children`,
       `Element-classlist` (the big table), `attributes.html`
       (set, toggle, has, Attr identity);
     - lookup: `Document-getElementById`, `getElementsByClassName-*`
       (about 30 short files);
     - selectors: `ParentNode-querySelector-All` with the data in
       `selectors.js` and `level2-lib.js` against
       `ParentNode-querySelector-All-content.html`, parsed by our
       parser;
     - observers: `MutationObserver-attributes`, `-childList`,
       `-characterData`, `-disconnect`, `-takeRecords`, `-inner-outer`
       and `-sanity`.
   - `dom/events`: `Event-dispatch-order`, `-bubbles-false`,
     `-handlers-changed`, `-reenter`, `-propagation-stopped`,
     `Event-stopImmediatePropagation`, `Event-initEvent`,
     `Event-constructors`, `EventTarget-addEventListener`,
     `-removeEventListener`, `AddEventListenerOptions-once`,
     `-passive` and `-signal`, `Event-dispatch-detached-click`.
   - `dom/collections`: `HTMLCollection-live-mutations`,
     `-supported-property-names`, `namedItems`.
   - `dom/abort`: the signal and listener interplay.
   - Not transcribed: anything that needs WebIDL conversions,
     prototypes, exceptions as JS objects, window globals, iframes,
     shadow DOM, ranges or traversal. These run unmodified when the JS
     engine and testharness.js runner exist (PLAN JS stage 5). The goal
     then is the whole `dom/` directory.
3. **Oracles that already exist.**
   - The selector package's Chrome oracle cases
     (`web/css/selector/testdata`) run through `SelectorElement` and
     must give results identical to `selector.HTML`.
   - The cascade's `getComputedStyle` oracle (7,403 values) runs
     through `UpdateStyle` and must equal `StyleDocument` on the same
     documents.
4. **Invariant checker and fuzzing.**
   - A test-only `checkTree(doc)` verifies:
     - links and `childCount`;
     - connected flags;
     - the id index against a walk;
     - the node budget;
     - dirty-bit ancestor paths;
     - collection results against fresh walks.
   - `FuzzParseHTML`: no panic, `checkTree` holds, limits hold.
   - `FuzzMutations`: random sequences of DOM operations against a
     slice-of-children reference model, with `checkTree` after every
     step and mutation records compared with the model's diff.
5. **Complexity tests** count node visits, not time, so they are
   stable on a loaded box:
   - an `Item(0..Len-1)` loop is O(n);
   - `GetElementByID` with a unique id is O(1);
   - a hover change on a leaf under the oracle restyles only the
     affected elements;
   - 10,000 nested elements (above `MaxDepth`) parse, render-walk and
     tear down without recursion.
6. **GC test**:
   - a node with a fake wrapper that is unreachable from either side is
     collected (`weak.Pointer` probe after `runtime.GC`);
   - a node kept alive keeps its wrapper (expando survival);
   - an observer held while its target is detached lets the target go.

## 13. Risks

1. **Tokenizer suspension and the tree-builder refactor** in web/html,
   which has 2,415 and 1,486 lines that pass all suites today. The
   mitigations: the html5lib suites run before and after, the
   byte-at-a-time differential in section 12, and the Stage 1 bridge,
   which doesn't depend on it.
2. **Invalidation without cascade dependencies** is correct but slow.
   Stage 1 hover performance depends on the `Cascade.Dependencies`
   proposal.
3. **Whole-subtree restyle**, because Styles point at their parent.
   Large `:hover` containers are costly until the cascade can re-parent
   a Style or diff inherited values (later proposal).
4. **UTF-16 offsets over WTF-8 storage.** Offset conversion is O(n) per
   call on non-ASCII text. A cached length and an ASCII fast path cover
   the common case; ranges will need a per-node offset cache.
5. **Memory per node**, about 128 bytes of header. At 2M nodes that is
   about 270 MB before attributes. If profiles demand it, rare data can
   absorb more fields.
6. **GC cycles with finalizers.** One finalizer on a wrapper or node
   turns the cycle into a leak. This is documented, and the GC test
   catches it.
7. **Cross-sketch drift** on names (section 11, Q2-Q5).
8. **Spec churn**: `moveBefore`, custom element registries per scope,
   and `selectedcontent` are recent changes. The hook points follow
   the current text.

## 14. Open questions

1. **Sink in web/html (generic `TreeBuilder[H]`), or keep converting?**
   Recommend the sink, as proposed in section 5. Ship the `FromHTML`
   bridge first, so web/layout can start on real pages before the
   refactor.
2. **Wrapper slot.** Settled with sketch/js-engine (via the
   coordinator): `ScriptWrapper() any` and `SetScriptWrapper(any)`,
   set once, panicking on a conflicting second set, kept across
   adoption. Open only if js-engine wants a leaf package type instead
   of `any`. Recommend `any`: there is nothing to share but the two
   methods.
3. **Display-list keys** (sketch/displaylist). Assumption:
   `HitTag(node.NodeID())`, and chunk keys derived from NodeID plus
   the paint phase. Recommend the displaylist sketch documents that the
   tag is a `dom.NodeID` and that 0 means "no node".
4. **Origin on Document** (sketch/fetch-origin). Assumption:
   `DocumentConfig.Origin origin.Origin` and `Document.Origin()`, added
   when web/origin merges. The zero Origin fails closed. Recommend
   adding them in the same PR that merges web/origin, or in web/dom's
   first code PR, whichever comes later.
5. **Who stores computed styles and runs the restyle walk?** The
   assumption for sketch/web-layout is that web/dom does
   (`Element.Style`, `Document.UpdateStyle` with a `Changed` callback),
   and layout computes pseudo-element styles and reads `RenderData`.
   Recommend web/dom, because the dirty bits and state flags live here.
   The web/layout branch was not pushed at the time of writing, so this
   needs confirming.
6. **Add `cascade.Dependencies`** (section 7)? Recommend yes, before
   Stage 1 ships hover. It is small and add-only.
7. **Selector fast paths** (`HasClass`, `ElementID`, an Element-generic
   `HTMLPseudoClass`)? Recommend yes, add-only, in the same review as
   Q6.
8. **Class index?** Recommend no. Cached class lists plus cached
   collections are what browsers do. Revisit if profiles show
   `getElementsByClassName` on huge documents.
9. **WTF-8 helpers.** Recommend a new leaf package `text/wtf8`
   (add-only), used by web/dom and, in future, by script/js. `ast`
   keeps its functions as thin wrappers. Meanwhile web/dom has private
   copies.
10. **JS exception for `ErrQuotaExceeded`.** Recommend
    `QuotaExceededError` (a DOMException in current WebIDL). For parser
    clamping, no exception: a console warning through the HTML layer.
11. **Parallel style later** (a frozen, read-only DOM phase)? Recommend
    deferring it until single-threaded profiles exist. Nothing in this
    API precludes it.
12. **Default limits.** Are 512, 1024, 2M and 64k the right numbers?
    Recommend these, matching Blink's depth bound, with a per-document
    override through `DocumentConfig.Limits` for niton's settings.
13. **Agent type location.** `dom.Agent` is minimal (microtask hook and
    pending observers). web/eventloop (be/sketch-eventloop) imports
    neither web/dom nor the engine. Recommend that the browser glue
    owns one `dom.Agent` per `eventloop.Loop` and wires
    `QueueMicrotask`, and that neither package imports the other.
