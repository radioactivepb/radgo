# Windows screen-reader support: a UI Automation provider in pure Go

Design for radui issue #51. Status: design only, nothing built. Written
2026-12-12 against main 02f5569 and the pending API of radui #5
(`origin/feat/5-a11y-open-ctx`, `a11y.Open(ctx, *Options)`).

Today `a11y.Open` returns `ErrUnsupported` on Windows (`open_other.go`), so
Narrator and NVDA read nothing in a radui window. This document says how to
serve the same `a11y.Tree` that AT-SPI and NSAccessibility already get
through Microsoft UI Automation (UIA), with COM objects written in Go:
vtables made of `syscall.NewCallback` thunks, no cgo.

How sure each statement is:

- **Checked** in this sitting: the repository code named, the Go runtime's
  callback rules (`runtime/syscall_windows.go` of go1.26.12), and the
  Microsoft pages and interface definitions cited (interface IDs, method
  order and enum values were read from a published IDL of
  `uiautomationcore`, see section 15).
- **Not checked**: anything that needs a Windows machine. No Windows code
  was run. Section 12 lists what the first run on real Windows must
  answer; the design names a fallback for each.
- Numeric identifiers in the tables that were written from memory are
  marked "(from memory)". The implementing slice pins every identifier in
  a test against the Windows SDK headers.

## 1. Summary of the decisions

1. **Hook:** the window package's window procedure passes `WM_GETOBJECT`
   and `WM_DESTROY` to a hook in a new internal package. `a11y` registers
   the hook. No exported API changes (section 3).
2. **HWND:** `Options.Native(win)` already returns the HWND on Windows
   (`window.Window.Native`), and widget already passes it on every
   platform. Only doc comments change.
3. **Threading:** providers are free-threaded. They answer on whatever
   thread UIA calls them, from an immutable snapshot of the latest tree.
   `ProviderOptions_UseComThreading` is not set. Nothing is marshalled to
   the UI thread (section 9).
4. **Events** are raised from one adapter thread, never from the app's
   goroutine and never with a lock held.
5. **Calling convention:** three methods take `double` or small-struct
   arguments that Go callbacks cannot receive on amd64 and arm64. Two
   small Go assembly trampolines per 64-bit architecture fix that
   (section 10). Go assembly is not cgo; radlib's `sys/ffi` already ships
   `.s` files.
6. **Scope cut:** the Scroll pattern is not served, because `a11y.Node`
   carries no scroll position (section 6.3). Everything else in the task
   is in scope.
7. **Marking:** the Windows adapter is Experimental in the package doc and
   release notes until the hand tests in section 13 pass.

## 2. What exists and what the Windows adapter must match

`a11y.go` defines the model: a `Tree` per window (`Root`, `Nodes` by ID,
`Focus`, and optionally `Prev`/`Changed`/`Removed` for incremental
updates), 41 roles, 23 state flags, 7 actions, `Value`, `Text` with
`TextLine` geometry, and `Request` going back to the app. A tree is
immutable once given to `Update`.

| | Linux (`atspi_linux.go`) | macOS (`nsax_darwin.go`) | Windows (this design) |
|---|---|---|---|
| Who asks | AT over D-Bus, any time | AppKit, without calling Go | UIA core, by COM calls on its own threads |
| Answers come from | latest tree, under `a.mu`, on the adapter's reader goroutine | properties pushed onto AppKit objects in `Update` | latest tree, under `a.mu`, on UIA's calling thread |
| Updates | `Update` swaps the tree, then `diff` emits signals | `Update` reapplies properties and posts notifications | `Update` swaps the tree and queues an event plan |
| `Update`/`Close` goroutine | any | main thread | any one goroutine at a time (the UI goroutine in widget) |
| `OnRequest`/`OnActive` | adapter goroutine | main thread | adapter goroutine |
| `Active()` | registry status or queried | VoiceOver running | a client asked for a provider, or `UiaClientsAreListening` |
| `Options.Native` | ignored | NSView, required | HWND, required |

