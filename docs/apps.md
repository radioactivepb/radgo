# Building an app on radgo

Conventions, not a framework. Take what fits.
[radui/apps/notes](../radui/apps/notes) is a whole app to read;
[radui/examples/mvvm](../radui/examples/mvvm) is a small one.

## Layout

- `main.go`: flags, single instance, settings, window, run. No logic.
- Model and storage in files that do not import `radui`, so they test without
  a window. [mvvm.md](../radui/docs/mvvm.md) shows one way to split a screen.
- Set `toolchain go1.26.12` or newer in the app's `go.mod`.

## Lifecycle

Start in this order, and close in the reverse order with `defer`:

1. [app/instance](../radlib/app/instance): hand the arguments to a running copy.
2. [app/crash](../radlib/app/crash) and [app/logging](../radlib/app/logging).
3. [app/settings](../radlib/app/settings), in the folder that
   [sys/dirs](../radlib/sys/dirs) gives. A settings error is not fatal.
4. [widget.RunApp](../radui/widget), or your own loop with `Root.Step` for
   more control.

While running:

- Widgets belong to the UI goroutine. Slow work runs in `Root.Go`; other
  goroutines come back with `Root.Post`.
- `Root.OnClose` returns false to keep the window open for unsaved work.
- Save user files with [sys/atomicfile](../radlib/sys/atomicfile).
- A missing tray, notification or portal service is not an error: run on
  without it.

## Testing

- Drive screens with [widgettest](../radui/widget/widgettest): find widgets
  by role and name, not by position.
- Point settings and data at `t.TempDir()`. Tests leave no files behind and
  need no network or display.
- Keep a `go.work` that points at a radgo checkout outside the app's
  repository, so no local path reaches a release.

## Reuse

Missing a piece? See [library-first.md](library-first.md).
