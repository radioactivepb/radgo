# API sketch: `a11y.Open(ctx, *Options)`, `widget.RunWith`, `Root.Step`

Status: sketch for design review (task 21, tier 4). No code yet. Josh's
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
// session bus can take seconds to start AT-SPI); ctx bounds that, and a
// cancelled ctx makes Open return ctx.Err() wrapped with ErrUnsupported.
// A nil opt means the defaults. Open copies *opt.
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
// Use it from the UI goroutine (the one that polls the app), except Close.
type Access struct{ /* adapter, roots, stamps */ }

// OpenAccess opens the adapter for app (a11y.Open with opt, nil meaning
// the defaults; OnRequest, OnActive and Native are set by Access and
// must be nil in opt). It may block; see a11y.Open.
func OpenAccess(ctx context.Context, app *window.App, opt *a11y.Options) (*Access, error)

// StartAccess is OpenAccess in the background: it returns at once, and
// the adapter is attached when it is ready (Run uses this, so the first
// frame never waits for the bus). Errors are dropped: no service means
// no accessibility, as today.
func StartAccess(ctx context.Context, app *window.App, opt *a11y.Options) *Access

// Add makes r accessible. A root may be added once.
func (a *Access) Add(r *Root)

// Close unregisters the application. It is safe to call more than once.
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
	// starts one in the background (StartAccess) and closes it when it
	// returns; set NoAccess to run without one. Run does not close an
	// Access it is given.
	Access *Access
	// NoAccess turns accessibility off when Access is nil.
	NoAccess bool
	// AppName names the app to assistive technologies when Run opens the
	// connection. Empty means the base name of os.Args[0].
	AppName string
	// OnTick, if set, is called on the UI goroutine once per loop turn,
	// after events are handled and before frames are drawn. Use it for
	// work polled from outside (a channel, a file watcher); for timed
	// work use Root.After.
	OnTick func()
}

// RunWith is Run with options and a context. It returns when the app has
// no windows left (nil, or the app's error), or when ctx is done
// (ctx.Err(); the windows stay open for the caller to close).
func RunWith(ctx context.Context, app *window.App, opt *RunOptions, roots ...*Root) error

// Run is RunWith(context.Background(), app, nil, roots...). Unchanged.
func Run(app *window.App, roots ...*Root) error
```

### 2.4 `widget`: one step for apps that own their loop

```go
// Step advances r by one event: it handles ev if it belongs to r's
// window or one of its popups (or to no window: settings and posted
// events), closes r's window on a close request that r.OnClose allows,
// handles accessibility requests for r, then runs Frame and, when r was
// added to an Access and someone listens, sends r's tree if it changed.
// ev may be nil to run only the frame part (after a poll timeout, for
// timers and animations). It returns Frame's error.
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
		if err := root.Step(ev); err != nil {
			return err
		}
	}
	if err := root.Step(nil); err != nil { // timers, animations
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
`ErrUnsupported` where no service runs; compile-checked everywhere).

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
- **Synchronous a11y open in `Run`**: stalls the first frame when the bus
  is slow; `Run` keeps opening in the background (`StartAccess`).

## 6. Failure cases and tests (for the build step)

- `Open` with a cancelled ctx: returns at once, no goroutine left
  (Linux: dial with a ctx-aware dialer, then `Close` on cancel).
- `StartAccess` with no service: `Access` stays detached, `Add`/`Close`
  are no-ops, `Run` works as today.
- `Step(nil)` with no work: no paint, no tree send.
- `Step` with an event for another root's window: ignored.
- Close request on the root's window with `OnClose` returning false:
  window stays open.
- `RunWith` with a cancelled ctx: returns `ctx.Err()` promptly (a goroutine
  posts a wake-up on `ctx.Done`), windows left open.
- `Access.Close` twice, and `Close` racing an adapter callback: safe.
- `-race` on all of the above with the fake host and a fake adapter.

## 7. Open questions for review

1. `ctx` on `a11y.Open` (section 5): adopt, or keep to `Open(*Options)`.
2. `NoAccess` flag versus a sentinel `Access` value: the flag is plainer;
   reviewer's call.
3. `OnTick` placement (before frames): fine for polled work; say if it
   should run after frames instead.