`widget` (on the #5 branch, `widget/accessconn.go`) opens the adapter,
gives each root a window number, answers `Native` with
`window.Window.Native()` on every platform, posts `OnRequest`/`OnActive` to
the app queue, and sends a tree only while `Active()` is true. That last
point matters on Windows: the first `WM_GETOBJECT` arrives **before** any
tree has been sent (section 3.3).

The Windows backend (`window/win32_windows.go`, `uithread.go`) runs every
Win32 call on one UI thread per App. The app's goroutine and the UI thread
never run at the same time. The UI thread dispatches messages only while
the app waits in `Poll`, or from inside a Win32 call that pumps sent
messages. App code never runs on the UI thread.

## 3. Hooking the provider into the window

### 3.1 The mechanism

UIA asks a window for its provider by sending `WM_GETOBJECT` with `lParam`
equal to `UiaRootObjectId` (-25). The window procedure answers with
`UiaReturnRawElementProvider(hwnd, wParam, lParam, provider)` and returns
its result. Microsoft's sample compares after a cast to 32 bits:
`static_cast<long>(lParam) == static_cast<long>(UiaRootObjectId)`; in Go,
`int32(lp) == -25`. On 64-bit Windows the upper half of `lParam` is not
reliable, so the cast is required.

- WM_GETOBJECT: https://learn.microsoft.com/en-us/windows/win32/winauto/wm-getobject
- How to expose a server-side provider (the sample): https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-howto-expose-serverside-uiautomation-provider
- UiaReturnRawElementProvider: https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiareturnrawelementprovider

When the window is destroyed, the same page asks for
`UiaReturnRawElementProvider(hwnd, 0, 0, NULL)` from the `WM_DESTROY`
handler, so that UIA drops its map of providers that raised events for
that window.

### 3.2 How `a11y` sees the message: an internal hook (recommended)

New package `internal/winhook` (name open), built on every platform so its
test runs on Linux:

```go
// Hook is called by package window, on the window's UI thread, for
// WM_GETOBJECT and WM_DESTROY of a top-level window. handled false
// means the window procedure carries on as if there were no hook.
type Hook func(hwnd uintptr, msg uint32, wp, lp uintptr) (result uintptr, handled bool)

func Set(h Hook) (remove func()) // atomic; one hook per process
func Call(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool)
```

`window.globalProc` gets about six lines: for `WM_GETOBJECT`, call
`winhook.Call` first and return its result if handled; for `WM_DESTROY`,
call it and ignore the result. The window package calls the hook only for
top-level windows, not for the message-only window and not for native
popups (`desk/win-popups`), which have no tree of their own (section 14,
risk 4).

Why this and not the alternatives:

- **Subclassing the HWND from `a11y`** (`SetWindowLongPtr` with
  `GWLP_WNDPROC`,
  https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setwindowlongptrw)
  needs no change in `window` and would work for any HWND. Rejected as the
  default: `a11y` learns a window's HWND only at its first `Update`, and
  widget sends no tree until `Active()` is true, so the first
  `WM_GETOBJECT` would go unanswered; it replaces the procedure from
  another thread while messages are being dispatched; and undoing it in
  `Close` is order-sensitive if anything else subclassed later. It stays
  the fallback if the lead does not want `window` touched.
- **An exported hook on `window.Window`** would be an exported API change
  for a need that only `a11y` has.

Consequence, stated so nobody is surprised: the Windows adapter serves
windows made by package `window` only. That is the documented use of
`a11y` ("when the app draws its own interface with package window and
gfx").

### 3.3 What the hook does

State is process-wide, keyed by HWND, because a window can be asked before
any adapter knows it: `roots map[HWND]*root`, under one mutex.

On `WM_GETOBJECT` with `int32(lp) == UiaRootObjectId`:

1. Find or create the root provider for the HWND. A root with no tree yet
   answers as an empty window (no children) and is "pending".
2. Mark the adapter active and queue `OnActive(true)` for the adapter
   goroutine. The hook never calls app code: it runs on the UI thread.
3. Return `UiaReturnRawElementProvider(hwnd, wp, lp, root)`, handled.

Any other `lParam` is not handled, so `DefWindowProc` gives the default
MSAA answer. (The Remarks of `UiaReturnRawElementProvider` say to pass the
parameters on "without filtering", which suggests UIA can also answer MSAA
requests from a UIA provider. The sample filters. Start with the sample's
behaviour; try unfiltered forwarding in the first hand test and record
the result in DECISIONS.md.)

On `WM_DESTROY`: call `UiaReturnRawElementProvider(hwnd, 0, 0, 0)`, mark
the root dead (every method then returns `UIA_E_ELEMENTNOTAVAILABLE`), and
remove it from `roots`. Provider disconnection happens on the adapter
thread (section 8.4), not here, because it can block.

`Update(win, t)` calls `Options.Native(win)` (as on macOS), finds or
creates the root for that HWND, binds it to `(adapter, win)`, and swaps
the tree. A pending root that gets its first tree raises
`StructureChangeType_ChildrenInvalidated` on itself, so a client that
already walked the empty window walks it again.

`Active()` is true when a root was asked for since `Open`, or
`UiaClientsAreListening()` is true
(https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaclientsarelistening),
or `RADUI_A11Y` forces it, as on the other platforms.

`Open(ctx, opt)`: returns the `cancelled(ctx)` error if ctx is done;
returns an error wrapping `ErrUnsupported` if `opt.Native` is nil (same
rule as macOS) or `UIAutomationCore.dll` or a required export is missing
(`win32.DLL.Find`); otherwise builds the vtables once (`sync.Once`), sets
the hook, starts the adapter thread. Nothing in `Open` blocks, so ctx only
needs the entry check.

## 4. COM interfaces to implement

Every interface derives from `IUnknown`
(https://learn.microsoft.com/en-us/windows/win32/api/unknwn/nn-unknwn-iunknown),
so each vtable starts with `QueryInterface`, `AddRef`, `Release`. Method
order below is vtable order and was read from the IDL. Overview of the
provider side:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-serversideprovider

### 4.1 Element interfaces (every exposed node)

| Interface, IID | Methods in vtable order | Doc |
|---|---|---|
| `IRawElementProviderSimple` `d6dd68d1-86fd-4332-8666-9abedea2d24c` | `get_ProviderOptions(ProviderOptions*)`, `GetPatternProvider(PATTERNID, IUnknown**)`, `GetPropertyValue(PROPERTYID, VARIANT*)`, `get_HostRawElementProvider(IRawElementProviderSimple**)` | https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-irawelementprovidersimple |
| `IRawElementProviderFragment` `f7063da8-8359-439c-9297-bbc5299a7d87` | `Navigate(NavigateDirection, IRawElementProviderFragment**)`, `GetRuntimeId(SAFEARRAY**)`, `get_BoundingRectangle(UiaRect*)`, `GetEmbeddedFragmentRoots(SAFEARRAY**)`, `SetFocus()`, `get_FragmentRoot(IRawElementProviderFragmentRoot**)` | https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-irawelementproviderfragment |
| `IRawElementProviderFragmentRoot` (root only) `620ce2a5-ab8f-40a9-86cb-de3c75599b58` | `ElementProviderFromPoint(double x, double y, IRawElementProviderFragment**)`, `GetFocus(IRawElementProviderFragment**)` | https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-irawelementproviderfragmentroot |

Behaviour:

- `get_ProviderOptions`: `ProviderOptions_ServerSideProvider` (0x2) only.
  Enum: https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-provideroptions
  Not `ProviderOwnsSetFocus`: UIA should give Win32 focus to the window
  before it calls `SetFocus`. Not `UseClientCoordinates`: the page gives
  one line for it and no minimum version, so bounds are computed in screen
  coordinates (section 5.3).
- `get_HostRawElementProvider`: the root returns
  `UiaHostProviderFromHwnd(hwnd)`
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiahostproviderfromhwnd);
  every other element returns NULL, as the provider overview requires.
  The host provider supplies the window's own properties and the
  navigation to and from the window.
- `Navigate`
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-navigatedirection:
  Parent 0, NextSibling 1, PreviousSibling 2, FirstChild 3, LastChild 4):
  answered from the snapshot's parent map and child lists. The root
  returns NULL for Parent and both siblings. `RoleNone` nodes are not
  exposed: their children take their place in the parent's child list, in
  order (one shared `exposedChildren` helper, also used by events).
  Children whose ID is missing from `Nodes` are skipped, as on Linux.
- `GetRuntimeId`: NULL for the root; `{UiaAppendRuntimeId (3), high 32
  bits of Node.ID, low 32 bits}` for others. Widget IDs use all 64 bits,
  so two ints are needed.
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nf-uiautomationcore-irawelementproviderfragment-getruntimeid
- `get_BoundingRectangle`: screen rectangle in physical pixels
  (`UiaRect`, four doubles, through the out pointer:
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ns-uiautomationcore-uiarect).
- `GetEmbeddedFragmentRoots`: NULL.
- `SetFocus`: queue `Request{Kind: DoAction, Action: Focus}` if the node
  is `Focusable` and not `Disabled`.
- `get_FragmentRoot`: the window's root.
- `ElementProviderFromPoint`: convert the screen point to logical window
  coordinates and return the deepest exposed node containing it, or NULL
  for the root itself. Reuse the hit-testing rule of
  `atspi_linux.go` (`hit`), moved to an untagged file.
- `GetFocus`: the provider of `Tree.Focus`, or NULL.
- A node that is gone from the latest tree: every method returns
  `UIA_E_ELEMENTNOTAVAILABLE` (0x80040201). Error codes:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-error-codes

`IRawElementProviderAdviseEvents` is not implemented;
`UiaClientsAreListening` is the documented alternative for deciding
whether to raise events.

### 4.2 Control patterns

`GetPatternProvider(id)` returns the element's own interface pointer for a
supported pattern and NULL (with `S_OK`) otherwise. Pattern IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-controlpattern-ids

| Pattern (ID) | Interface, IID | Methods in vtable order | Served when | Maps to |
|---|---|---|---|---|
| Invoke (10000) | `IInvokeProvider` `54fcb24b-e18e-47a2-b4d3-eccbe77599a2` | `Invoke()` | node offers `Click` and the role is not served by Toggle or SelectionItem instead (see 6.1) | `DoAction Click`. Returns at once, as the method's contract requires. |
| Toggle (10015) | `IToggleProvider` `56d00bd0-c4f4-433c-a836-1a52a57e0892` | `Toggle()`, `get_ToggleState(ToggleState*)` | `Checkable`, or role CheckBox, CheckMenuItem, ToggleButton | `DoAction Click`; state On for `Checked` or `Pressed`, Indeterminate for `Mixed`, else Off |
| Value (10002) | `IValueProvider` `c7935180-6fb3-4201-b174-7df73adbf64a` | `SetValue(LPCWSTR)`, `get_Value(BSTR*)`, `get_IsReadOnly(BOOL*)` | `Text != nil` (not Password) | `SetText`; value is `Text.Value`; read-only unless `Editable` and not `ReadOnly` |
| RangeValue (10003) | `IRangeValueProvider` `36dc7aef-33e6-4691-afe1-2be7274b3d33` | `SetValue(double)`, `get_Value(double*)`, `get_IsReadOnly(BOOL*)`, `get_Maximum(double*)`, `get_Minimum(double*)`, `get_LargeChange(double*)`, `get_SmallChange(double*)` | `Value != nil` and not `Busy` | `SetValue`; SmallChange is `Step`, LargeChange is `max(Step, (Max-Min)/10)`; read-only for ProgressBar or `ReadOnly` or `Disabled` |
| ExpandCollapse (10005) | `IExpandCollapseProvider` `d847d3a5-cab0-4a98-8c32-ecb45c59ad24` | `Expand()`, `Collapse()`, `get_ExpandCollapseState(ExpandCollapseState*)` | `Expandable` or `Expanded` or `HasPopup` | `DoAction Expand`/`Collapse` when offered; else `Click` when the state must flip (expander header, combo box, color button); else `ShowMenu` for `HasPopup` |
| SelectionItem (10010) | `ISelectionItemProvider` `2acad808-b2d4-452d-a407-91ff1ad167b2` | `Select()`, `AddToSelection()`, `RemoveFromSelection()`, `get_IsSelected(BOOL*)`, `get_SelectionContainer(IRawElementProviderSimple**)` | `Selectable`, or role RadioButton, Tab | `Select`: `DoAction Click` when not selected. `AddToSelection`/`RemoveFromSelection`: `Click` when the state differs and the container is `MultiSelect`, else `UIA_E_INVALIDOPERATION`. Radio: selected is `Checked`. Container: nearest ancestor that serves Selection. |
| Selection (10001) | `ISelectionProvider` `fb8b03af-3bdf-48d4-bd36-1a65793be168` | `GetSelection(SAFEARRAY**)`, `get_CanSelectMultiple(BOOL*)`, `get_IsSelectionRequired(BOOL*)` | role List, Tree, TabList, Table | selected descendants that name this node as container; `MultiSelect`; required is true for TabList only |
| Text (10014) | `ITextProvider` `3589c92c-63f3-4367-99bb-ada653b77cf2` | `GetSelection(SAFEARRAY**)`, `GetVisibleRanges(SAFEARRAY**)`, `RangeFromChild(IRawElementProviderSimple*, ITextRangeProvider**)`, `RangeFromPoint(UiaPoint, ITextRangeProvider**)`, `get_DocumentRange(ITextRangeProvider**)`, `get_SupportedTextSelection(SupportedTextSelection*)` | `Text != nil` (not Password) | section 4.3 |
| Scroll (10004) | `IScrollProvider` | | **not served**, section 6.3 | |

Interface pages:
[IInvokeProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-iinvokeprovider),
[IToggleProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-itoggleprovider),
[IValueProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-ivalueprovider),
[IRangeValueProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-irangevalueprovider),
[IExpandCollapseProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-iexpandcollapseprovider),
[ISelectionItemProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-iselectionitemprovider),
[ISelectionProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-iselectionprovider),
[ITextProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-itextprovider),
[ITextRangeProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-itextrangeprovider),
[IScrollProvider](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nn-uiautomationcore-iscrollprovider).
Enums:
[ToggleState](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-togglestate) (Off 0, On 1, Indeterminate 2),
[ExpandCollapseState](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-expandcollapsestate) (Collapsed 0, Expanded 1, PartiallyExpanded 2, LeafNode 3),
[SupportedTextSelection](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-supportedtextselection) (None 0, Single 1, Multiple 2).

Every action method checks `Disabled` first and returns
`UIA_E_ELEMENTNOTENABLED` (0x80040200). Action methods queue a `Request`
for the adapter goroutine and return `S_OK` without waiting for the app.
The resulting state change reaches UIA as an event after the app's next
`Update`.

Tables (`IGridProvider`, `ITableProvider`, `IGridItemProvider`,
`ITableItemProvider`) are a separate, later slice (section 13, slice 9).
Until then a table reads as nested items, which is navigable but does not
announce row and column positions.

### 4.3 Text, minimal

`ITextProvider`:

- `get_DocumentRange`: range `[0, len)`.
- `GetSelection`: one range, `[SelStart, SelEnd)`, degenerate at the caret
  when nothing is selected.
- `GetVisibleRanges`: the document range (the model does not say which
  lines are clipped).
- `RangeFromChild`: `E_INVALIDARG` (text nodes have no embedded children).
- `RangeFromPoint`: degenerate range at the offset nearest the point
  (`offsetAt` from `atspi_linux.go`), or the document start when `Lines`
  is empty.
- `get_SupportedTextSelection`: Single.

`ITextRangeProvider` (IID `5347ad7b-c355-46f8-aff5-909033582f63`, from
memory; 18 methods, order from memory and to be pinned from the SDK
header: `Clone`, `Compare`, `CompareEndpoints`, `ExpandToEnclosingUnit`,
`FindAttribute`, `FindText`, `GetAttributeValue`, `GetBoundingRectangles`,
`GetEnclosingElement`, `GetText`, `Move`, `MoveEndpointByUnit`,
`MoveEndpointByRange`, `Select`, `AddToSelection`, `RemoveFromSelection`,
`ScrollIntoView`, `GetChildren`). A range is its own COM object: element
key, start and end in UTF-16 units, its own mutex (ranges are mutable and
callable from several threads). It reads the element's current `Text` on
every call and clamps its offsets, so a range that outlives an edit stays
valid.

- Units
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-textunit:
  Character 0, Format 1, Word 2, Line 3, Paragraph 4, Page 5, Document 6):
  Character (grapheme cluster), Word, Line (from `Text.Lines`; hard line
  breaks when `Lines` is empty), Document. Format falls to Word, Paragraph
  to Line when there is no paragraph notion, Page to Document, as the
  text-pattern guide asks ("next largest unit supported"):
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-implementingtextandtextrange
- `GetText(max)`, `GetBoundingRectangles` (one rectangle per visual line
  touched, from `TextLine.Bounds` and `X`; empty array when `Lines` is
  empty), `GetEnclosingElement`, `Clone`, `Compare`, `CompareEndpoints`,
  `ExpandToEnclosingUnit`, `Move`, `MoveEndpointByUnit`,
  `MoveEndpointByRange`: implemented.
