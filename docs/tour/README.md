# A tour of RadUI

Nine short chapters that go from a first window to a small finished app, a packing list. Each chapter is a whole program that you can run from the root of radgo, and each builds on the one before.

1. [A window](01-window.md)
2. [Layout](02-layout.md)
3. [State](03-state.md)
4. [Lists](04-lists.md)
5. [Dialogs](05-dialogs.md)
6. [Menus and commands](06-menus.md)
7. [Files](07-files.md)
8. [Theme and settings](08-theme.md)
9. [Packaging](09-packaging.md)

You need Go and nothing else: no C compiler and no libraries to install. To start an app of your own, make a module and add radgo to it ([how](../../README.md#install)).

## The programs are tested

Each has a `main_test.go` that uses [widgettest](../../radui/widget/widgettest/README.md): it finds widgets by what a screen reader calls them, clicks and types, and needs no display. The pictures in the chapters are what those tests compare against. After a change that should alter them, `RADUI_UPDATE_GOLDEN=1 go test ./radui/examples/tour/...` draws them again.

## Where to go next

- The [gallery](../../radui/examples/gallery/main.go) shows every widget with the code that makes it: `go run ./radui/examples/gallery`.
- The [cookbook](../cookbook.md) finds the package for a task.
- [What a desktop app gets ready-made](../desktop-tasks.md) and [how to lay out an app](../apps.md).
- [Notes](../../radui/apps/notes) is a whole app to read.
