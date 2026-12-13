> BUILT on branch feat/5-a11y-open-ctx (issue #5; Josh approved 2026-12-11). The godoc is
> authoritative; this file is the design record. Differences from the sketch below, decided at
> build time: `Access.Close` must run on the UI goroutine (the macOS adapter's Close touches
> AppKit), so only `Access.Err` may be called from any goroutine; `Close` waits for an opening
> still under way. `Root.Step`, `Root.Handle` and `Run` no longer pass radui's private events
> (the loop's wake-up and the Access events) to `OnEvent`. Both departures were reviewed and
> accepted (engineer-reviewer Fable, 2026-12-13). A failed `OpenAccess` returns a nil `*Access`,
> on which `Add`, `Close` and `Err` do nothing.

# API sketch: `a11y.Open(ctx, *Options)`, `widget.RunWith`, `Root.Step`

Status: design approved with changes by the reviewer (2026-12-09, 2:48 PM
CT), changes folded in below. Building waits on Josh's nod for `ctx` on
`a11y.Open` (section 5). No code yet. Josh's
rules this follows: `a11y.Open` takes `*Options` (DECISIONS.md,
2026-12-08); Run gets options plus a one-root `Root.Step(ev)` for apps that
own their loop, with concrete types (DECISIONS.md, 2026-12-08 10:55 PM
CT). API.md: options structs with nil meaning defaults, `ctx` first on
anything that blocks, add rather than change.

## 1. Today

- `a11y.Open(o Options) (*Adapter, error)`: options by value. It blocks on
  D-Bus (session bus, then the AT-SPI bus, then `Embed`); the bus may need
  seconds to start its service. No context, so a caller cannot bound it.
- `widget.Run(app, roots...) error`: the whole loop. It opens a11y in a
  goroutine with options built inside (`AppName` from `os.Args[0]`), posts
  three private events (`accessReady`, `accessRefresh`, `accessRequest`)
  back to the app queue, routes window events to roots (popups to their
  toplevel's root), closes windows whose `Root.OnClose` allows it, calls
  `Frame` on every root, and pushes changed trees to the adapter.
- An app that wants its own loop has `Root.Handle`, `Root.Frame`,
  `Root.Deadline` and `Root.HandleAccess`, but nothing for accessibility:
  the adapter wiring (window ids, `Native`, posting requests back, tree
  stamps) is private to `Run`, so an own loop is not accessible.

## 2. Proposed API

### 2.1 `a11y`

```go
// Open connects to the platform's accessibility service and registers
// the application. It may block while the service starts (on Linux the
// session bus can take seconds to start AT-SPI); ctx bounds that
// opening only, not the Adapter's life. When ctx is done first, Open
// returns an error wrapping ctx.Err() (errors.Is(err, context.Canceled)
// or DeadlineExceeded), never ErrUnsupported, which keeps meaning "no
// service here". A nil opt means the defaults. Open copies *opt.
func Open(ctx context.Context, opt *Options) (*Adapter, error)

type Options struct {
	// AppName is the application's name as assistive technologies show
	// it. Empty means the base name of os.Args[0].
	AppName string
	// Toolkit and Version describe the toolkit. Empty Toolkit means
	// "radui"; empty Version means the radui-go module version from
	// debug.ReadBuildInfo, or "" when unknown.
	Toolkit, Version string
	// OnRequest receives requests (press, set text, focus...). It runs
	// on the adapter's goroutine on Linux and on the main thread on
	// macOS; forward to the UI goroutine (window.App.Post). Nil drops
	// requests.
	OnRequest func(Request)
	// OnActive is called when assistive technologies start or stop
	// listening, on the same goroutine as OnRequest. Nil means none.
	OnActive func(active bool)
	// Native returns the platform handle of window win
	// (window.Window.Native). macOS needs it; elsewhere it is ignored.
	Native func(win uint32) uintptr
}
```

Unchanged: `Adapter` and its methods, `Tree`, `Node`, `Request`,
`RADUI_A11Y` (read by `Open`, same rules on Linux and macOS).

### 2.2 `widget`: accessibility for any loop

The wiring that is private to `Run` today becomes one small exported type,
so `Run`, `Step` and an app's own loop share it.

```go
// Access connects the roots of one app to the platform's accessibility
// service. It owns an a11y.Adapter, gives each root a window id, answers
// Native for macOS, posts the adapter's requests and activity changes to
// the app's queue as events that Root.Step and Run handle, and sends each
// root's tree when it changed and someone listens.
//
// Use it from the UI goroutine (the one that polls the app), except
// Close and Err, which any goroutine may call.
type Access struct{ /* adapter, roots, stamps */ }

// AccessOptions configures OpenAccess and StartAccess. A nil
// *AccessOptions means the defaults. The callbacks of a11y.Options are
// Access's own, so they are not here.
type AccessOptions struct {
	// AppName names the app to assistive technologies. Empty means the
	// base name of os.Args[0].
	AppName string
	// Toolkit and Version as in a11y.Options; empty means the defaults.
	Toolkit, Version string
}

// OpenAccess opens the adapter for app and waits until it is ready. ctx
// bounds the opening only; the Access lives until Close. It returns
// a11y.Open's error (ErrUnsupported where no service runs, or one
// wrapping ctx.Err()).
func OpenAccess(ctx context.Context, app *window.App, opt *AccessOptions) (*Access, error)

// StartAccess is OpenAccess in the background: it returns at once, and
// the adapter is attached when it is ready (Run uses this, so the first
// frame never waits for the bus). A failed open leaves the Access
// detached (no accessibility, as today) and is reported by Err.
func StartAccess(ctx context.Context, app *window.App, opt *AccessOptions) *Access

// Err reports why the adapter could not be opened: nil while opening or
// once open, else the a11y.Open error. Any goroutine may call it.
func (a *Access) Err() error

// Add makes r accessible. Adding a root that is already added does
// nothing. A root leaves the Access by itself when its window closes.
func (a *Access) Add(r *Root)

// Close unregisters the application. Any goroutine may call it, more
// than once; after Close, Add does nothing.
func (a *Access) Close()
```

`Root` gets one field-free hook: a root added to an `Access` syncs its own
tree from `Step` or `Run`. No exported fields are added to `Root`.

### 2.3 `widget`: Run options

```go
// RunOptions configures RunWith. A nil *RunOptions and the zero value
// are what Run does.
type RunOptions struct {
	// Access is the accessibility connection to use. Nil means Run
	// starts one in the background (StartAccess with nil options) and
	// closes it when it returns; set NoAccess to run without one. Run
	// adds its roots to a given Access (adding twice is harmless) and
	// does not close it. To name the app, StartAccess with
	// AccessOptions.AppName and pass the result here.
	Access *Access
	// NoAccess turns accessibility off when Access is nil.
	NoAccess bool
	// OnTick, if set, is called on the UI goroutine once per loop turn,
	// after events are handled and before frames are drawn. Use it for
	// work polled from outside (a channel, a file watcher); for timed
	// work use Root.After.
	OnTick func()
}

// RunWith is Run with options and a context. It returns when the app has
// no windows left (nil, or the app's error), or when ctx is done
// (ctx.Err(); the windows stay open for the caller to close). It
// watches ctx with context.AfterFunc and calls the returned stop before
// it returns, so nothing outlives the call. Calling RunWith again on the
// same roots (after a cancelled run) is allowed: roots and the Access
// are added idempotently.
func RunWith(ctx context.Context, app *window.App, opt *RunOptions, roots ...*Root) error

// Run is RunWith(context.Background(), app, nil, roots...). Unchanged.
func Run(app *window.App, roots ...*Root) error
```

### 2.4 `widget`: one step for apps that own their loop

```go
// Step advances r. With an event, it only handles ev: if ev belongs to
// r's window or one of its popups (or to no window: settings and posted
// events), including closing r's window on a close request that
// r.OnClose allows (which also removes r from its Access) and
// accessibility requests for r. Other events are ignored. It draws
// nothing and returns nil.
//
// With a nil event, Step runs the frame: due timers and animations,
// Frame, and, when r was added to an Access and someone listens, sending
// r's tree if it changed. It returns Frame's error. Call it once after
// each poll, so a burst of events costs one frame.
//
// Step is for loops that serve one root per window. Sleep until
// r.Deadline() between polls, or timers and animations stall.
func (r *Root) Step(ev window.Event) error
```

The loop an app writes:

```go
acc := widget.StartAccess(ctx, app, nil)
defer acc.Close()
acc.Add(root)
for app.Running() {
	for ev := range app.PollTimeout(root.Deadline()) {
		root.Step(ev) // handle only
	}
	if err := root.Step(nil); err != nil { // the frame
		return err
	}
}
return app.Err()
```

`Run`/`RunWith` become this loop over several roots (with the shared
deadline and per-window routing they do today), so there is one code
path.

## 3. Planned package docs (documentation gate)

`a11y` package doc: unchanged except the first example, which becomes

```go
ad, err := a11y.Open(ctx, &a11y.Options{
	AppName:   "Notes",
	OnRequest: func(r a11y.Request) { app.Post(...) },
})
```

and a sentence: "Most apps never call Open: widget.Run, or widget.Access
for an app's own loop, connects and keeps the trees current."

`widget` package doc gains a section:

> **The event loop.** `widget.Run(app, root)` is the whole loop: it
> handles events, draws frames, sleeps until the next timer or
> animation, and connects to the platform's accessibility service in the
> background. `RunWith` takes a context and options (an existing
> `Access`, no accessibility, an `OnTick` hook). An app that must own its
> loop (to multiplex its own channels, or embed radui in another loop)
> calls `Root.Step` for each event and once after each poll, sleeping
> until `Root.Deadline`, and makes its roots accessible with
> `StartAccess` and `Access.Add`. Everything here runs on the UI
> goroutine, the one that created the `window.App`.

Each new export gets godoc covering errors, goroutine rules, ownership
(who closes the `Access`) and zero values, and runnable examples:
`ExampleRunWith` (headless host, cancelled context), `ExampleRoot_Step`
(fake host, one event and a nil step), `ExampleOpenAccess` (skips with
`ErrUnsupported` where no service runs; compile-checked everywhere),
`ExampleStartAccess` (naming the app with `AccessOptions` and passing the
`Access` to `RunWith`).

## 4. Migration

| Before | After | Kind |
|---|---|---|
| `a11y.Open(a11y.Options{...})` | `a11y.Open(ctx, &a11y.Options{...})` | break, listed in api-breaks.txt for v0.5.0 |
| `widget.Run(app, roots...)` | unchanged | none |
| own loop with `Handle`/`Frame`/`Deadline` | still works; `Step` and `Access` add accessibility | additive |

The only caller of `a11y.Open` in both repos is `widget/run.go`;
`apps/notes` and `examples/widgets` use `widget.Run` and need no change.
Release note: "a11y.Open now takes a context and *Options (nil for the
defaults); most apps use widget.Run and are not affected."

## 5. Alternatives rejected

- **Josh's interface layer** (`Poller`, `Target`, `A11yBridge`): the
  concrete types already exist (`window.App`, `a11y.Adapter`) and a fake
  `Host` covers tests; interfaces would only add names (PLAN.md
  verdicts, items 1 to 3).
- **`Poll() bool` loop**: `window.App.PollTimeout` is an iterator, and a
  bool loop loses `Deadline` pacing (spins or stalls timers).
- **`Root.Run(app, win, opt)`**: single-window, and popups belong to their
  toplevel's root; `RunWith(app, opt, roots...)` keeps multi-window.
- **`Step` returning nothing**: `Frame` can fail (a lost buffer, a closed
  display); `Step` returns its error.
- **Keep `a11y.Open(Options)` and add `a11y.New(ctx, *Options)`**, with
  `Open` deprecated: no break, but two names for one thing in a package
  with one caller, before the strict-semver line. Recommended against;
  it is the fallback if the v0.5.0 break list must stay short.
- **`Open(*Options)` without `ctx`** (Josh's literal wording): API.md puts
  `ctx` first on anything that blocks or does I/O, and `Open` waits on
  D-Bus; adding `ctx` now avoids a second break later. Needs Josh's or
  the lead's nod since it goes one step past his wording.
- **Exported `Root.Access *Access` field**: a field invites setting it
  mid-run; `Access.Add` keeps the ownership in one place.
- **`*a11y.Options` into `OpenAccess`** (first draft): its callbacks
  belong to `Access` and would have to be left nil, a rule the type can't
  show; `AccessOptions` holds only what the caller may set.
- **`RunOptions.AppName`** (first draft): a second way to name the app;
  naming goes through `AccessOptions` only.
- **Synchronous a11y open in `Run`**: stalls the first frame when the bus
  is slow; `Run` keeps opening in the background (`StartAccess`).

## 6. Failure cases and tests (for the build step)

- `Open` with a cancelled ctx: returns at once with an error that
  `errors.Is(err, context.Canceled)` and is not `ErrUnsupported`; no
  goroutine left (Linux: dial with a ctx-aware dialer, then `Close` on
  cancel).
- `Open` with a ctx cancelled after it returned: the Adapter keeps
  working.
- `StartAccess` with no service: `Access` stays detached, `Err` reports
  `ErrUnsupported`, `Add`/`Close` are no-ops, `Run` works as today.
- `Step(ev)` never paints; `Step(nil)` with no work: no paint, no tree
  send.
- `Step` with an event for another root's window: ignored.
- Close request on the root's window with `OnClose` returning false:
  window stays open; returning true: window closes and the root leaves
  its `Access` (no more tree sends for it).
- `Add` twice, and `RunWith` twice on the same roots and `Access`: one
  registration each.
- `RunWith` with a cancelled ctx: returns `ctx.Err()` promptly
  (`context.AfterFunc` posts a wake-up), its stop runs before return, no
  goroutine left; windows left open.
- `Access.Close` twice, from another goroutine, and racing an adapter
  callback: safe.
- `-race` on all of the above with the fake host and a fake adapter.

## 7. Review answers (2026-12-09)

1. `ctx` on `a11y.Open`: written as proposed; building waits on Josh's
   nod.
2. `NoAccess` flag: kept.
3. `OnTick` before frames: kept.
4. Folded in from review: cancelled ctx wraps `ctx.Err()` and never
   `ErrUnsupported`; `Step(ev)` handles only and `Step(nil)` frames;
   `widget.AccessOptions` replaces passing `*a11y.Options` and
   `RunOptions.AppName` is gone; `Add` and `RunWith` are idempotent and a
   root leaves its `Access` when its window closes; `Access.Err`; `ctx`
   bounds opening only; `RunWith` stops its `AfterFunc`; `Close` and `Err`
   from any goroutine.