- `Select`: `Request{Kind: SetSelection}` with byte offsets.
- `FindAttribute`, `FindText`: NULL range with `S_OK` (not found).
- `GetAttributeValue`: the not-supported value from
  `UiaGetReservedNotSupportedValue`
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiagetreservednotsupportedvalue).
- `AddToSelection`, `RemoveFromSelection`: `UIA_E_INVALIDOPERATION`.
  `ScrollIntoView`: `S_OK`, no effect. `GetChildren`: empty array.

Offsets: the model counts bytes of UTF-8; UIA counts UTF-16 units. One
conversion pair, tested with surrogate pairs and offsets inside a
character (round down), shared with `utf16Len` in `nsax_darwin.go` once
that moves to an untagged file.

`ITextProvider2::GetCaretRange` would let Narrator find the caret without
`GetSelection`. Left out of the minimal set; add it if the hand test shows
Narrator's caret tracking needs it.

## 5. Properties

### 5.1 Role to control type, for every role

Control type IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-controltype-ids
(IDs from memory; each control type's expected patterns:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supportinguiautocontroltypes).

| Role | Control type (ID) | Patterns and extra properties |
|---|---|---|
| `RoleNone` | not exposed | children take its place |
| `RoleWindow` | Window (50032) | the root: host provider adds the Window pattern and window properties |
| `RoleGroup` | Group (50026) | |
| `RoleLabel` | Text (50020) | |
| `RoleHeading` | Text (50020) | `HeadingLevel` from `Level` |
| `RoleButton` | Button (50000) | Invoke; ExpandCollapse when `Expandable`/`HasPopup` |
| `RoleToggleButton` | Button (50000) | Toggle (`Pressed`) |
| `RoleCheckBox` | CheckBox (50002) | Toggle |
| `RoleRadioButton` | RadioButton (50013) | SelectionItem |
| `RoleTextField` | Edit (50004) | Value, Text |
| `RoleTextArea` | Edit (50004) | Value, Text. Edit, not Document, so that NVDA treats it as a field to type in; confirm in the hand test |
| `RolePassword` | Edit (50004) | `IsPassword` true; no Value, no Text (the model never carries the content) |
| `RoleSlider` | Slider (50015) | RangeValue, `Orientation` |
| `RoleProgressBar` | ProgressBar (50012) | RangeValue read-only; none when `Busy` (indeterminate) |
| `RoleList` | List (50008) | Selection |
| `RoleListItem` | ListItem (50007) | SelectionItem when `Selectable`, else Invoke |
| `RoleTree` | Tree (50023) | Selection |
| `RoleTreeItem` | TreeItem (50024) | ExpandCollapse (LeafNode when neither `Expandable` nor `Expanded`), SelectionItem, `Level` |
| `RoleTabList` | Tab (50018) | Selection |
| `RoleTab` | TabItem (50019) | SelectionItem |
| `RoleTabPanel` | Pane (50033) | |
| `RoleMenuBar` | MenuBar (50010) | |
| `RoleMenu` | Menu (50009) | |
| `RoleMenuItem` | MenuItem (50011) | Invoke; ExpandCollapse when it opens a submenu |
| `RoleCheckMenuItem` | MenuItem (50011) | Toggle |
| `RoleSeparator` | Separator (50038) | `Orientation` |
| `RoleDialog` | Window (50032) | `IsDialog` true |
| `RoleAlert` | Group (50026) | `LiveSetting` Assertive; announced by event (section 7) |
| `RoleComboBox` | ComboBox (50003) | ExpandCollapse; Value when it has `Text` |
| `RoleScrollView` | Pane (50033) | no Scroll pattern (section 6.3) |
| `RoleImage` | Image (50006) | |
| `RoleTooltip` | ToolTip (50022) | |
| `RoleStatusBar` | StatusBar (50017) | |
| `RoleLink` | Hyperlink (50005) | Invoke |
| `RoleTable` | Table (50036) | Selection; Grid and Table in slice 9 |
| `RoleTableRow` | DataItem (50029) | SelectionItem when `Selectable` |
| `RoleTableCell` | DataItem (50029) | GridItem and TableItem in slice 9 |
| `RoleColumnHeader` | HeaderItem (50035) | Invoke when it offers `Click` (sort) |
| `RoleSpinButton` | Spinner (50016) | RangeValue |
| `RoleSplitPane` | Separator (50038) | RangeValue when it has `Value`; `LocalizedControlType` "splitter" |
| `RoleToolBar` | ToolBar (50021) | |
| `RoleTerminal` (pending on `origin/feat/a11y-role-terminal`, not merged) | Edit (50004) | Value read-only, Text; like `RoleTextArea`. Add the row when that branch merges |
| unknown future role | Custom (50025) | a test fails when a role has no row, so a new role cannot be forgotten |

The table rows (Row, Cell, ColumnHeader), Alert and SplitPane are
judgment calls with no single documented answer. They are the first
things to adjust from what Narrator and NVDA actually say.

### 5.2 Property IDs served by `GetPropertyValue`

Any other ID returns `VT_EMPTY` with `S_OK`, which tells UIA to use its
default or ask the host provider. Element property IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-automation-element-propids
(IDs from memory).

| Property (ID) | VARIANT type | Source |
|---|---|---|
| `UIA_ControlTypePropertyId` (30003) | `VT_I4` | role table |
| `UIA_NamePropertyId` (30005) | `VT_BSTR` | `Node.Name` |
| `UIA_HelpTextPropertyId` (30013) | `VT_BSTR` | `Node.Description`; `VT_EMPTY` when empty |
| `UIA_IsEnabledPropertyId` (30010) | `VT_BOOL` | not `Disabled` |
| `UIA_IsKeyboardFocusablePropertyId` (30009) | `VT_BOOL` | `Focusable` and not `Disabled` |
| `UIA_HasKeyboardFocusPropertyId` (30008) | `VT_BOOL` | `Tree.Focus == ID` and the window is `Active` |
| `UIA_IsOffscreenPropertyId` (30022) | `VT_BOOL` | `Offscreen` |
| `UIA_IsPasswordPropertyId` (30019) | `VT_BOOL` | `RolePassword` |
| `UIA_OrientationPropertyId` (30023) | `VT_I4` | `Horizontal` 1, `Vertical` 2, else `VT_EMPTY` |
| `UIA_IsControlElementPropertyId` (30016), `UIA_IsContentElementPropertyId` (30017) | `VT_BOOL` | true, except false for a `RoleGroup` with no name |
| `UIA_AutomationIdPropertyId` (30011) | `VT_BSTR` | the node ID in decimal, stable across trees; what automated tests look elements up by |
| `UIA_FrameworkIdPropertyId` (30024) | `VT_BSTR` | `Options.Toolkit` ("radui") |
| `UIA_LocalizedControlTypePropertyId` (30004) | `VT_BSTR` | only where the table gives one |
| `UIA_HeadingLevelPropertyId` (30173) | `VT_I4` | `HeadingLevel1` (80051) + `Level` - 1, clamped to 1..9: https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-heading-level-identifiers |
| `UIA_LevelPropertyId` (30154) | `VT_I4` | tree item `Level` |
| `UIA_IsDialogPropertyId` (30174) | `VT_BOOL` | `RoleDialog` |
| `UIA_LiveSettingPropertyId` (30135) | `VT_I4` | Assertive (2) for `RoleAlert`: https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-livesetting |

The root also gets its `Name` from the tree (the window title as the app
gave it); everything else about the window (class name, process ID,
native window handle, the Window pattern) comes from the host provider.
The provider overview lists what the host supplies.

Pattern properties (`ToggleToggleState`, `ValueValue`, `RangeValueValue`,
`ExpandCollapseExpandCollapseState`, `SelectionItemIsSelected` and so on,
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-control-pattern-propids)
are not answered by `GetPropertyValue`: UIA reads them through the
pattern interface. They only appear in this design as IDs of
property-changed events.

States with no UIA property in this design: `Multiline`, `Modal` (would
need `IWindowProvider` on a non-window element), `Default`, `Active` (the
host knows). Listed so the gap is deliberate.

### 5.3 Geometry

`Node.Bounds` is in logical pixels of the window's content area. UIA wants
physical screen pixels. For a rectangle `r`:

```
scale  = GetDpiForWindow(hwnd) / 96        // what window uses for w.scale
origin = ClientToScreen(hwnd, {0, 0})
left   = origin.X + r.X*scale, top = origin.Y + r.Y*scale
width  = r.W*scale,            height = r.H*scale
```

Both calls are safe from any thread and are made per request, so a moved
or rescaled window needs no bookkeeping.
https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-getdpiforwindow
https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-clienttoscreen
The process is per-monitor DPI aware v2 (`win32_windows.go` line 142), so
these are real pixels. The inverse is used for
`ElementProviderFromPoint` and `RangeFromPoint`. The root's rectangle is
the window node's `Bounds` through the same formula.

## 6. Requests, and what is not served

### 6.1 One primary pattern per role for `Click`

UIA clients pick the pattern by control type. `Click` is offered through
exactly one of Toggle (checkable roles), SelectionItem (selectable roles,
radio buttons, tabs), ExpandCollapse-only (never: an expander header also
gets Invoke, because Narrator presses it), or Invoke (everything else
that offers `Click`). The rule lives in one function, `patternsOf(n)`,
table-tested for every role and the state combinations widget produces.

### 6.2 Requests

All requests go through one buffered channel to the adapter goroutine,
which calls `Options.OnRequest`. If the channel is full (the app is not
draining) the COM method returns `UIA_E_TIMEOUT` (0x80131505, from
memory) rather than blocking a UIA thread. `Increment` and `Decrement`
have no UIA pattern of their own: `RangeValue.SetValue` covers them, and
widget's sliders already handle `SetValue`.

### 6.3 Scroll: not served, and why

`IScrollProvider` reports scroll percent and view size on both axes and
scrolls by amount or to a percent. `a11y.Node` has no scroll position, no
extent and no scroll action, and neither existing adapter serves
scrolling. Serving it would need new exported fields on `Node` and a new
`RequestKind`, which is an exported API change (additive). That is a
question for the lead (section 14, question 3), not part of #51. Without
it a screen-reader user still scrolls by moving focus, which widget
already scrolls into view. `IScrollItemProvider` is left out for the same
reason.

## 7. Events

Events are raised only while `UiaClientsAreListening()` is true, checked
once per `Update`. Guide:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-eventsforproviders
Event IDs: https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-event-ids
(IDs from memory).

Functions:

- `UiaRaiseAutomationEvent(provider, eventId)`
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraiseautomationevent
- `UiaRaiseAutomationPropertyChangedEvent(provider, propertyId, VARIANT old, VARIANT new)`
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraiseautomationpropertychangedevent
- `UiaRaiseStructureChangedEvent(provider, StructureChangeType, int *runtimeId, int len)`
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraisestructurechangedevent
  with https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-structurechangetype
  (ChildAdded 0, ChildRemoved 1, ChildrenInvalidated 2, ChildrenBulkAdded
  3, ChildrenBulkRemoved 4, ChildrenReordered 5)
- `UiaRaiseNotificationEvent(provider, kind, processing, BSTR text, BSTR activityId)`,
  Windows 10 1709 and later, looked up with `Find` and skipped when
  missing
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraisenotificationevent

`Update` computes the same diff as `atspi_linux.go` (`diff`): over
`Changed` when the tree was made from the previous one (`Prev`), over all
nodes otherwise. The diff produces a list of plain event records; the
adapter thread turns records into calls. The diff function is pure and
lives in an untagged file, so it is tested on Linux.

| Change between trees | UIA event |
|---|---|
| first tree of a window, or its root was pending | StructureChanged `ChildrenInvalidated` on the root |
| `Tree.Focus` changed | `UIA_AutomationFocusChangedEventId` (20005) on the new focus; raised last, as on Linux |
| `Name` | property changed, `UIA_NamePropertyId` |
| `Description` | property changed, `UIA_HelpTextPropertyId` |
| `Disabled` | property changed, `UIA_IsEnabledPropertyId` |
| `Offscreen` | property changed, `UIA_IsOffscreenPropertyId` |
| `Checked`, `Mixed`, `Pressed` | property changed, `UIA_ToggleToggleStatePropertyId` (30086) |
| `Expanded` | property changed, `UIA_ExpandCollapseExpandCollapseStatePropertyId` (30070) |
| `Selected` (or `Checked` on a radio button) | single-select container: `UIA_SelectionItem_ElementSelectedEventId` (20012) on the newly selected item. Multi-select: `ElementAddedToSelection` (20010) / `ElementRemovedFromSelection` (20011). More than 20 items changing under one container: one `UIA_Selection_InvalidatedEventId` (20013) on the container |
| `Value.Now` | property changed, `UIA_RangeValueValuePropertyId` (30047), `VT_R8` |
| `Text.Value` | property changed, `UIA_ValueValuePropertyId` (30045), and `UIA_Text_TextChangedEventId` (20015) |
| `Text.Caret`, `SelStart`, `SelEnd` | `UIA_Text_TextSelectionChangedEventId` (20014) |
| one child added under a parent | StructureChanged `ChildAdded` on the child |
| one child removed | StructureChanged `ChildRemoved` on the parent, with the child's runtime ID |
| several children added, removed or reordered under one parent | one StructureChanged `ChildrenInvalidated` on the parent |
| a `RoleAlert` appears (not `Offscreen`) | `UiaRaiseNotificationEvent` with its name (kind Other, processing All, activity ID "radui.alert"); where that export is missing, `UIA_LiveRegionChangedEventId` (20024) |
| a `RoleTooltip` appears | `UIA_ToolTipOpenedEventId` (20000) |
| a `RoleMenu` appears / disappears | `UIA_MenuOpenedEventId` (20003) on it / `UIA_MenuClosedEventId` (20007) on the root |
| window `Active` flag | nothing: the host provider reports window activation |
| `Remove(win)` | providers disconnected (section 8.4) |

Enums for the notification:
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-notificationkind
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-notificationprocessing

Bounding the work: the event queue holds at most 256 records per window.
When an update would exceed it, that window's pending records are replaced
by one `ChildrenInvalidated` on the root plus the focus event. A screen
reader re-reads the window, which is correct, and memory stays bounded
when a client is slow.

## 8. COM objects in Go: layout, lifetime, pinning

### 8.1 Layout

A COM interface pointer points at a word that holds the vtable address.
One element exposes several unrelated interfaces, so it needs one such
word per interface:

```go
type iface struct {            // what a COM interface pointer points at
	vtbl  *[maxSlots]uintptr   // must be the first field
	owner *comObject
	which uint8                // index into the interface table
}

type comObject struct {
	ifaces [nIfaces]iface      // one per interface this kind of object can serve
	refs   atomic.Int32
	pin    runtime.Pinner
	impl   any                 // *element or *textRange
}
```

`QueryInterface` compares the IID with the table of the interfaces this
object serves now (the root adds FragmentRoot; patterns depend on the
node), stores `&obj.ifaces[i]` and adds a reference. `IUnknown` maps to
the Simple interface's slot, so COM identity holds. An unknown IID stores
NULL and returns `E_NOINTERFACE`.

Vtables are package-level arrays filled once with `syscall.NewCallback`
thunks. A thunk is per method slot, not per object: about 75 in total
(three shared `IUnknown` thunks plus one per method), far below the
runtime's limit of 2000 (`runtime/wincallback.go`), and never freed, which
is what makes late calls safe (8.3).

Each thunk receives `this` as a `uintptr`. It is turned back into
`*iface` with `*(**iface)(unsafe.Pointer(&this))`, which `go vet` accepts
(a direct `unsafe.Pointer(this)` is flagged).

### 8.2 Keeping Go memory valid while Windows holds it

Windows holds raw addresses of `comObject`s. The garbage collector does
not see those, and Go does not promise that heap objects never move. So:

- Each object is pinned with `runtime.Pinner` from creation until its
  last `Release` (the module's `go 1.24` allows it; Pinner is Go 1.21).
- Each live object is also in `live map[*comObject]struct{}` under the
  adapter mutex, so it stays reachable. The map doubles as the leak
  counter in tests.
- Vtables are globals; they never move and are never freed.
- Nothing allocated by Go is ever freed by Windows, and the reverse:
  strings and arrays handed to UIA are allocated with OLE Automation's
  allocator (section 11).

### 8.3 Reference counting

- A new object starts with one reference, owned by whoever asked for it.
- The element cache (`map[key]*comObject`, key = window and node ID) owns
  one reference per cached element, so the same node always yields the
  same object, and events have a provider to name.
- Every pointer returned through an out parameter or passed to
  `UiaReturnRawElementProvider` carries its own reference (`AddRef`
  before returning). Pointers passed to `UiaRaise...` are borrowed for the
  call.
- `Release` reaching zero: remove from `live`, unpin. The count is
  atomic; `AddRef`/`Release` take no lock.
- A reference count that would go below zero is a bug in the caller or in
  us: the method returns 0 and does nothing else, and a test hook counts
  it.

After `Close`, or after a node disappears, UIA and its clients may still
hold objects. Those objects stay pinned and valid and answer
`UIA_E_ELEMENTNOTAVAILABLE`. They are freed when the last holder
releases. A call can never land in freed memory, because neither the
object (pinned until zero) nor the vtable (global) goes away first.

### 8.4 Disconnecting

When nodes are removed, a window is removed, or the adapter closes, the
adapter thread calls `UiaDisconnectProvider(provider)` for each cached
element that goes away (Windows 8 and later, looked up with `Find`), then
drops the cache's reference.
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiadisconnectprovider
`UiaDisconnectAllProviders` is **not** used: it acts on every provider in
the process, including ones the app or a second Adapter owns.
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiadisconnectallproviders

`Close` unregisters the hook, queues the disconnects, stops the adapter
thread after it drains (bounded wait of two seconds, then it is
abandoned: a hung client must not hang the app's exit), and is safe to
call twice.

### 8.5 Panics

A Go panic that unwinds through a callback frame into Windows code kills
the process without a usable message. Every thunk therefore recovers,
returns `E_UNEXPECTED`, and hands the panic value and stack to the adapter
goroutine, which panics with it. A bug still stops the program, as any Go
panic does, but with the original stack. This mirrors `uiThread.serve`,
which passes a UI-thread panic to the app's goroutine. Question 5 asks
the lead to confirm.

## 9. Threading

### 9.1 Who calls what, where

| Thread | What runs there |
|---|---|
| App goroutine | `Open`, `Update`, `Remove`, `Close`, `Active`. `Update` swaps the snapshot under the mutex, computes event records, sends them to the adapter thread. It makes no UIA call. |
| Window UI thread | the hook: `WM_GETOBJECT` (calls `UiaReturnRawElementProvider`) and `WM_DESTROY`. Short, no app code, no waiting on the app goroutine. |
| UIA's threads (not created by Go) | every provider method. Reads the snapshot under the mutex, copies what it needs, unlocks, then allocates and writes results. |
| Adapter thread (a goroutine locked to one OS thread) | every `UiaRaise...` and `UiaDisconnectProvider` call. |
| Adapter callback goroutine | `OnRequest`, `OnActive`, re-raised panics. Separate from the adapter thread so a slow UIA call cannot delay a request. |

### 9.2 Why free-threaded and not `ProviderOptions_UseComThreading`

The enum's page says of `UseComThreading`: with it, "STA-based provider
implementations will be called back on their own STA thread, and
therefore do not need extra synchronization". Without it, calls arrive on
threads UIA chooses, and the provider must synchronize.

radui's case for free-threaded:

- The model is already built for it. Trees are immutable; a provider call
  needs one pointer read under a mutex. The Linux adapter works the same
  way.
- The UI thread dispatches messages only while the app waits in `Poll`.
  With COM threading every provider call would wait for that, so a busy
  app would stall the screen reader. Free-threaded calls are answered
  while the app draws.
- COM threading needs the UI thread to be a COM single-threaded apartment
  (`CoInitializeEx`,
  https://learn.microsoft.com/en-us/windows/win32/api/combaseapi/nf-combaseapi-coinitializeex),
  which package window does not set up today.
- Nothing a provider method does needs the UI thread: no Win32 window
  call except `ClientToScreen` and `GetDpiForWindow`, which are safe
  anywhere, and no app code.

The lock rule that makes this safe: **no UIA function is ever called with
the adapter mutex held.** UIA may call back into a provider, on another
thread, while a `UiaRaise...` or `UiaReturnRawElementProvider` call is in
progress; with the mutex held that would deadlock. All such calls happen
after unlock, and the code is laid out so that every provider method is
"lock, copy, unlock, then work".

Fallback, if the first run on Windows shows free-threaded calls
misbehaving: set `UseComThreading` and call `CoInitializeEx` with
`COINIT_APARTMENTTHREADED` from the hook the first time it runs (it runs
on the UI thread). The providers keep their locking, so this is a small
change, not a redesign.

### 9.3 Go specifics

- Callbacks on threads Go did not create are supported on Windows: the
  runtime attaches such a thread for the duration of the callback. The
  window procedure already relies on callbacks while the Go thread is
  inside a system call.
- The adapter thread calls `runtime.LockOSThread` and
  `CoInitializeEx(COINIT_MULTITHREADED)` once, so every event comes from
  one thread with a defined COM state, whatever goroutine `Update` ran
  on. The Microsoft pages read for this design do not say which threads
  may raise events; this arrangement is the conservative reading and is
  item 3 of the first-run checklist.
- `Update` never blocks on UIA: it only appends to a bounded queue.
- `-race` runs of the package tests on Linux cover the snapshot and queue
  logic, which is where the concurrency is.

## 10. Calling-convention traps on 386, amd64 and arm64

COM methods and the `Uia...` functions are `stdcall` on 386 and the one
platform convention on amd64 and arm64.
https://learn.microsoft.com/en-us/cpp/cpp/stdcall
https://learn.microsoft.com/en-us/cpp/build/x64-calling-convention
https://learn.microsoft.com/en-us/cpp/build/arm64-windows-abi-conventions

`syscall.NewCallback` accepts only word-sized, non-float parameters:
`runtime/syscall_windows.go` panics with "argument size is larger than
uintptr" and, off 386, "float arguments not supported" (because float
arguments arrive in floating-point registers the thunk does not save).
And on 386 the callee pops its arguments, so a thunk declared with the
wrong number of words corrupts the caller's stack.

### 10.1 Incoming: methods whose arguments are not plain words

| Method | 386 | amd64 | arm64 |
|---|---|---|---|
| `ElementProviderFromPoint(double x, double y, out)` | 6 words: this, x low, x high, y low, y high, out | this RCX, **x XMM1, y XMM2**, out R9: needs a trampoline | this X0, out X1, **x D0, y D1**: needs a trampoline |
| `IRangeValueProvider::SetValue(double)` | 3 words | this RCX, **value XMM1**: trampoline | this X0, **value D0**: trampoline |
| `ITextProvider::RangeFromPoint(UiaPoint, out)` (`UiaPoint` is two doubles: https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ns-uiautomationcore-uiapoint) | 6 words: this, 4 words of struct, out | struct larger than 8 bytes is passed as a pointer to a copy: this, pointer, out; no trampoline | a struct of two doubles is passed in **D0, D1**; out X1: same trampoline as `ElementProviderFromPoint` |
| `ITextRangeProvider::FindAttribute(id, VARIANT val, BOOL back, out)` | 8 words: this, id, 4 words of VARIANT, back, out | VARIANT (24 bytes) passed as a pointer: 5 words | larger than 16 bytes, passed as a pointer: 5 words |
| `IScrollProvider::SetScrollPercent(double, double)` | not implemented | | |

Everything else is words: pointers, `int`, `BOOL`, enums, `PROPERTYID`.
Results that are doubles or structs are written through out pointers, so
no method returns a float.

The trampolines are Go assembly, `NOSPLIT|NOFRAME`, touching no Go state:

```
amd64, two doubles:  MOVQ X1, DX;  MOVQ X2, R8;  MOVQ ·thunk(SB), AX;  JMP AX
amd64, one double:   MOVQ X1, DX;  MOVQ ·thunk(SB), AX;  JMP AX
arm64, two doubles:  MOVD R1, R3;  FMOVD F0, R1;  FMOVD F1, R2;  MOVD ·thunk(SB), R16;  JMP (R16)
arm64, one double:   FMOVD F0, R1;  MOVD ·thunk(SB), R16;  JMP (R16)
```

(A sketch, not assembled. AX and R16 are scratch registers in the two
conventions, so the jump clobbers nothing the callee needs.)

After the moves the arguments look like plain words, in the order the Go
callback declares them: (this, x bits, y bits, out) and (this, value
bits). `thunk` is a package variable holding the `NewCallback` address.
The vtable slot holds the trampoline's address, published from assembly
as a data word (`DATA ·fromPointEntry(SB)/8, $fromPointTramp<>(SB)`),
because a Go func value of an assembly function points at an ABI wrapper,
not at the code. On 386 there is no trampoline; the callback takes the
two halves of each double as separate words and joins them.

The method table generator (section 12.1) declares, per method and per
architecture, the number of words and which slots use a trampoline. One
table, three columns, one test.

### 10.2 Outgoing

| Call | 386 | amd64, arm64 |
|---|---|---|
| `UiaRaiseAutomationPropertyChangedEvent(p, id, VARIANT old, VARIANT new)` | 10 words: the two 16-byte VARIANTs are copied onto the stack by value | 4 words: each VARIANT is passed as a pointer to a copy |
| all other `Uia...` and OLE Automation calls used | words only | words only |

`LRESULT` and pointers are word-sized. `HRESULT` is 32 bits: compare
`int32(r)`, because the upper half of the register is undefined on
64-bit.

### 10.3 Structure layout

| Type | 386 | amd64, arm64 |
|---|---|---|
| `VARIANT` | 16 bytes: type at 0 (2 bytes), value at 8 | 24 bytes: type at 0, value at 8 |
| `UiaRect`, `UiaPoint` | 32 and 16 bytes, doubles | same |
| `BOOL` | 4 bytes | 4 bytes |
| `VARIANT_BOOL` (inside a VARIANT) | 2 bytes, true is -1 (0xFFFF) | same |
| `GUID` | 16 bytes: uint32, uint16, uint16, 8 bytes | same |

Go definition that is right on all three:

```go
type variant struct {
	vt  uint16
	_   [3]uint16
	val uint64                              // I4, BOOL, R8, or a pointer in the low bytes
	_   [2*unsafe.Sizeof(uintptr(0)) - 8]byte // 0 bytes on 386, 8 on 64-bit
}
```

A test asserts `unsafe.Sizeof` and `unsafe.Offsetof` for each type and
runs under `GOARCH=386` and `amd64` on Linux.
https://learn.microsoft.com/en-us/windows/win32/api/oaidl/ns-oaidl-variant

## 11. VARIANT, SAFEARRAY and BSTR in pure Go

Rule: memory that UIA will free must come from the system allocator.
A BSTR or SAFEARRAY built in Go memory would be passed to `SysFreeString`
or `SafeArrayDestroy` by the caller and corrupt the heap.

All of it goes through one small interface, with the real implementation
on Windows and a fake (Go memory, counted) in tests:

```go
type oleAlloc interface {
	bstr(s string) uintptr                 // SysAllocStringLen of the UTF-16 form
	freeBSTR(b uintptr)                    // SysFreeString
	int32Array(v []int32) uintptr          // SafeArrayCreateVector(VT_I4) + fill
	float64Array(v []float64) uintptr      // VT_R8
	unknownArray(p []uintptr) uintptr      // VT_UNKNOWN; elements are AddRef'd by SafeArrayPutElement
	clear(v *variant)                      // VariantClear
}
```

- BSTR: `SysAllocStringLen(ptr, n)` with the UTF-16 units of the string
  (no terminator needed in the source, embedded NULs survive); freed with
  `SysFreeString` only for VARIANTs we own (the old and new values of a
  property-changed event).
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-sysallocstringlen
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-sysfreestring
- Incoming strings (`IValueProvider::SetValue(LPCWSTR)`) are
  NUL-terminated UTF-16 owned by the caller: copy to a Go string at once,
  with a length cap (1 MiB of UTF-16 units; longer returns
  `E_INVALIDARG`), because the pointer comes from another process's
  request.
- SAFEARRAY: `SafeArrayCreateVector(vt, 0, n)`, then
  `SafeArrayPutElement` per element (as Microsoft's `GetRuntimeId` sample
  does), which also handles the `AddRef` for interface pointers. On any
  failure, `SafeArrayDestroy` and return `E_OUTOFMEMORY`.
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-safearraycreatevector
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-safearrayputelement
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-safearraydestroy
  https://learn.microsoft.com/en-us/windows/win32/api/oaidl/ns-oaidl-safearray
- VARIANT out parameters: the caller owns what we write. Types used:
  `VT_EMPTY` 0, `VT_I4` 3, `VT_R8` 5, `VT_BSTR` 8, `VT_BOOL` 11,
  `VT_UNKNOWN` 13. Write the whole structure, zeroing first.
- VARIANTs we pass to `UiaRaiseAutomationPropertyChangedEvent` stay ours:
  `VariantClear` both after the call.
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-variantclear
- Every out pointer is checked for NULL (`E_INVALIDARG`) before writing,
  and set to its empty value before any work, so an early error return
  never leaves garbage.

The DLLs (`UIAutomationCore.dll`, `oleaut32.dll`, `ole32.dll`) are loaded
with radlib's `win32.NewDLL`/`Proc`/`Find`, which load from the system
directory. These procs stay unexported in `a11y` for now; question 2 asks
where they should live in the long run.

## 12. Testing

### 12.1 Without Windows (runs in CI today, on Linux, with `-race`)

The provider is split so that almost all of it has no build tag:

- `uia.go` (no tag): identifiers, role and property tables,
  `patternsOf`, the snapshot, navigation, hit testing, the event diff,
  text-range arithmetic, the `variant` type, the method table.
- `uiacom.go` (no tag): `comObject`, `QueryInterface`/`AddRef`/`Release`,
  and every provider method written as a plain Go function over words:
  `func(this *iface, args []uintptr) uintptr`. The method table lists,
  for each interface, its IID and for each slot the function, its name
  and its word count per architecture.
- `uia_windows.go`: `Open`, the hook, the adapter thread, the real
  `oleAlloc`, and the loop that wraps each table entry in
  `syscall.NewCallback` with the right arity. `uiatramp_windows_amd64.s`
  and `_arm64.s`: the trampolines.

Tests on Linux:

1. **Vtable layout.** A golden table (interface, IID, slot, method name,
   words on 386/amd64/arm64), written from the SDK header, is compared
   with the method table. This catches a swapped slot, a wrong IID and a
   wrong 386 word count, which are the three mistakes that crash a
   screen reader instead of failing a test.
2. **A fake UIA client through the vtables.** The fake holds an
   interface pointer exactly as a COM client would (the address of an
   `iface`), reads the vtable word, indexes the slot, and calls the Go
   function stored there with word arguments and real out-parameter
   memory (`variant` structs, the fake allocator). It does what a real
   client does: `QueryInterface` by IID, walk the tree with `Navigate`
   from the root, compare runtime IDs, read properties, fetch patterns
   and call them, hit-test points, drive text ranges, and release
   everything. Assertions: the walk matches the `Tree`; requests arrive
   with the right kind and offsets; after the last release the `live`
   map is empty and the fake allocator has no outstanding BSTR or
   SAFEARRAY (leak and double-free checks).
   What "through the vtables" can and cannot mean on Linux: the slot
   holds a Go function there, not machine code, because Linux has no
   `NewCallback` and calling C-convention code needs cgo or assembly. So
   this covers slot order, arity bookkeeping, IIDs, reference counting,
   argument decoding and memory layout. It does not cover the callback
   thunks, the trampolines, or what the real UIA core does with the
   answers.
3. **Layout** under `GOARCH=386` and `amd64` (section 10.3), plus
   argument decoding for the 386 forms (two words to a double, four
   words to a `UiaPoint`), run natively on linux/386 in the existing 386
   test job.
4. **Role table completeness**: every `Role` constant has a row.
5. **Event diff**: table tests, old tree and new tree to expected
   records, reusing the cases of `atspi_linux_test.go` where they apply;
   queue overflow collapses to `ChildrenInvalidated`.
6. **Concurrency**: many goroutines call provider functions while
   another calls `Update`/`Remove`/`Close`, under `-race`.
7. **Fuzzing** the text-range arithmetic (offset conversion, unit
   boundaries, `Move` by huge counts) and incoming-argument decoding, as
   the library rules require for input that arrives from outside the
   process.
8. `internal/winhook`: set, call, remove, on any platform.

### 12.2 On Windows, automated (not in CI: there is no Windows runner)

CI builds and vets `windows/amd64`, `windows/386` and `windows/arm64` but
runs nothing there. An in-process end-to-end test, behind `RADUI_E2E=1`
like the macOS one, runs on Josh's PC:

- make a window with package `window`, open the adapter, send a tree;
- on a separate OS thread initialized as a multithreaded apartment (the
  client threading page says a client must not call UIA from the UI
  thread of the window it inspects:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-threading),
  create the real UIA client (`CUIAutomation`), get the element from the
  window handle, walk it, read properties, invoke a button, set a slider
  (exercises the amd64 trampoline), hit-test a point (the other
  trampoline), listen for a focus event;
- assert the same things as the fake client.

This is the test that proves the thunks, trampolines, allocator and
threading. It is also the first thing to try under Wine, which has a
partial `uiautomationcore`; a Wine pass would be evidence, not proof.

### 12.3 First run on real Windows: the open facts and their fallbacks

| # | Question | Fallback if the answer is no |
|---|---|---|
| 1 | Does `UiaReturnRawElementProvider` work when the UI thread never initialized COM? | `CoInitializeEx` in the hook's first call |
| 2 | Do free-threaded provider calls arrive and return correctly on UIA's threads, with Go callbacks? | `UseComThreading` (section 9.2) |
| 3 | Do events raised from the adapter thread reach Narrator and NVDA? | raise from the UI thread: the hook also handles a private posted message and drains the queue there |
| 4 | Does NVDA choose UIA for the window class `RaduiWindow`, and Narrator read it? | try answering every `WM_GETOBJECT` unfiltered (section 3.3) |
| 5 | Do the trampolines work on amd64? on arm64 if a machine exists? | arm64 stays Experimental and says so |
| 6 | Does `UiaDisconnectProvider` return promptly from the adapter thread? | skip disconnect, rely on `UIA_E_ELEMENTNOTAVAILABLE` |

Tools for looking at the provider without a screen reader:
Accessibility Insights for Windows
(https://learn.microsoft.com/en-us/windows/win32/winauto/accessibility-insights)
and Inspect
(https://learn.microsoft.com/en-us/windows/win32/winauto/inspect-objects).

## 13. Slices

Sizes: S is up to half a day, M one to two days, L three to five days,
for the role named. "Hand test" means Josh on a real Windows PC with
Narrator and NVDA. Hand tests are batched into four sessions (gates A to
D), not one per slice, because one person does them all.

| # | Slice | Role, size | Depends on | Tests | Narrator/NVDA hand test |
|---|---|---|---|---|---|
| 1 | `internal/winhook` and the calls in `window.globalProc` | senior, S | none | unit test on Linux; window tests unchanged | No. Automated only. |
| 2 | COM core, no tag: `variant`, GUIDs, `comObject`, method table, `oleAlloc` with fake, fake client harness, golden vtable table | senior, M. Junior: type the golden table and identifier constants from the SDK header, with the layout test | none | 12.1 items 1, 2 (IUnknown only), 3 | No |
| 3 | Windows binding: DLL procs, real `oleAlloc`, `NewCallback` wrapping, trampolines for amd64 and arm64, 386 word forms | senior, M | 2 | cross-builds and vet for the three Windows targets; Linux tests of decoding | No screen reader. Needs the E2E run of slice 4. |
| 4 | Adapter skeleton: `Open(ctx, *Options)`, `Update`, `Remove`, `Close`, `Active`; root and element providers (Simple, Fragment, FragmentRoot); role and property tables; geometry and hit test; `open_other.go` tag becomes `!linux && !darwin && !windows`; E2E test | senior, L. Junior: role-table test | 1, 3, and #5 merged (see question 7) | 12.1 items 2, 4, 6; 12.2 | **Yes, gate A.** First contact: table 12.3, then "Narrator and NVDA can move through examples/widgets and say each control's name and type". Short, about 30 minutes. This is the gate that can still change the design. |
| 5 | Events: diff, adapter thread, focus, property and structure changes, disconnect | senior, M | 4 | 12.1 item 5; E2E focus event | **Yes, gate B** (with 6 and 7) |
| 6 | Patterns A: Invoke, Toggle, ExpandCollapse, SelectionItem, Selection | senior, M. Junior: `patternsOf` table test | 4 | fake client per pattern | **Yes, gate B** |
| 7 | Patterns B: Value, RangeValue | senior, S | 4 | fake client; E2E slider | **Yes, gate B**: one session for 5, 6, 7: focus is followed with Tab, state changes are spoken, buttons, checkboxes, radios, tabs, lists, trees, sliders and combo boxes can be operated from the screen reader |
| 8 | Text: move the shared text helpers out of `atspi_linux.go` and `nsax_darwin.go` into an untagged file (no behaviour change, Linux and macOS tests are the guard), then `ITextProvider`, `ITextRangeProvider`, text events | senior, L | 7 | 12.1 items 2, 7 | **Yes, gate C.** The longest session: reading by character, word and line in a text field and a text area, selection, typing echo, in both screen readers. |
| 9 | Tables: Grid, Table, GridItem, TableItem | senior, M | 6 | fake client | Yes, folded into gate D |
| 10 | Announcements (alerts, tooltips, menus), package doc, `Options` doc comments, `docs/desktop-testing.md` Windows section (remove "Narrator reads nothing (#51)"), a `NARRATOR_CHECKLIST.md` modelled on `VOICEOVER_CHECKLIST.md`, DECISIONS.md lines, release notes | senior S for code; junior M for the checklist and docs | 5 | diff tests | **Yes, gate D:** the full numbered checklist. Passing it is what removes "Experimental". |

Parallel work: 1 and 2 at once. After 4: slices 5, 6 and 7 touch
different functions and can run side by side if each keeps to its own
file (`uiaevents.go`, `uiapatterns.go`). 9 is independent of 8.

Each slice builds for all seven targets and leaves Windows behaviour
unchanged until slice 4 switches `Open` over, so slices 1 to 3 are safe
to merge before any hand test.

## 14. Open questions and risks

### Questions for the lead

1. **Exported API: none needed.** Confirm these doc-only changes:
   `Options.Native` is "required on macOS and Windows" (today: "ignored
   elsewhere"); on Windows `OnRequest` and `OnActive` run on the
   adapter's goroutine, `Update`/`Remove`/`Close` may be called from any
   one goroutine; the package doc lists Windows. `Open` on Windows fails
   with an error wrapping `ErrUnsupported` when `Native` is nil, as on
   macOS. `go run ./internal/apicompat -only-breaks` should stay at 0.
2. **Where the COM and DLL code lives.** PLAN.md plans a `sys/com` in
   radlib for OLE drag and drop and `IFileDialog`. That is client-side
   COM (calling objects); this is server-side (being called). Proposal:
   keep everything unexported in `a11y` now, and move the shared parts
   (`variant`, GUID, BSTR, vtable building) to `sys/com` when that
   package is designed, with this code as its second user.
3. **Scroll pattern.** Needs additive exported fields on `a11y.Node` and
   a request kind. In or out of 1.0? This design leaves it out.
4. **Go assembly in radui.** Two small `.s` files (amd64, arm64) would be
   the first in radui-go; radlib's `sys/ffi` has them already. Without
   them, hit testing and `RangeValue.SetValue` cannot work on 64-bit
   Windows, so the alternative is to ship without mouse and touch
   exploration and without setting sliders from the screen reader.
5. **Panics in callbacks**: re-raise on the adapter goroutine (proposed),
   or swallow and return an error to UIA?
6. **`window` change**: about six lines in `globalProc` plus the
   internal package (proposed), or subclassing from `a11y` with no
   change to `window`?
7. **Order against radui #5.** Slices 1 to 3 do not touch `Open`. Slice 4
   should start after `feat/5-a11y-open-ctx` merges, so it is written
   once against `Open(ctx, *Options)`.
8. **32-bit.** DECISIONS.md has "64-bit only" at 2026-12-11 8:45 AM and
   its reversal at 5:43 PM the same day; PROJECT.md says 32-bit is
   supported. This design follows PROJECT.md and covers 386. Nobody may
   have a 32-bit Windows with a screen reader to test on; windows/386 on
   64-bit Windows (WOW64) is the realistic test.

### Risks

1. **Nothing here has run on Windows.** Table 12.3 is the list of facts
   that could force a change. Gate A exists to find out early, after
   about a week of work rather than at the end.
2. **A wrong vtable slot or 386 word count crashes the process, or the
   screen reader's view of it.** Mitigation: the golden table test, and
   the E2E client before any screen reader.
3. **windows/arm64 may never be hand-tested.** It builds and its
   trampoline is four instructions, but it stays Experimental until
   someone runs it.
4. **Native popups** (`desk/win-popups`, not merged) put menus in their
   own HWNDs while their nodes stay in the parent window's tree. Keyboard
   use works (focus events name the element). Mouse and touch exploration
   over a popup will hit the popup's HWND, which has no provider, so the
   item under the pointer is not read. Fix later by having the popup's
   HWND answer with a root that delegates to the owning tree.
5. **NVDA and MSAA.** NVDA uses UIA for a window when it finds a
   server-side provider; some older tools use only MSAA and will see the
   default window. Question 4 of table 12.3.
6. **A slow or hung client** can delay the adapter thread. The queue is
   bounded and `Close` gives up after two seconds, so the app is not
   held; events may be dropped to a full re-read.
7. **A second Adapter in one process** shares the hook and the per-HWND
   roots; each window belongs to the adapter that last sent it a tree.
   Supported but untested by widget, which opens one.
8. **Identifier tables written from memory** (control types, property and
   event IDs, the `ITextRangeProvider` IID and method order). Slice 2's
   junior task replaces every one from the SDK header before any code
   uses it.

## 15. Sources

Read in this sitting (2026-12-12):

- Provider overview, properties the host supplies, disconnecting:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-serversideprovider
- Exposing a provider, the `WM_GETOBJECT` sample:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-howto-expose-serverside-uiautomation-provider
- `UiaReturnRawElementProvider`, including the `WM_DESTROY` call:
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiareturnrawelementprovider
- Functions for providers (index):
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-functions
- `ProviderOptions`:
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-provideroptions
- `GetRuntimeId`:
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nf-uiautomationcore-irawelementproviderfragment-getruntimeid
- `UiaRaiseAutomationPropertyChangedEvent` (VARIANTs by value):
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraiseautomationpropertychangedevent
- Client threading (why the E2E client uses its own thread):
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-threading
- `uiautomationcore.h` reference index (interface, structure and enum
  page addresses):
  https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/
- Interface IDs, vtable order and enum values were read from the
  mingw-w64 project's `uiautomationcore.idl` (facts only; no code is
  taken from it, and the implementation must be written from the
  Microsoft documentation and SDK header):
  https://mingw.googlesource.com/mingw-w64/+/refs/heads/v14.x/mingw-w64-headers/include/uiautomationcore.idl
- Go: `runtime/syscall_windows.go` and `runtime/wincallback.go` of
  go1.26.12 (callback argument rules, the limit of 2000 callbacks).

Cited but not opened in this sitting (addresses follow the same scheme as
the pages above and were not fetched; the sandbox blocks direct access to
learn.microsoft.com, and only the pages listed above were read through
the search tool): the per-interface pages in section 4, the identifier
pages in sections 5 and 7, the OLE Automation function pages in section
11, the three calling-convention pages in section 10, and the
`winuser.h` pages. Slice 2 should open each one while typing the
constants and fix any address that has moved.
