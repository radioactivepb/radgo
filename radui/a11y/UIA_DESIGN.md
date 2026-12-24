# Windows screen-reader support: a UI Automation provider in pure Go

Design for radui issue #51. Status: design only, nothing built. Written
2026-12-12 against main 02f5569 and the pending API of radui #5
(`origin/feat/5-a11y-open-ctx`, `a11y.Open(ctx, *Options)`). Revised the
same day for the review in #51 comment 5807 and the lead's decisions in
#51 comment 5775, and again for the re-review in #51 comment 5826;
section 16 lists what changed.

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
- **Not checked** (the six `VT_` values used are checked, see section 11):
  anything that needs a Windows machine. No Windows code
  was run. Section 12 lists what the first run on real Windows must
  answer; the design names a fallback for each.
- The first draft marked some identifiers "(from memory)". The review
  (#51 comment 5807) checked every interface ID, vtable order, enum
  value, pattern, control type, property and event ID and error code in
  this document against a published IDL and header of
  `uiautomationcore` and found them all correct, so the markers are
  gone. The implementing slice still pins every identifier in a test
  against the Windows SDK headers.

## 1. Summary of the decisions

1. **Hook:** the window package's window procedure passes `WM_GETOBJECT`
   and `WM_DESTROY` to a hook in a new internal package. `a11y` registers
   the hook. No exported API changes (section 3).
2. **HWND:** `Options.Native(win)` already returns the HWND on Windows
   (`window.Window.Native`), and widget already passes it on every
   platform. Only doc comments change.
3. **Threading:** providers are free-threaded. They answer on whatever
   thread UIA calls them, from an immutable snapshot of the latest tree.
   `ProviderOptions_UseComThreading` is not set. This is a documented
   model, but the providers we could read (Chromium, Wine's own) all set
   the flag, so radui is the outlier and gate A0 must prove it;
   `UseComThreading` stays the written fallback (section 9.2).
4. **Events** are raised from one adapter thread, never from the app's
   goroutine.
   **Locks:** nothing calls out of Go, including `Release` of our own
   objects, with any of our locks held (section 9.2).
   **References:** only out-parameters carry a new reference; every
   pointer we pass in to a `Uia...` or OLE Automation function is
   borrowed (section 8.3).
5. **Calling convention:** four methods take `double` or small-struct
   arguments that Go callbacks cannot receive on amd64 and arm64. Three
   small Go assembly trampolines per 64-bit architecture fix that
   (section 10). Go assembly is not cgo; radlib's `sys/ffi` already ships
   `.s` files.
6. **Scrolling and tables (radgo #65, 0.4):** 1.0 had no Scroll pattern
   because `a11y.Node` carried no scroll position. 0.4 adds `Node.Scroll`,
   `Node.Grid`, `Node.Cell` and two request kinds, and the adapter serves
   Scroll, ScrollItem, Grid, GridItem, Table and TableItem (sections 4.4
   and 6.3).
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
  `Close` is order-sensitive if anything else subclassed later. The lead
  chose the hook; subclassing stays the fallback (section 14, decision
  6).
- **An exported hook on `window.Window`** would be an exported API change
  for a need that only `a11y` has.

Consequence, stated so nobody is surprised: the Windows adapter serves
windows made by package `window` only. That is the documented use of
`a11y` ("when the app draws its own interface with package window and
gfx").

### 3.3 What the hook does

State is process-wide, keyed by HWND, because a window can be asked before
any adapter knows it: `roots map[HWND]*root`, under its own mutex
`rootsMu`. That mutex guards the map and each root's binding and nothing
else, and like every lock here it is never held across a call out of Go
(section 9.2).

With no adapter open the hook is in cleanup-only mode (section 8.4):
`WM_GETOBJECT` returns not handled and nothing below happens.

On `WM_GETOBJECT`:

1. Lock `rootsMu`; find or create the root provider for the HWND; take a
   temporary reference on it (`AddRef` is an atomic add, not a call
   out); unlock. A root with no tree yet answers as an empty window (no
   children) and is "pending".
2. If `int32(lp) == UiaRootObjectId`: mark the adapter active (an atomic
   flag) and queue `OnActive(true)` for the adapter goroutine. The hook
   never calls app code: it runs on the UI thread.
3. With no lock held, call
   `UiaReturnRawElementProvider(hwnd, wp, lp, root)`. The provider is an
   in-parameter and is **borrowed**: no `AddRef` for UIA's sake (section
   8.3). UIA calls back into the root on this same thread before the
   function returns (it reads at least the provider options), which is
   why no lock may be held here.
4. Release the temporary reference and return the function's result,
   handled.

`wParam` and `lParam` are passed on **without filtering**: the hook
forwards every `WM_GETOBJECT` of a top-level window, not only the ones
with `UiaRootObjectId`. The function's reference page says so in its
Remarks, and it is the authoritative text: the control "should pass the
wParam and lParam parameters to the UiaReturnRawElementProvider function
without filtering them first, because filtering can cause problems with
Microsoft Active Accessibility clients". Microsoft's how-to sample does
filter on `UiaRootObjectId`; that is kept as the fallback (the hook then
leaves other requests to `DefWindowProc`), to be used if the first hand
test shows a problem with unfiltered forwarding. Table 12.3 item 4
records which one ships.

Only a request for `UiaRootObjectId` marks the adapter active. Windows
and other programs send `WM_GETOBJECT` with other object IDs for reasons
that have nothing to do with a screen reader, and they must not make the
app build trees. A client that only speaks MSAA therefore sees an empty
window until a UIA client appears or `RADUI_A11Y` forces the adapter on;
that is no worse than the `DefWindowProc` answer it gets today.

On `WM_DESTROY`: under `rootsMu`, remove the root from `roots` (if there
is one) and mark it dead (it then answers only the identity calls of section 8.4; every
other method returns `UIA_E_ELEMENTNOTAVAILABLE`); unlock; then call
`UiaReturnRawElementProvider(hwnd, 0, 0, 0)`; this call is made for every
top-level window once the UIA DLL is loaded, with or without a root
(section 8.4). That call is the
documented cleanup for a window's providers, and it is the whole
cleanup of the root: the root is never passed to
`UiaDisconnectProvider` (section 8.4 says why). The map's reference to
the root and the window's cached elements are handed to the adapter
thread, which disconnects the elements and releases them and the root.
Under Wine those late disconnects may fail, because the root is already
dead; section 8.4 says why that is accepted. The disconnects do not happen here, because `UiaDisconnectProvider` can block
and fails inside a sent message.

`Update(win, t)` calls `Options.Native(win)` (as on macOS), finds or
creates the root for that HWND and binds it to the adapter's window
record for `win` (made on the first `Update` for `win`, and again after
`Remove(win)`; section 8.4) under `rootsMu`, unlocks, and then swaps the tree under the adapter mutex.
Objects that the new tree makes unreachable are collected while the lock
is held and disconnected and released after it is dropped, on the adapter
thread (sections 8.3 and 8.4). A pending root that gets its first tree
raises `StructureChangeType_ChildrenInvalidated` on itself, so a client
that already walked the empty window walks it again.

`Active()` is true when a root was asked for since `Open`, or
`UiaClientsAreListening()` is true
(https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaclientsarelistening),
or `RADUI_A11Y` forces it, as on the other platforms.

`Open(ctx, opt)`: returns the `cancelled(ctx)` error if ctx is done;
returns an error wrapping `ErrUnsupported` if `opt.Native` is nil (same
rule as macOS; section 14, decision 1) or `UIAutomationCore.dll` or a
required export is missing (`win32.DLL.Find`); otherwise builds the
vtables once (`sync.Once`), sets the hook, starts the adapter thread.
Nothing in `Open` blocks, so ctx only needs the entry check.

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
  navigation to and from the window. `UiaHostProviderFromHwnd` hands us
  a reference through its out-parameter; that reference is passed on to
  our caller as it is, with no further `AddRef`. The host provider reads
  the HWND, partly with window messages, so its answers are only prompt
  while the app is in `Poll` (section 9.2).
- `Navigate`
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/ne-uiautomationcore-navigatedirection:
  Parent 0, NextSibling 1, PreviousSibling 2, FirstChild 3, LastChild 4):
  answered from the snapshot's parent map and child lists. The root
  returns NULL for Parent and both siblings. `RoleNone` nodes are not
  exposed: their children take their place in the parent's child list, in
  order (one shared `exposedChildren` helper, also used by events).
  Children whose ID is missing from `Nodes` are skipped, as on Linux.
- `GetRuntimeId`: NULL for the root; `{UiaAppendRuntimeId (3), high 32
  bits of Node.ID, low 32 bits, Role}` for others. Widget IDs use all 64
  bits, so two ints are needed. The role is part of the ID because it is
  part of the element cache's key (section 8.3): a node whose role
  changes gets a new object, and the page below requires an ID that is
  unique within the fragment, so the old object and the new one must not
  share one. A runtime ID may have any length. The value is fixed when
  the object is created and is answered for the object's whole life,
  also after it is dead (section 8.4). `AutomationId` stays the bare
  node ID (section 5.2), so an automated test finds the element by the
  same ID before and after a role change.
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
- A node that is gone from the latest tree (its object is "dead"):
  `QueryInterface`, `AddRef`, `Release`, `get_ProviderOptions`,
  `GetRuntimeId` and `get_FragmentRoot` go on answering as before, from
  values fixed when the object was created (`get_FragmentRoot` answers
  the root captured then); every other method returns
  `UIA_E_ELEMENTNOTAVAILABLE` (0x80040201). The identity calls must
  survive because `UiaDisconnectProvider` needs them, and the adapter
  calls it before marking the object dead (section 8.4).
  Error codes:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-error-codes

`IRawElementProviderAdviseEvents` is not implemented;
`UiaClientsAreListening` is the documented alternative for deciding
whether to raise events.

### 4.2 Control patterns

`GetPatternProvider(id)` returns the element's own interface pointer
(with a new reference, as for every out-parameter) for a pattern the node
supports **now**, and NULL (with `S_OK`) otherwise. Pattern IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-controlpattern-ids

Two different questions are kept apart:

- **`QueryInterface` answers a fixed set per role**, decided when the
  object is created and never changed: the superset of pattern
  interfaces that role can ever serve (one table, `ifacesOf(role)`, next
  to the role table in 5.1). COM requires that the set of interfaces an
  object answers for stays the same for its whole life, and UIA keeps
  the pattern pointer it was given. A node whose role changes between
  trees gets a new object with a new runtime ID (the cache key and the
  runtime ID both include the role, sections 4.1 and 8.3). The old one
  is disconnected and then dead (`retire`, section 8.4): it keeps its
  own runtime ID and answers `UIA_E_ELEMENTNOTAVAILABLE` for everything
  but the identity calls. Clients are told as for a removed
  and an added child (section 7).
- **`GetPatternProvider` does the state checks**: the "Served when"
  column below is evaluated against the latest tree on every call.
- A pattern method called while its pattern does not apply (a client
  kept the pointer and the state changed: a progress bar that became
  `Busy`, a combo box that lost its `Text`) returns
  `UIA_E_INVALIDOPERATION` (0x80131509). `Disabled` and "node gone" keep
  their own codes, below.

| Pattern (ID) | Interface, IID | Methods in vtable order | Served when | Maps to |
|---|---|---|---|---|
| Invoke (10000) | `IInvokeProvider` `54fcb24b-e18e-47a2-b4d3-eccbe77599a2` | `Invoke()` | node offers `Click` and the role is not served by Toggle or SelectionItem instead (see 6.1) | `DoAction Click`. Returns at once, as the method's contract requires. |
| Toggle (10015) | `IToggleProvider` `56d00bd0-c4f4-433c-a836-1a52a57e0892` | `Toggle()`, `get_ToggleState(ToggleState*)` | `Checkable`, or role CheckBox, CheckMenuItem, ToggleButton | `DoAction Click`; state On for `Checked` or `Pressed`, Indeterminate for `Mixed`, else Off |
| Value (10002) | `IValueProvider` `c7935180-6fb3-4201-b174-7df73adbf64a` | `SetValue(LPCWSTR)`, `get_Value(BSTR*)`, `get_IsReadOnly(BOOL*)` | `Text != nil`, and always for `RolePassword` | `SetText`; value is `Text.Value`; read-only unless `Editable` and not `ReadOnly`. Password: see below |
| RangeValue (10003) | `IRangeValueProvider` `36dc7aef-33e6-4691-afe1-2be7274b3d33` | `SetValue(double)`, `get_Value(double*)`, `get_IsReadOnly(BOOL*)`, `get_Maximum(double*)`, `get_Minimum(double*)`, `get_LargeChange(double*)`, `get_SmallChange(double*)` | `Value != nil` and not (`Busy` and ProgressBar) | `SetValue`; SmallChange is `Step`, LargeChange is `max(Step, (Max-Min)/10)`; read-only for ProgressBar or `ReadOnly` or `Disabled` |
| ExpandCollapse (10005) | `IExpandCollapseProvider` `d847d3a5-cab0-4a98-8c32-ecb45c59ad24` | `Expand()`, `Collapse()`, `get_ExpandCollapseState(ExpandCollapseState*)` | `Expandable` or `Expanded` or `HasPopup` | `DoAction Expand`/`Collapse` when offered; else `Click` when the state must flip (expander header, combo box, color button); else `ShowMenu` for `HasPopup` |
| SelectionItem (10010) | `ISelectionItemProvider` `2acad808-b2d4-452d-a407-91ff1ad167b2` | `Select()`, `AddToSelection()`, `RemoveFromSelection()`, `get_IsSelected(BOOL*)`, `get_SelectionContainer(IRawElementProviderSimple**)` | `Selectable`, or role RadioButton, Tab | `Select`: `DoAction Click` when not selected. `AddToSelection`/`RemoveFromSelection`: `Click` when the state differs and the container is `MultiSelect`, else `UIA_E_INVALIDOPERATION`. Radio: selected is `Checked`. Container: nearest ancestor that serves Selection. |
| Selection (10001) | `ISelectionProvider` `fb8b03af-3bdf-48d4-bd36-1a65793be168` | `GetSelection(SAFEARRAY**)`, `get_CanSelectMultiple(BOOL*)`, `get_IsSelectionRequired(BOOL*)` | role List, Tree, TabList, Table | selected descendants that name this node as container; `MultiSelect`; required is true for TabList only |
| Text (10014) | `ITextProvider` `3589c92c-63f3-4367-99bb-ada653b77cf2` | `GetSelection(SAFEARRAY**)`, `GetVisibleRanges(SAFEARRAY**)`, `RangeFromChild(IRawElementProviderSimple*, ITextRangeProvider**)`, `RangeFromPoint(UiaPoint, ITextRangeProvider**)`, `get_DocumentRange(ITextRangeProvider**)`, `get_SupportedTextSelection(SupportedTextSelection*)` | `Text != nil`, never for `RolePassword` (a deliberate gap, see below) | section 4.3 |
| Scroll (10004) | `IScrollProvider` `b38b8077-1fc3-42a5-8cae-d40c2215055a` | `Scroll(ScrollAmount, ScrollAmount)`, `SetScrollPercent(double, double)`, `get_HorizontalScrollPercent`, `get_VerticalScrollPercent`, `get_HorizontalViewSize`, `get_VerticalViewSize`, `get_HorizontallyScrollable`, `get_VerticallyScrollable` | `Scroll != nil` | `ScrollBy`, `ScrollTo`, section 4.4 |
| ScrollItem (10017) | `IScrollItemProvider` `2360c714-4bf1-4b26-ba65-9b21316127eb` | `ScrollIntoView()` | some exposed ancestor has `Scroll` | `ScrollIntoView` |
| Grid (10006) | `IGridProvider` `b17d6187-0907-464b-a168-0ef17a1572b1` | `GetItem(int, int, IRawElementProviderSimple**)`, `get_RowCount`, `get_ColumnCount` | `Grid != nil` | section 4.4 |
| GridItem (10007) | `IGridItemProvider` `d02541f1-fb81-4d64-ae32-f520f8a6dbd1` | `get_Row`, `get_Column`, `get_RowSpan`, `get_ColumnSpan`, `get_ContainingGrid` | `Cell != nil` on a cell with a grid above it | section 4.4 |
| Table (10012) | `ITableProvider` `9c860395-97b3-490a-b52a-858cc22af166` | `GetRowHeaders(SAFEARRAY**)`, `GetColumnHeaders(SAFEARRAY**)`, `get_RowOrColumnMajor` | `Grid != nil` | section 4.4 |
| TableItem (10013) | `ITableItemProvider` `b9734fa6-771f-4d78-9c90-2517999349cd` | `GetRowHeaderItems(SAFEARRAY**)`, `GetColumnHeaderItems(SAFEARRAY**)` | as GridItem | section 4.4 |
| TextChild (10029) | `ITextChildProvider` `4c2de2b9-c88f-4f88-a111-f1d336b7d1a9` | `get_TextContainer(IRawElementProviderSimple**)`, `get_TextRange(ITextRangeProvider**)` | role Link, in its parent's `Text.Runs` | the parent, and the link's range in it (#316) |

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

**Password fields.** Microsoft's page for the Edit control type says
"All edit controls that take a string must expose the Value control
pattern", and of the Value property: "If the UIA_IsPasswordPropertyId
property is set to TRUE, querying the Value property must return an
error."
(https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supporteditcontroltype)
So `RolePassword` serves Value:

- `get_Value` stores NULL and returns `UIA_E_NOTSUPPORTED` (0x80040204).
  The page asks for "an error" and names no code; this one says what is
  true (reading is not supported) and is a UIA code clients already
  handle. If a screen reader reacts badly to it at gate B, `E_ACCESSDENIED`
  is the alternative; record the outcome in DECISIONS.md.
- `get_IsReadOnly` follows the node's state like any other field.
- `SetValue` maps to `SetText`, so a password manager or a test can fill
  the field.

The same page marks the Text pattern as required for every edit control.
Two gaps against it are deliberate and recorded here:

- `RolePassword` never serves Text. The model does not carry the content
  (`a11y.Node.Text` is "never set for RolePassword's content"), and a
  text range would exist only to leak length and caret position.
  Typing is still announced by the screen reader's own key echo, which
  `IsPassword` tells it to mask.
- Between slice 4 and slice 8 (section 13) `RoleTextField` and
  `RoleTextArea` serve Value but not yet Text. The adapter is marked
  Experimental for that whole time.

Every action method checks `Disabled` first and returns
`UIA_E_ELEMENTNOTENABLED` (0x80040200). Action methods queue a `Request`
for the adapter goroutine and return `S_OK` without waiting for the app.
The resulting state change reaches UIA as an event after the app's next
`Update`.

The IDs, vtable orders, property IDs and enum values of the six rows
from Scroll to TableItem were checked against mingw-w64's
`uiautomationcore.idl` and `uiautomationclient.h` (radgo #65).

### 4.3 Text, minimal

`ITextProvider`:

- `get_DocumentRange`: range `[0, len)`.
- `GetSelection`: one range, `[SelStart, SelEnd)`, degenerate at the caret
  when nothing is selected.
- `GetVisibleRanges`: the document range (the model does not say which
  lines are clipped).
- `RangeFromChild`: the range of a link of the text (`TextRun.Link`);
  `E_INVALIDARG` for any other element.
- `RangeFromPoint`: degenerate range at the offset nearest the point
  (`offsetAt` from `atspi_linux.go`), or the document start when `Lines`
  is empty.
- `get_SupportedTextSelection`: Single.

`ITextRangeProvider` (IID `5347ad7b-c355-46f8-aff5-909033582f63`; 18
methods in this vtable order, checked against the IDL in the review:
`Clone`, `Compare`, `CompareEndpoints`, `ExpandToEnclosingUnit`,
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
  Character (grapheme cluster), Word (with the spaces after it, as in Word
  and the browsers), Line (from `Text.Lines`; hard line
  breaks when `Lines` is empty), Document. Format is the stretch between
  places where a run of `Text.Runs` starts or ends (a line break stays
  with the text it ends, and a link is never split: Narrator says "link"
  for each unit), and falls to Word without runs, Paragraph
  to Line when there is no paragraph notion, Page to Document, as the
  text-pattern guide asks ("next largest unit supported"):
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-implementingtextandtextrange
- `GetText(max)`, `GetBoundingRectangles` (one rectangle per visual line
  touched, from `TextLine.Bounds` and `X`; empty array when `Lines` is
  empty), `GetEnclosingElement`, `Clone`, `Compare`, `CompareEndpoints`,
  `ExpandToEnclosingUnit`, `Move`, `MoveEndpointByUnit`,
  `MoveEndpointByRange`: implemented.
- `Select`: `Request{Kind: SetSelection}` with byte offsets.
- `FindText`: NULL range with `S_OK` when not found.
- `GetAttributeValue`, for a text with `Runs`: FontWeight,
  IsItalic, StrikethroughStyle, FontName (only `monospace`, for code),
  StyleId (headings, lists, quotes; a text whose element is itself a
  heading only says it by HeadingLevel, or Narrator reads the level
  twice) and AnnotationTypes (spelling
  error). A range with more than one value answers
  `UiaGetReservedMixedAttributeValue`; line breaks count only in a range
  of nothing else, and white space at the end only in a range of white
  space, because a word unit has the spaces after it (Narrator+F on a
  bold word). `FindAttribute` searches the same attributes.
- `IsReadOnly` is served for every text, with or without runs, and says
  what `IValueProvider::get_IsReadOnly` says. Narrator called a field
  without it "read-only" (Windows 11, Dec 23, 2026).
- Every other attribute, and all but IsReadOnly without runs: the not-supported
  value from `UiaGetReservedNotSupportedValue`
  (https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiagetreservednotsupportedvalue).
  Both functions return the object through an out-parameter, so we
  receive one reference. That reference is moved into the out VARIANT
  (`VT_UNKNOWN`) with no further `AddRef`; the caller's `VariantClear`
  releases it.
- `AddToSelection`, `RemoveFromSelection`: `UIA_E_INVALIDOPERATION`.
  `ScrollIntoView`: `S_OK`, no effect. `GetChildren`: the elements of
  the links the range touches, but not of
  a link that holds the whole range (its enclosing element). `GetEnclosingElement`: the link that holds
  the whole range, else the text's element.

Offsets: the model counts bytes of UTF-8; UIA counts UTF-16 units. One
conversion pair, tested with surrogate pairs and offsets inside a
character (round down), shared with `utf16Len` in `nsax_darwin.go` once
that moves to an untagged file.

`ITextProvider2::GetCaretRange` would let Narrator find the caret without
`GetSelection`. Left out of the minimal set; add it if the hand test shows
Narrator's caret tracking needs it.

### 4.4 Scroll, grid and table

**Model.** `Node.Scroll` holds offsets, view and content sizes and a line
step in logical pixels. `Node.Grid` holds the row and column counts,
counting rows that have no node. `Node.Cell` places a cell or column
header; row -1 is the header. Package widget builds cell nodes only for
rows in view, and only while the Windows adapter is attached.

**Scroll.** An axis scrolls when its content is larger than its view. Else
its percent is -1 (`UIA_ScrollPatternNoScroll`) and its view size 100.
`Scroll` takes a `ScrollAmount` per axis: small is one step (40 pixels when
the model names none), large is the view less a step. An amount on an axis
that cannot scroll is `UIA_E_INVALIDOPERATION`. `SetScrollPercent` leaves
an axis given as -1; a number outside 0..100, or NaN, is `E_INVALIDARG`.
`Scroll` sends `ScrollBy` with distances, so that several calls before the
app's next `Update` add up. `SetScrollPercent` sends `ScrollTo`, with NaN
for an axis to leave alone: the offset of the latest tree could undo a
call just made for that axis. Offsets in the model count from the left in
either direction. Percents count from where the content starts, so with
`Scroll.RightToLeft` 100 is the left edge and an increment goes left
(https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-implementingscroll).

**Grid and Table.** `GetItem` outside the counts is `E_INVALIDARG`. A cell
whose row is out of view has no node: `S_OK` and NULL. Microsoft asks for
a provider even for empty cells; a client scrolls the table until the row
shows and asks again. `RowOrColumnMajor` is rows. There are no row headers, so both
row header methods give an empty array. `ContainingGrid` is the nearest
ancestor with `Grid`.

**Control types.** The Table control type requires Grid and Table, and its
items GridItem and TableItem
(https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supporttablecontroltype).
A HeaderItem is not content, so column headers answer
`IsContentElement` false
(https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supportheaderitemcontroltype).
They have no Transform pattern: a client cannot resize columns.

## 5. Properties

### 5.1 Role to control type, for every role

Control type IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-controltype-ids
(each control type's expected patterns:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supportinguiautocontroltypes).
The patterns column is what `GetPatternProvider` can serve, depending on
state; `QueryInterface` answers the fixed superset for the role (4.2).

| Role | Control type (ID) | Patterns and extra properties |
|---|---|---|
| `RoleNone` | not exposed | children take its place |
| `RoleWindow` | Window (50032) | the root: host provider adds the Window pattern and window properties |
| `RoleGroup` | Group (50026) | |
| `RoleLabel` | Text (50020) | Text when the node has a `Text`; no Value, as the name is the text |
| `RoleHeading` | Text (50020) | `HeadingLevel` from `Level`; Text as for `RoleLabel` |
| `RoleButton` | Button (50000) | Invoke; ExpandCollapse when `Expandable`/`HasPopup` |
| `RoleToggleButton` | Button (50000) | Toggle (`Pressed`) |
| `RoleCheckBox` | CheckBox (50002) | Toggle |
| `RoleRadioButton` | RadioButton (50013) | SelectionItem |
| `RoleTextField` | Edit (50004) | Value, Text (Text from slice 8) |
| `RoleTextArea` | Edit (50004) | Value, Text. Edit, not Document, so that NVDA treats it as a field to type in; confirm in the hand test |
| `RolePassword` | Edit (50004) | `IsPassword` true; Value with `get_Value` returning an error; no Text, deliberately (4.2) |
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
| `RoleDialog` | Window (50032) | `IsDialog` true. No Window or Transform pattern: a recorded deviation, see below |
| `RoleAlert` | Group (50026) | `LiveSetting` Assertive; announced by event (section 7) |
| `RoleComboBox` | ComboBox (50003) | ExpandCollapse; Value when it has `Text` |
| `RoleScrollView` | Pane (50033) | Scroll |
| `RoleImage` | Image (50006) | |
| `RoleTooltip` | ToolTip (50022) | |
| `RoleStatusBar` | StatusBar (50017) | |
| `RoleLink` | Hyperlink (50005) | Invoke; TextChild in a text |
| `RoleTable` | Table (50036) | Selection, Scroll, Grid, Table |
| `RoleTableRow` | DataItem (50029) | SelectionItem when `Selectable` |
| `RoleTableCell` | DataItem (50029) | GridItem, TableItem; Invoke when it offers `Click` |
| `RoleColumnHeader` | HeaderItem (50035) | Invoke when it offers `Click` (sort) |
| `RoleSpinButton` | Spinner (50016) | RangeValue |
| `RoleSplitPane` | Separator (50038) | RangeValue when it has `Value`; `LocalizedControlType` "splitter" |
| `RoleToolBar` | ToolBar (50021) | |
| `RoleTerminal` | Edit (50004) | Value read-only, Text; like `RoleTextArea` |
| unknown future role | Custom (50025) | a test fails when a role has no row, so a new role cannot be forgotten |

The table rows (Row, Cell, ColumnHeader), Alert and SplitPane are
judgment calls with no single documented answer. They are the first
things to adjust from what Narrator and NVDA actually say.

**`RoleDialog` as Window, a recorded deviation.** Microsoft's page for
the Window control type lists `IWindowProvider` and `ITransformProvider`
as required
(https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-supportwindowcontroltype).
An in-window dialog node serves neither. `IWindowProvider` has methods
the model cannot honour (`SetVisualState`, `Close`, `WaitForInputIdle`,
the interaction state), and Transform would need move and resize
requests that `a11y.Request` does not have; serving stubs that fail is
worse than not claiming the pattern. Chromium maps its dialog role to
the Window control type as well, so screen readers already meet this
shape. Cost: `Modal` has no UIA property (5.2). If gate B shows a screen
reader needs `IsModal` to keep its cursor inside a dialog, serving a
read-only `IWindowProvider` on `RoleDialog` is the additive fix.

A dialog in a window of its own (radgo #38) is a tree whose root is
`RoleWindow` with the `Modal` state. Its root answers `IsDialog` true;
the Window pattern, `IsModal` included, stays the host provider's, as
for every window root, since the native window is owned and its owner
disabled while it is open. Whether Narrator reads that as modal is a
smoke item for the real machine (Dec 20, 2026).

### 5.2 Property IDs served by `GetPropertyValue`

Any other ID returns `VT_EMPTY` with `S_OK`, which tells UIA to use its
default or ask the host provider. Element property IDs:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-automation-element-propids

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
| `UIA_IsControlElementPropertyId` (30016), `UIA_IsContentElementPropertyId` (30017) | `VT_BOOL` | true, except false for a `RoleGroup` with no name, and `IsContentElement` false for `RoleColumnHeader` |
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
need `IWindowProvider` on a non-window element; see the dialog note in
5.1), `Default`, `Active` (the host knows). Listed so the gap is
deliberate.

`Description` goes to `UIA_HelpTextPropertyId` only. Chromium also
answers `UIA_FullDescriptionPropertyId` (30159) with its description.
Not done for 1.0: it is unknown whether Narrator or NVDA would then
speak the same sentence twice, and nothing here can test that. Try it at
gate B if a screen reader does not read `Description` from HelpText; it
is one more row in this table.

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
draining) the COM method returns `UIA_E_TIMEOUT` (0x80131505) rather
than blocking a UIA thread. `Increment` and `Decrement`
have no UIA pattern of their own: `RangeValue.SetValue` covers them, and
widget's sliders already handle `SetValue`.

**No request after `Close` or `Remove(win)`.** Objects stay live after
`Close` until the adapter thread retires them (section 8.4), so the
rule is set where requests enter and where they leave, not by marking
objects dead: every action method (`Invoke`, `SetFocus`, `SetValue`,
`Toggle`, `Select`, `Expand`, and the rest that queue a `Request`)
checks the adapter's closed flag, and the removed flag of the window
record the object belongs to, first, before it looks at the tree or the
queue, and returns `UIA_E_ELEMENTNOTAVAILABLE` when either is set;
reads may go on answering from the last tree. Each queued `Request`
carries its window record, and the adapter goroutine checks the flags
again before delivery: it drops whatever is still queued once the
closed flag is set, and every request whose record is removed, so
`OnRequest` and `OnActive` never run after `Close` has returned, and
never for a window record that `Remove(win)` has returned for. The
removed flag lives on the record, not on the `win` number, and is never
cleared: a later `Update` for the same `win` makes a new record (section
8.4). Section 8.4 gives the order.

### 6.3 Scroll requests

`ScrollTo` carries the new offsets in `Request.X` and `Y` (NaN leaves an
axis alone), `ScrollBy` the distances to move from where the node is when
the request arrives; the receiver clamps both. `ScrollIntoView` names a node and asks whatever holds it to
scroll until it shows. Neither moves focus or the selection. 1.0 left
scrolling out, because the model had no scroll position; the fields are
additive, so they came in 0.4 (radgo #65). The Linux and macOS adapters
ignore them.

## 7. Events

Events are raised only while `UiaClientsAreListening()` is true, checked
once per `Update`. Guide:
https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-eventsforproviders
Event IDs: https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-event-ids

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

`Update` finds the same changes as `atspi_linux.go` does: over `Changed`
when the tree was made from the previous one (`Prev`), over all nodes
otherwise. The result is a list of plain event records; the adapter
thread turns records into calls, each with no lock held and each
borrowing the provider pointer for the call (section 8.3). A record for
a removed child carries the runtime ID that the removed object reported
(with its old role), copied when the record is made, so it never names
an ID that a live object has.

Today's `diff` is not reusable as it stands: it is a method on the Linux
adapter (`func (a *Adapter) diff`, `atspi_linux.go` line 365) that emits
D-Bus signals as it goes. Slice 5 splits it into a pure comparison in an
untagged file (old node, new node to a list of platform-neutral change
records) and two emitters, AT-SPI signals and UIA records. That edit
touches the Linux adapter, so slice 5's guard is the existing Linux
tests (`atspi_linux_test.go`) passing unchanged, with `-race`, before
any UIA code uses the shared part.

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
| `Scroll`: percent or scrollable flag of an axis | property changed, `UIA_ScrollHorizontalScrollPercentPropertyId` (30053), `UIA_ScrollVerticalScrollPercentPropertyId` (30055), `UIA_ScrollHorizontallyScrollablePropertyId` (30057), `UIA_ScrollVerticallyScrollablePropertyId` (30058) |
| `Grid.Rows`, `Grid.Cols` | property changed, `UIA_GridRowCountPropertyId` (30062), `UIA_GridColumnCountPropertyId` (30063) |
| `Value.Now` | property changed, `UIA_RangeValueValuePropertyId` (30047), `VT_R8` |
| `Text.Value` | property changed, `UIA_ValueValuePropertyId` (30045), and `UIA_Text_TextChangedEventId` (20015) |
| `Text.Caret`, `SelStart`, `SelEnd` | `UIA_Text_TextSelectionChangedEventId` (20014) |
| one child added under a parent | StructureChanged `ChildAdded` on the child |
| one child removed | StructureChanged `ChildRemoved` on the parent, with the child's runtime ID |
| a node's `Role` changed (same `Node.ID`) | treated as that child removed plus a child added: `ChildRemoved` on the parent with the **old** runtime ID (old role), then `ChildAdded` on the new object. It counts as two changes under the parent, so together with any other change there it becomes the one `ChildrenInvalidated` of the next row. No property events are raised for the node in that update: the new object is read afresh |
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

`QueryInterface` compares the IID with the object's interface set,
which is fixed when the object is created and never changes: Simple and
Fragment for every element, FragmentRoot for a root, and the pattern
interfaces its role can ever serve (`ifacesOf(role)`, section 4.2). It
does not look at the node's current state; `GetPatternProvider` does
that. On a match it stores `&obj.ifaces[i]` and adds a reference. `IUnknown` maps to
the Simple interface's slot, so COM identity holds. An unknown IID stores
NULL and returns `E_NOINTERFACE`.

Vtables are package-level arrays filled once with `syscall.NewCallback`
thunks. A thunk is per method slot, not per object: about 75 in total
(three shared `IUnknown` thunks plus one per method), far below the
runtime's limit of 2000 (`cb_max` in `runtime/zcallback_windows.go`,
generated by `runtime/wincallback.go`), and never freed, which
is what makes late calls safe (8.3).

Each thunk receives `this` as a `uintptr`. It is turned back into
`*iface` with `*(**iface)(unsafe.Pointer(&this))`, which `go vet` accepts
(a direct `unsafe.Pointer(this)` is flagged).

### 8.2 Keeping Go memory valid while Windows holds it

Windows holds raw addresses of `comObject`s. The garbage collector does
not see those, and Go does not promise that heap objects never move. So:

- Each object is pinned with `runtime.Pinner` from creation until its
  last `Release` (the module's `go 1.24` allows it; Pinner is Go 1.21).
- Each live object is also in `live map[*comObject]struct{}`, so it
  stays reachable. `live` has its own mutex, `liveMu`, which is a leaf:
  while it is held the code only touches the map, calls nothing and
  takes no other lock. That is what lets `Release` run from any context
  (8.3). The map doubles as the leak counter in tests.
- Vtables are globals; they never move and are never freed.
- Nothing allocated by Go is ever freed by Windows, and the reverse:
  strings and arrays handed to UIA are allocated with OLE Automation's
  allocator (section 11).

### 8.3 Reference counting

The rule is COM's own: **only an out-parameter carries a new reference.**
A pointer passed *in* to a function is borrowed by that function for the
length of the call; a callee that wants to keep it takes its own
reference.

- A new object starts with one reference, owned by whoever created it.
- The element cache (`map[key]*comObject`, key = window, node ID and
  role) owns one reference per cached element, so the same node always
  yields the same object, and events have a provider to name. `roots`
  owns one reference per root in the same way.
- **Identity rule: an element's runtime ID is its cache key.** Within a
  window the key is (node ID, role) and the runtime ID is
  `{3, hi(ID), lo(ID), role}` (section 4.1), both set when the object
  is created and never changed. So no two objects of a window, live or
  dead, ever report the same runtime ID. This matters beyond tidiness:
  a UIA core may disconnect by runtime ID. Wine's
  `UiaDisconnectProvider` looks up its map by the provider's runtime ID
  and disconnects every node filed under it, so if the old object of a
  role change shared its ID with the new one, disconnecting the old one
  would also cut off the object clients were just given.
- **Out: a new reference.** Every interface pointer written through an
  out-parameter is `AddRef`'d before the method returns, and the caller
  releases it: `QueryInterface`, `GetPatternProvider`, `Navigate`,
  `get_FragmentRoot`, `GetFocus`, `ElementProviderFromPoint`,
  `get_SelectionContainer`, every method that returns a text range, and
  an interface stored in an out VARIANT. Where we pass on a pointer that
  a system function gave us through *its* out-parameter
  (`UiaHostProviderFromHwnd`, `UiaGetReservedNotSupportedValue`), that
  one reference moves to our caller and nothing is added.
- **In: borrowed.** `UiaReturnRawElementProvider`, every `UiaRaise...`
  function, `UiaDisconnectProvider` and `SafeArrayPutElement` borrow the
  pointer. We do not `AddRef` before these calls and do not `Release`
  after them on the callee's behalf.
  - `UiaReturnRawElementProvider`'s provider is an `[in]` parameter.
    Microsoft's `WM_GETOBJECT` sample passes the pointer the control
    owns, with no `AddRef`, and a UIA core that keeps the provider takes
    its own reference (Wine's implementation does exactly that, which
    the review confirmed by reading it). The first draft of this
    document said to `AddRef` first. That would leak one reference per
    `WM_GETOBJECT`; screen readers send that message often, so the root
    would never reach zero and never be unpinned.
  - `SafeArrayPutElement` takes its own reference on an interface
    element and `SafeArrayDestroy` releases it (the documented behaviour
    of a `VT_UNKNOWN` array; its page was not re-read in this sitting,
    so the fake-client test and gate A0 both count references across a
    `GetSelection` array). The references we held while filling the
    array are ours to drop, after the array is built.
- **Keeping an object alive across a call out.** Code that picks an
  object out of a map under a lock and then calls out with it takes a
  temporary reference under the lock (`AddRef` is an atomic add) and
  releases it after the call, with no lock held. Net change: zero.
- `Release` reaching zero: lock `liveMu`, delete from `live`, unlock,
  unpin. The count itself is atomic. `Release` takes no other lock, and
  because of the rule in 9.2 it is never called with one of our locks
  held.
- An object can only reach zero after it has left the cache: the cache
  (or `roots`) holds a reference for as long as the object can be looked
  up, and the entry is removed, under the lock, before that reference is
  released, after the lock. So a lookup never returns an object whose
  count is zero.
- **Dropping cache references.** `Update`, `Remove`, cache eviction,
  `WM_DESTROY` and `Close` do not release anything while they hold a
  lock. They collect the objects that go away into a slice under the
  lock, unlock, and hand the slice to the adapter thread, which
  disconnects and releases each one (8.4).
- A reference count that would go below zero is a bug in the caller or in
  us: the method returns 0 and does nothing else, and a test hook counts
  it.

Tests that pin this (section 12.1, item 9): a fake
`UiaReturnRawElementProvider` is called for 100 `WM_GETOBJECT`s, once as
a core that only borrows and once as a core that takes and later drops
its own reference. In both runs the root's count is the same after as
before, and after teardown `live` is empty.

After `Close`, or after a node disappears, UIA and its clients may still
hold objects. Those objects stay pinned and valid. Once retired they are
dead: they answer `IUnknown`, `get_ProviderOptions`, `GetRuntimeId` and
`get_FragmentRoot` as before and `UIA_E_ELEMENTNOTAVAILABLE` for everything else (section 8.4). They
are freed when the last holder releases. A call can never land in
freed memory, because neither the
object (pinned until zero) nor the vtable (global) goes away first.

### 8.4 Disconnecting

When nodes are removed, a window is removed, or the adapter closes, the
adapter thread calls `UiaDisconnectProvider(provider)` for each cached
element that goes away (Windows 8 and later, looked up with `Find`), then
drops the cache's reference. Both happen with no lock held; the
disconnect borrows the pointer.
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiadisconnectprovider
`UiaDisconnectAllProviders` is **not** used: it acts on every provider in
the process, including ones the app or a second Adapter owns.
https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiadisconnectallproviders

**What a dead object still answers.** An object is marked dead (one
atomic flag) after its disconnect has been issued, or without one when
there is nothing to disconnect (a root). A dead
object keeps answering exactly four things, from values frozen when it
was created, with no lock and no look at any tree:

- `IUnknown`: `QueryInterface` (the same fixed set as ever), `AddRef`,
  `Release`;
- `get_ProviderOptions`: `ProviderOptions_ServerSideProvider`;
- `GetRuntimeId`: the element's `{3, hi, lo, role}`, or NULL for a root;
- `get_FragmentRoot`: the root captured at creation.

Every other method returns `UIA_E_ELEMENTNOTAVAILABLE`. The first draft
and the first revision had a dead object refuse everything, and that
would have made every disconnect a silent no-op: a UIA core has to
identify a provider before it can disconnect it. Wine's
`UiaDisconnectProvider` first builds a node from the provider, which
fails at once if `get_ProviderOptions` fails, then asks for the runtime
ID and returns `E_INVALIDARG` when there is none. Nothing is lost by
answering: Microsoft's Remarks for `UiaDisconnectProvider` say that
after it returns, UIA itself answers clients of that provider with
`UIA_E_ELEMENTNOTAVAILABLE`.

**Order: disconnect first, then mark dead.** Wine's
`UiaDisconnectProvider` does one more thing when the runtime ID starts
with `UiaAppendRuntimeId` (3): it calls `get_FragmentRoot` on the
element and needs a live HWND from that root; if that fails it returns
`E_FAIL` and nothing is disconnected (#51 comment 5920, finding 1).
Decided by the lead (2026-12-12): the adapter thread calls
`UiaDisconnectProvider` on an element **before** it marks the object
dead, so the element still answers everything while the core inspects
it; and `get_FragmentRoot` joins the dead object's frozen identity set:
it answers the root captured when the element was created, so a late
disconnect (after `Close`, or of an element that was already dead) still
identifies itself. A dead object therefore answers four things:
`IUnknown`, `get_ProviderOptions`, `GetRuntimeId` and `get_FragmentRoot`.
The captured root is held by a counted reference for the element's life.

A live root names its host window through `get_HostRawElementProvider`;
a dead root does not, because that call is not in the identity set.
Wine finds the HWND for an element's disconnect through that call on the
element's root, so a root must stay live until its elements are
disconnected. There is one order for each path, and `retire` in
`a11y/uiacom.go` (disconnect, then mark dead) is the element step of all
of them:

- **`Update(win, t)`**: for each element the new tree drops, the adapter
  thread disconnects it, then marks it dead. The root stays live.
- **`Remove(win)`, and `Close` with the window still open**: the adapter
  thread disconnects each of the window's cached elements and marks it
  dead, and only after the last one marks the root dead and releases the
  map's reference. Until the adapter thread reaches a window, its
  objects keep answering from the last tree they were given.
- **`WM_DESTROY`**: the hook marks the root dead at once, under
  `rootsMu`, then calls `UiaReturnRawElementProvider(hwnd, 0, 0, NULL)`
  (section 3.3), and hands the window's elements to the adapter thread,
  which disconnects each one and marks it dead. **Under Wine these
  element disconnects may return `E_FAIL`**: the root is already dead
  and the window is going, so no HWND is found. That is accepted, because
  the `WM_DESTROY` call is the documented cleanup of every provider the
  window has, the HWND cannot be kept alive for the disconnects anyway
  (`UiaDisconnectProvider` cannot be called inside the sent
  `WM_DESTROY`), and the adapter ignores the result: the element is
  marked dead whatever the disconnect returned.

**Roots are not disconnected with `UiaDisconnectProvider`.** A root's
own `GetRuntimeId` is NULL by contract (UIA derives the ID of a window's
root from the HWND through the host provider), a dead root no longer
names its host, and at `WM_DESTROY` the HWND is going away. Under Wine
the call would return `E_INVALIDARG`. The root's cleanup is the
documented one instead: `UiaReturnRawElementProvider(hwnd, 0, 0, NULL)`
from `WM_DESTROY` (section 3.3), after which the adapter thread only
releases the map's reference. For `Remove(win)` and `Close` with the
window still open, the elements are disconnected and marked dead first,
then the root is marked dead and the map's reference is released (the
order above); whatever UIA still
holds of the root stays pinned, answers the identity calls, and goes
when UIA lets go. That is one small object per window.

**The hook stays installed after `Close`** (decided by the lead,
2026-12-12, #51 comment 5919). It is installed once per process, never
removed by `a11y`, and runs in cleanup-only mode when no adapter is
open: `WM_GETOBJECT` returns not handled, so no root is created or
served, and `WM_DESTROY` still calls
`UiaReturnRawElementProvider(hwnd, 0, 0, NULL)` for **every** top-level
window once `UIAutomationCore.dll` is loaded, whether or not `roots` still
holds a root for it (the cleanup must not depend on finding the root in
the map after `Remove`; the call is cheap and harmless for a window with
no provider). A later `Open` takes the same hook back to full mode and
does not call `Set` again. Gate A0 still records the root's count after
teardown, as information only (section 13.1).

`Close` does not unregister the hook (section 3.3). It stops serving new
roots (the hook goes to cleanup-only mode once no adapter is open),
hands every window of this adapter, with its root and cached elements,
to the adapter thread, and returns. The adapter thread disconnects and
marks dead in the order above. **It does not wait for UIA.** The only things it
waits for are the hand-off itself, which is an append to the adapter
thread's queue and cannot block on a client, and an app callback that
is already running (step 3 below). The adapter thread then
works through the list, releases the cache references, uninitializes COM
and ends on its own. `Close` is safe to call twice.

**After `Close` returns, no app callback runs and no action is queued.**
Because objects stay live until the adapter thread reaches them, `Close`
does three things before it returns, in this order, none of which waits
for UIA:

1. It sets the adapter's closed flag (an atomic store). Every action
   method checks it first and returns `UIA_E_ELEMENTNOTAVAILABLE`
   without queueing a `Request` (section 6.2); reads may go on
   answering from the last tree until the object is retired.
2. Under `rootsMu`, it deletes every root bound to this adapter from
   `roots`, so no new `WM_GETOBJECT` reaches this adapter's roots, also while a second adapter keeps the
   hook in full mode. The root objects themselves go to the adapter
   thread with the rest, as above.
3. It waits for an `OnRequest` or `OnActive` call that is already
   running to return. The callback goroutine checks the flags and calls
   the app under one delivery mutex (app code, not a call out of Go, so
   section 9.2 allows it), and `Close` takes and drops that mutex after
   setting the flag. This waits on the app's own callback, never on UIA
   or a client, as the Linux adapter's `Close` waits for its bus
   goroutine. From then on the goroutine drops what is still queued and
   never calls `OnRequest` or `OnActive` again. A callback must
   therefore not call `Close` or `Remove` itself (it would wait for
   itself), nor block waiting for the goroutine that calls them. The
   shared doc comments on `Options.OnRequest` and `Options.OnActive` in
   `a11y.go` state this rule for every platform (a portability rule:
   Linux tolerates `Remove` from a callback today, Windows would
   deadlock) and name `window.App.Post`, which does not block, as the
   safe pattern; each platform's `Remove` and `Close` comments point
   to it.

`Remove(win)` does the same for one window. The adapter keeps one
**window record** per `win` it has a tree for; the window's root and
every element provider made for it point at that record, and every
queued `Request` carries it. `Remove(win)` takes the record out of the
adapter's map and sets the record's removed flag (an atomic store;
action methods on the window's objects then return
`UIA_E_ELEMENTNOTAVAILABLE` without queueing), deletes the window's
root from `roots` under `rootsMu`, and takes and drops the delivery
mutex before it returns; the callback goroutine checks the record each
request carries and drops every request whose record is removed. So no
`OnRequest` for that record starts after `Remove` has returned, even
when a request was queued just before. The window's objects are then
retired on the adapter thread as above. The removed flag is on the
record, not on the `win` number, and is **never cleared**: a later
`Update(win, t)` for the same `win` finds no root in `roots` and no
record in the adapter's map, so it creates a new window record and a
new root. The old record stays removed, so the old objects, until they
are retired, and any request they queued stay refused and are never
delivered against the new tree.

Why no wait (the first draft had a bounded wait of two seconds): while
the app's goroutine is inside `Close` it is not in `Poll`, so the UI
thread serves no messages. `UiaDisconnectProvider` and the `UiaRaise...`
functions may need the window's thread to finish. Waiting for them from
`Close` would then wait for something that cannot happen until `Close`
returns, and every close with a screen reader running would cost the
full two seconds. If the process exits before the adapter thread is
done, nothing is lost: the providers die with the process. If the app
goes on (it closed the adapter, not itself), the disconnects finish at
its next `Poll`; until then an object answers from the last tree it was
given, and once retired it answers as dead objects do (identity calls,
otherwise `UIA_E_ELEMENTNOTAVAILABLE`). A test with a
fake UIA whose calls block
checks that `Close` still returns at once, and the same fake checks
the closing rule above: after `Close` (and after `Remove(win)`), an
action method on a still-live object returns `UIA_E_ELEMENTNOTAVAILABLE`
and queues nothing, a request queued just before is dropped, and
`OnRequest` and `OnActive` are never called after the method returns.
It also calls `Update(win, t)` again after `Remove(win)` and checks that
the old objects still refuse actions, that a request they queued before
`Remove` is never delivered, and that the new root is a different,
live object.

### 8.5 Panics

A Go panic that unwinds through a callback frame into Windows code kills
the process without a usable message. Every thunk therefore recovers,
returns `E_FAIL` (0x80004005) to UIA, and hands the panic value and
stack to the adapter goroutine, which panics with it. A bug still stops
the program, as any Go panic does, but with the original stack. This
mirrors `uiThread.serve`, which passes a UI-thread panic to the app's
goroutine. Decided by the lead (section 14, decision 5): recover, return
`E_FAIL`, re-raise on the adapter goroutine. The recover is the last
deferred call of the thunk, after out-parameters were set to their empty
values, so UIA never reads garbage next to the error.

## 9. Threading

### 9.1 Who calls what, where

| Thread | What runs there |
|---|---|
| App goroutine | `Open`, `Update`, `Remove`, `Close`, `Active`. `Update` swaps the snapshot under the adapter mutex, computes event records, collects the objects that go away, unlocks, and sends both to the adapter thread. It makes no UIA call and releases nothing itself. `Close` hands off and returns without waiting for UIA (8.4). |
| Window UI thread | the hook: `WM_GETOBJECT` (calls `UiaReturnRawElementProvider`, with no lock held) and `WM_DESTROY`. Short, no app code, no waiting on the app goroutine. Runs only while the app is in `Poll`. UIA calls provider methods on this thread too, from inside `UiaReturnRawElementProvider`. |
| UIA's threads (not created by Go) | every provider method. Reads the snapshot under the adapter mutex, copies what it needs, unlocks, then allocates and writes results. |
| Adapter thread (a goroutine locked to one OS thread) | every `UiaRaise...` and `UiaDisconnectProvider` call, and the release of every reference the cache or `roots` gives up. Holds no lock while it does any of them. |
| Adapter callback goroutine | `OnRequest`, `OnActive`, re-raised panics. Separate from the adapter thread so a slow UIA call cannot delay a request. |

### 9.2 Why free-threaded and not `ProviderOptions_UseComThreading`

The enum's page says of `UseComThreading` (0x20): with it, "STA-based
provider implementations will be called back on their own STA thread, and
therefore do not need extra synchronization to safely access resources
that belong to that STA. MTA-based provider implementations will be
called back on some other thread in the MTA, and will require appropriate
synchronization to be added, as is usual for MTA code." Without the
flag, calls arrive on threads UIA chooses and the provider synchronizes
for itself. Answering from an immutable snapshot on UIA's threads is
therefore a supported model.

**It is also the outlier, and this document says so plainly.** The
providers the review could read all set `UseComThreading`: Chromium's
(`ui/accessibility/platform/ax_platform_node_win.cc`, in
`get_ProviderOptions`) and the providers Wine ships itself. No shipping
provider without the flag was found to point at. So the choice is not
taken on trust: gate A0 (section 13) runs a free-threaded provider
against the real UIA core before anything is built on it, and
`UseComThreading` is the fallback, written out below.

radui's case for free-threaded:

- The model is already built for it. Trees are immutable; a provider call
  needs one pointer read under a mutex. The Linux adapter works the same
  way.
- COM threading needs the UI thread to be a COM single-threaded apartment
  (`CoInitializeEx`,
  https://learn.microsoft.com/en-us/windows/win32/api/combaseapi/nf-combaseapi-coinitializeex).
  Package window now sets that up, for the file dialogs (#86): the
  window's UI thread calls `CoInitializeEx` with
  `COINIT_APARTMENTTHREADED|COINIT_DISABLE_OLE1DDE` when the backend
  starts (`comInit` in `window/com_windows.go`, called from
  `window/win32_windows.go`) and `CoUninitialize` when it closes. So the
  UI thread is an STA for the window's lifetime, and the `UseComThreading`
  fallback needs no apartment change in the hook. Holding an STA does
  not by itself make the free-threaded model wrong: the provider still
  does not ask for `UseComThreading`, so UIA does not route calls to
  that STA. Whether a provider object created on an STA thread can be
  called from UIA's other threads without marshaling is a gate A0 check
  (below).
- Nothing a provider method does needs the UI thread: no Win32 window
  call except `ClientToScreen` and `GetDpiForWindow`, which are safe
  anywhere, and no app code.
- With COM threading and a single-threaded UI thread, **every** provider
  call would wait for `Poll`. Free-threaded, our own element methods do
  not.

**What it does not buy: calls are only reliably handled while the app is
in `Poll`.** The first draft said free-threaded calls "are answered while
the app draws". That is true of our own methods and of nothing else. The
window's UI thread waits on a Go channel between `Poll`s
(`window/uithread.go`, the receives in `run` and in the wait loop), not
in a message wait, so it serves messages sent from other threads only
while the app is in `Poll` (or inside a Win32 call that pumps sent
messages). Three things therefore wait for `Poll` whatever our threading
model is:

1. `WM_GETOBJECT` itself. It is a sent message, so a client's first
   contact with a window, and any later request for its root, is
   answered at the next `Poll`.
2. The host provider (`UiaHostProviderFromHwnd`), which supplies the
   root's window properties and the navigation around the window. It
   reads the HWND, and a cross-thread read such as the window text is a
   sent message.
3. `UiaRaise...` and `UiaDisconnectProvider`, which may block on the
   window's thread. That is why they run on the adapter thread and why
   `Close` does not wait for them (8.4).

So the promise is: while the app is in `Poll`, everything is answered;
while it is busy, a client may be held at any of the three points above,
and only calls that stay inside our element objects get through. A
screen reader talking to an app that blocks its loop for a second is
delayed by about that second, as it would be with any toolkit that owns
one UI thread. Table 12.3 item 7 measures it.

**The lock rule: nothing calls out of Go, including `Release` of our own
objects, with any of our locks held.**

- "Our locks" are all of them: `rootsMu` (the `roots` map and each
  root's binding), the adapter mutex (the snapshot pointer and the
  element cache), `liveMu` (the `live` map), each text range's mutex,
  and the event queue's.
- "Calling out" is every `Uia...` function, every OLE Automation
  function (`SysAllocStringLen`, `SysFreeString`, `SafeArray...`,
  `VariantClear`), every method of a COM object that is not ours (the
  host provider), and `Release` of our own objects by any route.
  `AddRef` of our own object is an atomic add and is allowed under a
  lock; the temporary-reference pattern in 8.3 depends on that.
- `liveMu` is the only lock ever taken while another is held, and it
  is a leaf. Creating an object inserts it into `live`, and objects are
  created under `rootsMu` (the hook's "find or create", section 3.3) or
  under the adapter mutex (a cache fill in `Navigate`, `GetFocus` and
  the like). That nesting is safe by construction: while `liveMu` is
  held the code only touches the map, calls nothing and takes no other
  lock (8.2). All the other locks are taken one after another, never
  nested (`Update` locks `rootsMu`, unlocks, then locks the adapter
  mutex; a text range copies its offsets under its own mutex, unlocks,
  then reads the snapshot). So the only lock order is "anything, then
  `liveMu`", and it cannot be got wrong. What the rule forbids is not
  nesting as such: **no lock is held while calling out of Go.**

Why the rule has to be this wide. Go's `sync.Mutex` is not reentrant: a
thread that locks it twice deadlocks against itself. And UIA and OLE
re-enter us on the **same** thread, not only on others:

- Inside `UiaReturnRawElementProvider`, on the UI thread, UIA calls
  methods of the root before returning (it reads the provider options
  while it builds its own node for the provider). A hook that held
  `rootsMu` or the adapter mutex there would deadlock on the first
  `WM_GETOBJECT`.
- `VariantClear` and `SafeArrayDestroy` release the interface pointers
  they hold, UIA may release a provider during a `UiaRaise...` call, and
  cache eviction drops references. Any of these can be the last
  reference, and `Release` at zero locks `liveMu`.
- While a `UiaRaise...` call is in progress, UIA may call a provider on
  another thread and wait for the answer.

How the code keeps the rule: every provider method is "lock, copy,
unlock, then work"; `Update`, eviction, `WM_DESTROY` and `Close` collect
what must be released and release after unlocking (8.3); and every call
out of Go goes through one small wrapper, so there is one place to check.
In tests the wrapper's fake side calls back into the provider (reads a
property, takes and drops a reference) during **every** call out, on the
calling goroutine, so a lock held across any call out deadlocks the test
at once instead of once in a thousand runs on a user's machine (section
12.1, item 10).

Fallback, if gate A0 or a later run on Windows shows free-threaded calls
misbehaving: set `UseComThreading`; no apartment change is needed, because package
window already makes the UI thread an STA (above). The providers keep their locking, and the lock rule
above already covers calls that arrive on the UI thread, so this is a
small change, not a redesign. Its cost is the one named above: every
provider call, not only the three cases, then waits for `Poll`. The
first-run check that decides is table 12.3 item 2.

### 9.3 Go specifics

- Callbacks on threads Go did not create are supported on Windows: the
  runtime attaches such a thread for the duration of the callback. The
  window procedure already relies on callbacks while the Go thread is
  inside a system call.
- The adapter thread calls `runtime.LockOSThread` and
  `CoInitializeEx(COINIT_MULTITHREADED)` once, so every event comes from
  one thread with a defined COM state, whatever goroutine `Update` ran
  on. The Microsoft pages for the `UiaRaise...` functions put no
  restriction on the calling thread (the review read them too); this
  arrangement is the conservative reading and is item 3 of the first-run
  checklist.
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
| `IScrollProvider::SetScrollPercent(double, double)` | 5 words: this, h low, h high, v low, v high | this RCX, **h XMM1, v XMM2**: trampoline | this X0, **h D0, v D1**: trampoline |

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

`SetScrollPercent` is the two-double form without the out argument.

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

The method table (section 12.1) declares, per method and per
architecture, the number of words and which slots use a trampoline. One
table, three columns, one test.

### 10.1a Trampoline files and what checks them on each architecture

The lead allowed the assembly on the condition that it stays minimal
and has tests that compile on every architecture (section 14, decision
4). The files:

| File | Contents |
|---|---|
| `uiatramp_windows_amd64.s`, `uiatramp_windows_arm64.s` | the three trampolines and what publishes their addresses. Nothing else. |
| `uiatramp_windows_amd64.go`, `uiatramp_windows_arm64.go` | the Go side of exactly those symbols: body-less `func` declarations for the trampolines, `var` declarations for the entry words and for the `thunk` words the assembly jumps through, and `trampEntry(slot) uintptr` |
| `uiatramp_windows_386.go` | the stub: the same `trampEntry` name, returning the plain `NewCallback` address, because 386 needs no trampoline |
| `uiatramp_windows_test.go` (no architecture tag) | refers to `trampEntry` for every slot the method table marks as a trampoline on the current `GOARCH`, and fails if the table and the files disagree (a slot marked with no entry, or an entry no slot uses) |
| `uiacom_test.go` (no tag at all, runs on Linux) | for each of 386, amd64, arm64: the method table's word counts and trampoline marks equal the golden table. This one needs no Windows and no assembler |

What proves what:

- **Assembles and links on every architecture: CI, on every push.** The
  `desktop` job in `.forgejo/workflows/ci.yml` on main (02f5569, the
  step "build + vet every desktop target") runs `go build ./...` and
  `go vet ./...` with `CGO_ENABLED=0` for eight targets, among them
  `windows/amd64`, `windows/arm64` and `windows/386`. The build
  assembles each `.s` file and resolves its symbols against the Go
  declarations; vet's `asmdecl` check compares the assembly with those
  declarations, and vet type-checks the test files, so
  `uiatramp_windows_test.go` is compiled for all three. (The review's
  note that CI vets only `windows/amd64` describes the vet step of the
  `test` job, which lists five targets; the `desktop` job, added by
  issue #53, covers the rest.) An architecture whose file is missing or
  has a misspelled symbol fails that job.
- **The 386 word forms: a native test.** Joining two words into a
  double and four into a `UiaPoint` is plain Go and runs on linux/386
  in the existing 386 test step.
- **That the register moves are right: only real Windows, at gate A0.**
  No build, vet or Linux test can show that `x` really arrives in XMM1.
  Section 13 says why a Go self-call cannot show it either.

Slice 3's own gate adds the three Windows `go vet` runs locally, so a
failure is seen before the push, not after.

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
	vt   uint16
	_    [3]uint16
	data [2]uintptr // I4, BOOL, R8, or a pointer, in the low 8 bytes
}
```

The first draft ended the struct with a padding array of
`2*unsafe.Sizeof(uintptr(0)) - 8` bytes after a `uint64`. On 386 that
array has size zero, and Go pads a struct that ends in a zero-size field
(so that the address of the field cannot point past the object), which
made the struct 20 bytes there (24 on amd64). No zero-size field may be
last. Two words give 16 bytes on 386 and 24 on 64-bit, with `data` at
offset 8 in both. The code reads and writes the value only through the
accessors `val()` and `set()`, as one 64-bit access to the low 8 bytes
of `data` (both words on 386, the first on 64-bit).

Alignment differs on 386: Go aligns this struct to 4 bytes there, C
aligns `VARIANT` to 8. Sizes and offsets still match, so this is
correct wherever Windows reads a `variant` through a pointer we hand it
or one it hands us (an out parameter, a `SAFEARRAY` element): the
fields sit at the same offsets, and x86 does not fault on an 8-byte
read at a 4-byte-aligned address. It would be
wrong inside a larger Go struct that Windows reads, where C would put
the `VARIANT` at an 8-byte offset: a `variant` must never be embedded in
one. Nothing does that today. The implementation is `variant` in `a11y/uiavariant.go` on
main, and `TestUIALayout` pins the sizes and offsets, which is what
caught this.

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
  `VT_UNKNOWN` 13 (all six checked against `wtypes.idl` in the review,
  #51 comment 5920). Write the whole structure, zeroing first.
- VARIANTs we pass to `UiaRaiseAutomationPropertyChangedEvent` stay ours:
  `VariantClear` both after the call. `VariantClear` and
  `SafeArrayDestroy` can release interface pointers, so like every call
  out they are made with no lock held (section 9.2).
  https://learn.microsoft.com/en-us/windows/win32/api/oleauto/nf-oleauto-variantclear
- Every out pointer is checked for NULL (`E_INVALIDARG`) before writing,
  and set to its empty value before any work, so an early error return
  never leaves garbage.

The DLLs (`UIAutomationCore.dll`, `oleaut32.dll`, `ole32.dll`) are loaded
with radlib's `win32.NewDLL`/`Proc`/`Find`, which load from the system
directory. These procs stay unexported in `a11y` for now. They move to
radlib's `sys/com` when that package exists, through a radlib PR
(section 14, decision 2).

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
9. **Borrowed references.** The fake `UiaReturnRawElementProvider` is
   driven through 100 `WM_GETOBJECT`s, once borrowing only and once
   taking and later dropping its own reference: the root's count ends
   where it started and `live` is empty after teardown. The same check
   runs for a `UiaRaise...` fake, for `UiaDisconnectProvider`, and for a
   `VT_UNKNOWN` array built with the fake `SafeArrayPutElement`.
   The fake `UiaDisconnectProvider`, here and in item 10, behaves as a
   real core does: it calls `get_ProviderOptions`, queries for the
   fragment interface and calls `GetRuntimeId` on the provider it is
   given, calls `get_FragmentRoot` as well when the ID starts with 3
   (as Wine does) and requires an answer, fails (and fails the test) when either call fails or the ID
   is NULL, and then cuts off every provider it has filed under that
   runtime ID. A provider handed to it by `retire` is still live (the
   adapter disconnects before it marks dead), so the fake also asks one
   non-identity method, `get_HostRawElementProvider`, and counts the
   disconnects where it was refused; that count must stay zero. That
   holds after `WM_DESTROY` too (section 8.4): the element is still live
   when `retire` disconnects it, and only its root is dead. The fake
   asks `get_HostRawElementProvider` of the provider itself and does not
   follow `get_FragmentRoot` to the root, so it does **not** model
   Wine's `E_FAIL` on that path (no HWND found through a dead root);
   gate A0 is where that shows. A provider that is already dead when it
   is disconnected (tested directly, by calling `disconnect` on an
   element already marked dead) must still identify itself through the
   identity calls. The test also asserts that no root is ever passed to
   it.
10. **The lock rule.** Every call out of Go goes through one wrapper.
    In these tests its fake side re-enters the provider on the calling
    goroutine during every call out (reads a property, takes and drops a
    reference, sometimes the last one). A lock held across any call out
    deadlocks, and the test's deadline turns that into a failure that
    names the call. Covered paths: the hook for `WM_GETOBJECT` and
    `WM_DESTROY`, `Update` with nodes removed, cache eviction, `Remove`,
    `Close`, each event kind, and `VariantClear` of a VARIANT holding
    our object.
11. **`Close` does not wait.** With a fake UIA whose calls block until
    the test lets them go, `Close` returns at once and a second `Close`
    is harmless.
12. **Fixed interface set.** For every role, `QueryInterface` gives the
    same answers before and after state changes that turn a pattern on
    or off; `GetPatternProvider` follows the state; a kept pattern
    pointer returns `UIA_E_INVALIDOPERATION` once the pattern no longer
    applies. Password: `get_Value` returns the error and writes NULL.
    **Role change:** a node keeps its ID and changes role between two
    trees. The old and the new object differ, their runtime IDs differ
    (same first three ints, different role), the records are
    `ChildRemoved` with the old ID then `ChildAdded` (or one
    `ChildrenInvalidated` on the parent), and after the fake core
    disconnects the old object by its runtime ID the new one still
    answers every call while the old one answers only the identity
    calls. A walk over each tree finds no two objects with the same
    runtime ID.
13. **Per-architecture bookkeeping** (section 10.1a): the method
    table's word counts and trampoline marks for 386, amd64 and arm64
    against the golden table.

### 12.2 On Windows, automated (not in CI: there is no Windows runner)

CI builds and vets `windows/amd64`, `windows/386` and `windows/arm64`
(the `desktop` job, section 10.1a) but runs nothing there. An in-process
end-to-end test, behind `RADUI_E2E=1` like the macOS one, runs on Josh's
PC. A first, smaller version of it with a hard-coded provider is gate A0
(section 13); the full one comes with slice 4:

- make a window with package `window`, open the adapter, send a tree;
- **keep the app goroutine in `Poll` for as long as the client works.**
  `ElementFromHandle` sends `WM_GETOBJECT`, and the host provider reads
  the window with sent messages; both are served only while the app is
  in `Poll` (section 9.2). A test that starts the client and then waits
  for it on a channel hangs. So the test's main goroutine runs the
  `Poll` loop, the client runs on its own goroutine and thread and
  reports back by posting to the app queue (`App.Post`), and a deadline
  fails the test instead of letting it hang;
- on a separate OS thread initialized as a multithreaded apartment (the
  client threading page says a client must not call UIA from the UI
  thread of the window it inspects:
  https://learn.microsoft.com/en-us/windows/win32/winauto/uiauto-threading),
  create the real UIA client (`CUIAutomation`), get the element from the
  window handle, walk it, read properties, invoke a button, set a slider
  (exercises the amd64 trampoline), hit-test a point (the other
  trampoline), listen for a focus event;
- assert the same things as the fake client, and that every reference
  count is back at its start after the client lets go.

The test client is client-side COM written in Go and needs care of its
own: calling `IUIAutomationRangeValuePattern::SetValue(double)` through
`syscall.SyscallN` passes the double correctly on 386 (two stack words)
and on amd64 (the runtime copies the first four arguments into the XMM
registers as well), but not on arm64, where `SyscallN` loads no
floating-point register. On arm64 the client either gets a small
test-only assembly helper or leaves that call to the hand check in
Inspect. `ElementFromPoint` takes a `POINT` of two integers on the
client side, so it needs nothing special; the UIA core turns it into
the two doubles our provider receives.

This is the test that proves the thunks, trampolines, allocator and
threading, with two limits. It is in-process, and UIA may then take a
shorter path than the cross-process one Narrator and NVDA use, so
Inspect or Accessibility Insights, which are separate processes, stay
part of gates A0 and A. And it cannot replace a screen reader. It is also the first thing to try under Wine, which has a
partial `uiautomationcore`; a Wine pass would be evidence, not proof.

### 12.3 First run on real Windows: the open facts and their fallbacks

| # | Question | Fallback if the answer is no |
|---|---|---|
| 1 | ~~Does `UiaReturnRawElementProvider` work when the UI thread never initialized COM?~~ No longer applies: the window's UI thread is an STA for its lifetime (`comInit`, section 9.2). Gate A0 checks the STA case instead (13.1). | n/a |
| 2 | Do free-threaded provider calls arrive and return correctly on UIA's threads, with Go callbacks? (radui is the outlier here, section 9.2. Answered at gate A0.) | `UseComThreading` and a single-threaded apartment on the UI thread (section 9.2); every provider call then waits for `Poll` |
| 3 | Do events raised from the adapter thread reach Narrator and NVDA? | raise from the UI thread: the hook also handles a private posted message and drains the queue there |
| 4 | Does NVDA choose UIA for the window class `RaduiWindow`, and Narrator read it, with every `WM_GETOBJECT` forwarded unfiltered (section 3.3)? | answer only `UiaRootObjectId`, as Microsoft's sample does, and leave the rest to `DefWindowProc` |
| 5 | Do the trampolines deliver the exact doubles on amd64? on 386 under WOW64 (no trampoline, word forms)? on arm64 if a machine exists? (Answered at gate A0.) | arm64 stays Experimental and says so |
| 6 | Does `UiaDisconnectProvider` return promptly from the adapter thread while the app is in `Poll`? | skip disconnect, rely on `UIA_E_ELEMENTNOTAVAILABLE` |
| 7 | How long does Narrator wait when the app is busy (not in `Poll`) for 1 s: about 1 s, or does it give up on the window? Measure with a test app that sleeps in its loop. | none needed if it is about 1 s. If Narrator drops the window, document that apps must not block their loop, and consider waking the UI thread's message pump from the adapter |
| 8 | Does closing the adapter with Narrator running return at once, and does the app exit cleanly (section 8.4)? | none: `Close` already does not wait; a failure here is a bug to fix |

Tools for looking at the provider without a screen reader:
Accessibility Insights for Windows
(https://learn.microsoft.com/en-us/windows/win32/winauto/accessibility-insights)
and Inspect
(https://learn.microsoft.com/en-us/windows/win32/winauto/inspect-objects).

## 13. Slices

Sizes: S is up to half a day, M one to two days, L three to five days,
for the role named. "Hand test" means Josh on a real Windows PC with
Narrator and NVDA. Hand tests are batched into four sessions (gates A to
D), not one per slice, because one person does them all. Before them
comes gate A0, which needs no screen reader.

| # | Slice | Role, size | Depends on | Tests | Narrator/NVDA hand test |
|---|---|---|---|---|---|
| 1 | `internal/winhook` and the calls in `window.globalProc` | senior, S | none | unit test on Linux; window tests unchanged | No. Automated only. |
| 2 | COM core, no tag: `variant`, GUIDs, `comObject` with the fixed interface set per role, borrowed-reference and lock rules (sections 8.3, 9.2) with the call-out wrapper, method table, `oleAlloc` with fake, fake client harness, golden vtable table | senior, M. Junior: type the golden table and identifier constants from the SDK header, with the layout test | none | 12.1 items 1, 2 (IUnknown only), 3, 9, 10, 13 | No |
| 3 | Windows binding: DLL procs, real `oleAlloc`, `NewCallback` wrapping, trampolines for amd64 and arm64 with their per-architecture files (section 10.1a), 386 word forms; the gate A0 smoke test | senior, M | 1 (for A0), 2 | cross-builds and `go vet` for the three Windows targets; Linux tests of decoding; the A0 test compiles on all three | **Gate A0** (no screen reader): the `RADUI_E2E=1` smoke test and a look in Inspect, see below |
| 4 | Adapter skeleton: `Open(ctx, *Options)`, `Update`, `Remove`, `Close`, `Active`; root and element providers (Simple, Fragment, FragmentRoot); role and property tables; geometry and hit test; `open_other.go` tag becomes `!linux && !darwin && !windows`; full E2E test | senior, L. Junior: role-table test | 1, 3, gate A0 passed, and #5 merged (section 14, decision 7) | 12.1 items 2, 4, 6, 11; 12.2 | **Yes, gate A.** First contact: the rest of table 12.3, then "Narrator and NVDA can move through examples/widgets and say each control's name and type", and the same tree in Inspect or Accessibility Insights. Short, about 30 minutes. |
| 5 | Events: split the Linux adapter's `diff` into a pure comparison plus emitters (section 7; the Linux tests are the guard and must pass unchanged), adapter thread, focus, property and structure changes, disconnect | senior, M | 4 | 12.1 item 5; `go test -race ./a11y` on Linux before and after the split; E2E focus event | **Yes, gate B** (with 6 and 7) |
| 6 | Patterns A: Invoke, Toggle, ExpandCollapse, SelectionItem, Selection | senior, M. Junior: `patternsOf` table test | 4 | fake client per pattern | **Yes, gate B** |
| 7 | Patterns B: Value (including the password rule, section 4.2), RangeValue | senior, S | 4 | fake client, 12.1 item 12; E2E slider | **Yes, gate B**: one session for 5, 6, 7: focus is followed with Tab, state changes are spoken, buttons, checkboxes, radios, tabs, lists, trees, sliders and combo boxes can be operated from the screen reader; a password field is announced as one and its content is not read |
| 8 | Text: move the shared text helpers out of `atspi_linux.go` and `nsax_darwin.go` into an untagged file (no behaviour change, Linux and macOS tests are the guard), then `ITextProvider`, `ITextRangeProvider`, text events | senior, L | 7 | 12.1 items 2, 7 | **Yes, gate C.** The longest session: reading by character, word and line in a text field and a text area, selection, typing echo, in both screen readers. |
| 9 | Tables: Grid, Table, GridItem, TableItem | senior, M | 6 | fake client | Yes, folded into gate D |
| 10 | Announcements (alerts, tooltips, menus), package doc, `Options` doc comments, `docs/desktop-testing.md` Windows section (remove "Narrator reads nothing (#51)"), a `NARRATOR_CHECKLIST.md` modelled on `VOICEOVER_CHECKLIST.md`, DECISIONS.md lines for what the gates found, release notes | senior S for code; junior M for the checklist and docs | 5 | diff tests | **Yes, gate D:** the full numbered checklist. Passing it is what removes "Experimental". |

Parallel work: 1 and 2 at once. After 4: slices 5, 6 and 7 touch
different functions and can run side by side if each keeps to its own
file (`uiaevents.go`, `uiapatterns.go`); slice 5 alone touches
`atspi_linux.go`. 9 is independent of 8. Slices 1 to 3 start now; slice
4 waits for #5 (section 14, decision 7).

Each slice builds for every desktop target and leaves Windows behaviour
unchanged until slice 4 switches `Open` over, so slices 1 to 3 are safe
to merge before any hand test: nothing reaches their code in a shipped
build.

### 13.1 Gate A0: the riskiest unknowns, at the end of slice 3

The first draft had its first contact with real Windows at gate A, after
slice 4: about a week of work, and blocked on #5 as well. But three of
the open facts in table 12.3 need neither `Open` nor #5: whether
`UiaReturnRawElementProvider` works on a UI thread that never
initialized COM (item 1, now moot: the UI thread is an STA), whether free-threaded Go callbacks work at all
(item 2, where radui is the outlier), and whether the trampolines
deliver their doubles (item 5). Gate A0 answers those three as soon as
the code that they could break exists.

What it is: a test in package `a11y`, behind `RADUI_E2E=1`, Windows
only, built from slices 1 to 3 and nothing else.

- A window from package `window`, and a **hard-coded provider**: a root
  and one child that serves RangeValue, written directly on the COM
  core (no `Tree`, no `Open`, no adapter), returned from the
  `internal/winhook` hook.
- A real UIA client (`CUIAutomation`) on its own multithreaded-apartment
  thread, while the test's main goroutine stays in `Poll` (section
  12.2). It gets the element from the window handle, walks to the
  child, reads its name and control type, calls
  `RangeValue.SetValue(0.375)` and `ElementFromPoint` with known
  coordinates, and lets go of everything.
- The provider records what arrived and on which thread. The test
  asserts the exact double in `SetValue` and the exact `x` and `y` in
  `ElementProviderFromPoint`. On arm64 the `SetValue` call comes from
  Inspect instead (section 12.2).
- Pointers from `UiaHostProviderFromHwnd`, obtained on the UI thread
  (an STA), are **called from UIA's threads**: the test makes the real
  core call the root's `GetEmbeddedFragmentRoots` / host-provider
  navigation from its own threads and asserts that the calls return the
  expected values and not `RPC_E_WRONG_THREAD` or a hang. The raw
  interface pointer is not marshaled, so this must be shown, not
  assumed. If it fails, the host provider is fetched and used only on
  the UI thread, or the fallback in 9.2 applies.
- The thread of each call is **recorded, not asserted**: the log says
  which calls arrived on the UI thread and which did not, and goes into
  the DECISIONS.md entry. Nothing depends on the answer, because the
  lock rule covers both cases, and how an in-process client's calls are
  routed is UIA's choice.
- References, against the real core (this also checks the
  borrowed-reference rule). The real core may keep the root until the
  `WM_DESTROY` call `(hwnd, 0, 0, NULL)`, and releases from another
  apartment can land late, so "every count back at its start right
  after the walk" could fail with no leak. The test asserts two things
  instead: the client's walk is repeated 20 times and no object's count
  grows from one repetition to the next; and after the window is
  destroyed, plus a short wait with the message loop running (up to two
  seconds, polling), the child's count is back at what the provider
  itself holds. The root's count at that point is recorded as well.
- Removal: the provider drops its child; on the adapter thread it raises
  `ChildRemoved`, then calls `UiaDisconnectProvider` on the child, then
  marks it dead (`retire`, section 8.4). The test asserts the disconnect
  returned `S_OK`, and that the client's kept pointer to the child, and
  a fresh walk from the root, then give "not available" or no child.
- Then by hand, about 15 minutes on Josh's PC: open the same test
  window in Inspect or Accessibility Insights (a separate process, so
  the cross-process path is exercised), see the root and the child with
  their properties, hover the child (hit testing through the
  trampoline), set the range value from the tool, then trigger the
  removal and see the child gone or shown as not available in the tool.
  Run it as
  `windows/amd64` and again as `windows/386` on the same PC (WOW64); on
  arm64 if a machine exists.

It costs no calendar time: slice 4 is waiting for #5 anyway. Its result
goes into DECISIONS.md (which of items 1, 2 and 5 held, which fallback
was taken), and slice 4 does not start on top of slice 3 until it has
passed or the fallback is in.

**Why a Go self-call is not a substitute.** It is tempting to test a
trampoline without Windows' help by calling the vtable slot from Go with
`syscall.SyscallN` and checking what the callback received. That test
proves nothing:

- On amd64, `SyscallN` copies each of the first four arguments into the
  integer register **and** into the matching XMM register
  (`internal/runtime/syscall/windows/asm_windows_amd64.s` in go1.26.12:
  "Floating point arguments are passed in the XMM registers. Set them
  here in case any of the arguments are floating point values"). So the
  bits of `x` are already in RDX when the trampoline runs, its move
  from XMM1 changes nothing, and the test passes with the trampoline
  deleted. A real caller compiled for the platform convention puts a
  double argument in XMM1 only, and leaves RDX holding whatever it held
  before.
- On arm64, `SyscallN` loads no floating-point register at all, so a
  self-call cannot put a double where the trampoline looks for it. The
  test would fail with a correct trampoline, or pass by accident on
  stale register contents.
- And it could only ever run on Windows, so it would not be in CI
  either.

Only a caller that follows the C calling convention shows that the
moves are right, and the UIA core is such a caller. That is why the
trampolines are proved at gate A0, on real Windows, and why CI's part is
limited to "assembles, links and matches its declarations" (section
10.1a).

## 14. Decisions and risks

### Decisions

The first draft asked the lead eight questions. They were answered in
issue #51, comment 5775 (2026-12-12), and are decisions now. Do not
reopen one without new evidence. The matching lines are in DECISIONS.md.

1. **Exported API: none changes; documentation only.** `Options.Native`
   is required on Windows as on macOS, and `Open` returns an error
   wrapping `ErrUnsupported` when it is nil. The doc comments change:
   `Native` is "required on macOS and Windows"; on Windows `OnRequest`
   and `OnActive` run on the adapter's goroutine and
   `Update`/`Remove`/`Close` may be called from any one goroutine; the
   package doc lists Windows. `go run ./internal/apicompat -only-breaks`
   stays at 0.
2. **Where the COM code lives.** It stays unexported in `a11y` for now.
   When radlib has a `sys/com` package (PLAN.md plans one for OLE drag
   and drop and `IFileDialog`), the shared parts (`variant`, GUID, BSTR,
   vtable building) move there **through a radlib PR**, and `a11y`
   imports them. Nothing is copied between the repositories outside that
   PR.
3. **Scroll pattern: out of 1.0.** `IScrollProvider` needs new fields on
   `a11y.Node` and a request kind. Those are additive, so they can come
   in a minor release after 1.0 without breaking anything. Done in 0.4
   (radgo #65, sections 4.4 and 6.3).
4. **Go assembly is allowed.** The trampolines are pure Go toolchain
   input with no cgo, and radlib's `sys/ffi` already ships `.s` files.
   Conditions: keep them minimal, and have tests that compile on every
   architecture. Section 10.1a is the plan for that: one small `.s` file
   per 64-bit architecture, Go declarations beside each, a 386 stub, an
   untagged test, and CI's `desktop` job building and vetting
   `windows/amd64`, `windows/386` and `windows/arm64` on every push.
5. **Panics inside COM callbacks:** recover, return `E_FAIL` to UIA, and
   re-raise on the adapter goroutine (section 8.5).
6. **The `window` hook.** `window.globalProc` calls into the internal
   package (section 3.2). Subclassing the HWND from `a11y` stays the
   fallback.
7. **Order.** Slices 1 to 3 start now. Slice 4 waits for #5 (owned by
   the 1.0 lead) to merge, so it is written once against
   `Open(ctx, *Options)`.
8. **32-bit is supported and required for 1.0** (PROJECT.md on main).
   `windows/386` is covered throughout: the stdcall word counts in
   section 10, the layout tests, the native linux/386 test step, CI's
   build and vet, and the WOW64 run at gate A0. A 32-bit Windows
   installation with a screen reader may not be available to anyone;
   the 386 build on 64-bit Windows is the test that will actually be
   run, and the release notes say so.

Decided in review (#51 comment 5807) and binding on the slices in the
same way:

9. **References:** only out-parameters carry a new reference;
   `UiaReturnRawElementProvider`, every other `Uia...` call and
   `SafeArrayPutElement` borrow (section 8.3).
10. **Locks:** nothing calls out of Go, including `Release` of our own
    objects, with any of our locks held; `live` has its own leaf mutex
    (sections 8.2, 9.2).
11. **`QueryInterface`** answers a fixed set per role;
    `GetPatternProvider` checks state (section 4.2).
12. **Gate A0** at the end of slice 3 comes before anything is built on
    the Windows binding (section 13.1).

Decided by the lead after the slice reviews (#51 comments 5919 and 5920,
2026-12-12):

13. **The hook stays installed after `Close`** (was Risk 10). Cleanup-only
    mode: `WM_GETOBJECT` not handled, `WM_DESTROY` still returns the
    window's providers for every top-level window (section 8.4). A root
    that UIA holds after `Close` is expected to be released when its window
    is destroyed: the reference page promises only that UIA lets go of
    the raised-event map for the window, not that the root is freed. Gate A0 records the root's count as information only.
14. **`variant` is `vt uint16; _ [3]uint16; data [2]uintptr`** (section
    10.3): 16 bytes on 386, 24 on 64-bit.
15. **Disconnect before marking dead, and `get_FragmentRoot` is in the
    dead object's identity set** (sections 4.1, 8.4). A window's elements
    are disconnected and marked dead before its root is marked dead, on
    every path except `WM_DESTROY` (section 8.4).

### Risks

1. **Nothing here has run on Windows.** Table 12.3 is the list of facts
   that could force a change. Gate A0 finds out about the three riskiest
   (COM on the UI thread, free-threaded callbacks, trampolines) at the
   end of slice 3; gate A covers the rest after slice 4.
2. **A wrong vtable slot or 386 word count crashes the process, or the
   screen reader's view of it.** Mitigation: the golden table test, and
   the E2E client before any screen reader.
3. **windows/arm64 may never be hand-tested.** It builds, is vetted in
   CI, and its trampoline is four instructions, but whether the moves
   are right is unproved until someone runs gate A0 on an arm64 machine.
   It stays Experimental until then.
4. **Native popups** (`desk/win-popups`, not merged) put menus in their
   own HWNDs while their nodes stay in the parent window's tree. Keyboard
   use works (focus events name the element). Mouse and touch exploration
   over a popup will hit the popup's HWND, which has no provider, so the
   item under the pointer is not read, and each open popup shows in the
   desktop tree as an extra empty window. Fix after #49 and #51 are
   merged by having the popup's HWND answer WM_GETOBJECT with a host
   provider that reports the popup as a fragment of the owner's root
   (review 2, U2; known gap in README until then).
5. **NVDA and MSAA.** NVDA uses UIA for a window when it finds a
   server-side provider; some older tools use only MSAA. With unfiltered
   forwarding (section 3.3) UIA can answer them from our provider, but
   they do not make the adapter active by themselves. Item 4 of table
   12.3.
6. **A busy app delays the screen reader.** Requests for the root, the
   host provider's window reads and event delivery are handled only
   while the app is in `Poll` (section 9.2). An app that blocks its loop
   blocks its screen-reader users for as long. Item 7 of table 12.3
   measures it.
7. **A slow or hung client** can delay the adapter thread. The queue is
   bounded and `Close` does not wait for UIA (section 8.4), so the app
   is not held; events may be dropped to a full re-read.
8. **A second Adapter in one process** shares the hook and the per-HWND
   roots; each window belongs to the adapter that last sent it a tree.
   Supported but untested by widget, which opens one.
9. **Free-threaded is the road less travelled** (section 9.2). If gate
   A0 fails on it, the fallback costs responsiveness, not a redesign.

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
- Go: `runtime/syscall_windows.go`, `runtime/wincallback.go` and
  `runtime/zcallback_windows.go` of go1.26.12 (callback argument rules,
  the limit of 2000 callbacks), and
  `internal/runtime/syscall/windows/asm_windows_amd64.s` and
  `asm_windows_arm64.s` (what `SyscallN` loads into which registers,
  section 13.1).

Added in the revision, from the review (#51 comment 5807). The reviewer
could not reach learn.microsoft.com either and read Microsoft's own
documentation sources instead; the passages quoted in this document were
re-read from those copies in this sitting:

- Microsoft's documentation sources on GitHub, `MicrosoftDocs/sdk-api`
  (`ProviderOptions`, `UiaReturnRawElementProvider` and its Remarks on
  filtering, `UiaDisconnectProvider`, `UiaRaiseAutomationEvent`,
  `UiaRaiseStructureChangedEvent`, `GetRuntimeId`,
  `get_BoundingRectangle`) and `MicrosoftDocs/win32` (the `WM_GETOBJECT`
  how-to sample, the control type pages for Edit and Window, the
  threading page).
- Chromium, `ui/accessibility/platform/ax_platform_node_win.cc`: sets
  `ProviderOptions_UseComThreading`, maps its dialog role to the Window
  control type, answers `UIA_FullDescriptionPropertyId`. Facts about
  what a shipping provider does; no code taken.
- Wine's `uiautomationcore` (IDL, header and implementation): that a
  UIA core takes its own reference on the provider it is handed, calls
  the provider during `UiaReturnRawElementProvider`, and honours
  `UseComThreading`; and the value of `UIA_E_NOTSUPPORTED`. **Facts
  only.** Wine is LGPL. Nothing from it is copied or adapted into this
  document or may be into the code, and the implementation is written
  from Microsoft's documentation and the SDK header.
- `.forgejo/workflows/ci.yml` on main 02f5569 (the `desktop` job).

Cited but not opened in this sitting (addresses follow the same scheme as
the pages above and were not fetched; the sandbox blocks direct access to
learn.microsoft.com, and only the pages listed above were read through
the search tool): the per-interface pages in section 4, the identifier
pages in sections 5 and 7, the OLE Automation function pages in section
11 (including `SafeArrayPutElement`), the three calling-convention pages
in section 10, and the `winuser.h` pages. Slice 2 should open each one
while typing the constants and fix any address that has moved.

## 16. What the revision changed

For readers of the first draft (43770f8). Each item names the review
comment's number (#51 comment 5807) or the lead's answer (comment 5775).

| Where | Change | From |
|---|---|---|
| 8.3, 3.3, 4.1, 4.3, 11 | Only out-parameters carry a new reference. `UiaReturnRawElementProvider`, all `Uia...` calls and `SafeArrayPutElement` borrow. Test over 100 `WM_GETOBJECT`s | review 1 |
| 9.2, 3.3, 8.2, 8.3, 8.4, 9.1 | Lock rule widened to every lock and every call out, `Release` included; `live` has its own leaf mutex, the only one taken under another; collect under the lock, release after | review 2 |
| 8.5 | `E_FAIL`, not `E_UNEXPECTED` | lead 5 |
| 10.1a, 12.1 | Per-architecture trampoline files and tests; what CI proves | lead 4, review 3 |
| 14 | Questions rewritten as decisions; DECISIONS.md lines added now, not in slice 10 | lead 1 to 8, review 3 |
| 9.2, 8.4, 12.3 | Calls are reliably handled only while the app is in `Poll`; `Close` does not wait for UIA; latency row | review 4 |
| 9.2, 1 | Free-threaded is stated as the outlier; `UseComThreading` fallback and its cost | review 5 |
| 4.2, 8.1, 5.1 | Fixed `QueryInterface` set per role; `GetPatternProvider` checks state | review 6 |
| 4.2, 5.1 | Password serves Value with `get_Value` returning an error; Text gaps recorded | review 7 |
| 13, 13.1 | Gate A0 at the end of slice 3; why a Go self-call cannot prove a trampoline | review 8 |
| 12.2 | E2E keeps the app goroutine in `Poll`; in-process limits; arm64 client note | review 9 |
| 3.3, 12.3 | Unfiltered `WM_GETOBJECT` forwarding is the default, filtered the fallback | nit 10: taken |
| 5.1, 5.2 | `RoleDialog` as Window without Window/Transform patterns recorded as a deviation, with the additive fix named | nit 11: deviation recorded; `IWindowProvider` not served, reasons in 5.1 |
| 4.3 | Reference on the reserved not-supported value | nit 12: taken |
| 5.2 | `UIA_FullDescriptionPropertyId` | nit 13: not for 1.0, reason in 5.2 |
| 12.2, 10.1a | CI statement kept and sourced: main's `desktop` job does vet all three Windows targets | nit 14: checked against main, the sentence was right |
| 7, 13 | `diff` is a method that emits; slice 5 splits it under the Linux tests | nit 15: taken |
| throughout | "(from memory)" markers removed | nit 16: taken |

Second revision, for the re-review in #51 comment 5826 (against a5ed3b7):

| Where | Change | From |
|---|---|---|
| 8.4, 3.3, 4.1, 8.3, 12.1 items 9 and 10, 13.1 | A dead object still answers `IUnknown`, `get_ProviderOptions` and `GetRuntimeId` from values frozen at creation, so `UiaDisconnectProvider` can identify it; everything else is `UIA_E_ELEMENTNOTAVAILABLE`. Roots are not passed to `UiaDisconnectProvider`; their cleanup is the `WM_DESTROY` call. The fake disconnect calls the identity methods; gate A0 removes the child | 5826 A |
| 4.1, 4.2, 8.3, 7, 12.1 item 12 | Runtime ID is `{3, hi, lo, role}`, equal to the cache key; a role change is `ChildRemoved` (old ID) plus `ChildAdded`; fake-client test for it | 5826 B |
| 9.2 | `liveMu` is the only lock taken under another, and a leaf; the rule is "no lock is held while calling out of Go" | 5826 nit 1 |
| 13.1 | Call threads recorded, not asserted; reference check is "no growth over 20 repetitions" and "back after destroy plus a short wait" | 5826 nit 2 |
| DECISIONS.md | Borrowing rule reworded to pointers passed in; identity rule added | 5826 nit 3 |

Third revision, for the follow-ups in #51 comments 5919 and 5920
(lead decisions of 2026-12-12):

| Where | Change | From |
|---|---|---|
| 10.3 | `variant` is `vt; _ [3]uint16; val [2]uintptr`: 16 bytes on 386, 24 on 64-bit; why the old form was 20 | 5919 follow-up 1, 5920 |
| 3.3, 8.4, 14 | Hook stays installed after `Close` (cleanup-only mode); `WM_DESTROY` cleanup for every top-level window; Risk 10 moved to Decisions | 5919 follow-up 2 |
| 4.1, 8.4, 12.1 item 9 | Disconnect before marking dead; `get_FragmentRoot` in the dead identity set; the fake calls it for IDs starting with 3 | 5920 finding 1 |
| top, 11 | The six `VT_` values are checked against `wtypes.idl` | 5920 |

Fourth revision, for review 6015 (Fable, 2026-12-12):

| Where | Change | From |
|---|---|---|
| 3.3, 8.3, 8.4, 12.1 item 9, 13.1, 14 (Decision 15) | One disconnect order per path: `Update`, `Remove`, `Close` disconnect each element, mark it dead, then mark the root dead; at `WM_DESTROY` the root is dead first and the element disconnects may fail under Wine, which is accepted; `Close` no longer marks anything dead itself; the fake's refusal count is described as the code has it | 6015 S1 |
| 8.4 | Stale "the list shows three" bracket dropped | 6015 N1 |
| 10.3, 14 (Decision 14) | Field is `data` with `val()`/`set()` accessors, as in `a11y/uiavariant.go`; note on 386 alignment (Go 4, C 8) | 6015 N2 |
| 14 (Decision 13) | The root "is expected to be" released at `WM_DESTROY`; the reference page promises only the raised-event map | 6015 N3 |

Fifth revision, for re-review 6037 (Opus, 2026-12-12):

| Where | Change | From |
|---|---|---|
| 6.2, 8.4 | After `Close` (and `Remove(win)`) no action method queues work and no `OnRequest`/`OnActive` starts: a closed (removed) flag checked first by action methods, which return `UIA_E_ELEMENTNOTAVAILABLE`; the callback goroutine drops queued requests; `Close`/`Remove` unbind their roots under `rootsMu` and wait for a running callback before returning; test named | 6037 S1 |
| 12.1 item 9 | After `WM_DESTROY` the element is live and only its root is dead; the fake does not model Wine's `E_FAIL` there, gate A0 does; a dead-at-disconnect provider is the direct test | 6037 S2 |
| 8.4 | "(a root)" bracket | 6037 N1 |
| 4.1 | Role change: disconnected, then dead (`retire`) | 6037 N2 |
| DECISIONS.md | Line correcting the variant field name to `data`; the line of 5919/5920 stays as history | 6037 N3 |

Sixth revision, for review 6115 (Opus, 2026-12-12):

| Where | Change | From |
|---|---|---|
| 6.2, 8.4 | The removed flag lives on a window record, not on the `win` number, and is never cleared; objects and queued requests carry their record and delivery checks it; `Remove` and `Close` delete roots from `roots` (the "or clears its binding" option is dropped); `Update` after `Remove` makes a new record and a new root | 6115 S1 |
| 8.4 | The callback rule (no `Close` or `Remove` from `OnRequest`/`OnActive`, no blocking on the goroutine that calls them; `App.Post` is safe) is in the shared `Options` doc comments in `a11y.go` for every platform, as a portability rule; each platform's `Remove` and `Close` point to it | 6115 S2 |
| DECISIONS.md | The deadlock-rule line says accepted by the desktop lead | 6115 N1 |
