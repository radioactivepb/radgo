# What a desktop app gets ready-made

Look here before writing file dialogs, a "Save changes?" question, a search or a settings file by hand: most of what desktop apps share is in radgo already. Each part works without the others.

Start with [widget.RunApp](../radui/widget/README.md#RunApp): it opens a window, light or dark as the system is, runs the event loop and returns when the window closes. The [widget package's doc](../radui/widget/README.md) is the guide to the rest. Names marked Experimental in their docs may change in a minor release.

## Build an editor

| To | Use |
|---|---|
| Open, save, ask about unsaved changes, title the window | [DocumentController](../radui/widget/README.md#DocumentController). The app gives it a function that loads and one that saves, and sets `Root.OnClose` to its `MayClose`. `SetEditor` has it follow an editor's changes, undo included. |
| Edit source code or large files | [CodeEditor](../radui/widget/README.md#CodeEditor), coloured by [widget/syntax](../radui/widget/syntax/README.md), with a language server through [widget/lspedit](../radui/widget/lspedit/README.md) |
| Edit plain text, with lines that wrap | [TextArea](../radui/widget/README.md#TextArea), with [widget/spellcheck](../radui/widget/spellcheck/README.md) |
| Edit formatted text | [RichEditor](../radui/widget/README.md#RichEditor) |
| Find and replace | [FindBar](../radui/widget/README.md#FindBar), put where the editor would have gone |
| Write a file so that a crash cannot leave half of it | [sys/atomicfile](../radlib/sys/atomicfile/README.md) |
| Undo commands of your own, as in a drawing app | [app/undo](../radlib/app/undo/README.md), with `DocumentController.SetUndoStack` |

[examples/miniedit](../radui/examples/miniedit/main.go) puts the main ones together in one short file.

## Show and search data

| To | Use |
|---|---|
| Show many rows | [Table](../radui/widget/README.md#Table), [List](../radui/widget/README.md#List), [Tree](../radui/widget/README.md#Tree) or [GridView](../radui/widget/README.md#GridView). Only the rows in view are drawn, so the data can be long. |
| Filter as the user types | [SearchField](../radui/widget/README.md#SearchField), whose `OnSearch` waits for a pause in the typing |
| Search text by words, best matches first | [text/fts](../radlib/text/fts/README.md) |
| Draw charts | [widget/chart](../radui/widget/chart/README.md) |
| Show Markdown | [MarkdownView](../radui/widget/README.md#MarkdownView) |
| Show pictures | [Image](../radui/widget/README.md#Image) for one in memory, [AsyncImage](../radui/widget/README.md#AsyncImage) for one to load |

## Keep settings and data

| To | Use |
|---|---|
| Keep the user's settings | [app/settings](../radlib/app/settings/README.md): a struct of yours in a file in the right folder |
| Open the window as it was left | [StateKeeper](../radui/widget/README.md#StateKeeper): window size, column widths, open tabs |
| Keep records in a file | [storage/kv](../radlib/storage/kv/README.md), or [storage/kv/table](../radlib/storage/kv/table/README.md) for typed records with indexes |
| Keep passwords and tokens | [sys/keyring](../radlib/sys/keyring/README.md) |

## Run background work

| To | Use |
|---|---|
| Do slow work without freezing the window | [Root.Go](../radui/widget/README.md#Root.Go). The work runs elsewhere; `OnDone` runs where widgets may be touched. |
| Show its progress, with a Cancel button | [TaskView](../radui/widget/README.md#TaskView) |
| Drop the results of a search or preview that a newer one replaced | [LatestTask](../radui/widget/README.md#LatestTask) |
| Hand a result from a goroutine of your own to the widgets | [Root.Post](../radui/widget/README.md#Root.Post) |

## Commands, and the desktop around the app

| To | Use |
|---|---|
| Have a command in a menu, a toolbar and on a shortcut | [Action](../radui/widget/README.md#Action), with `Root.AddActions`. Write shortcuts with `Primary`: Command on macOS, Control elsewhere. |
| Find any command by typing | [CommandPalette](../radui/widget/README.md#CommandPalette) |
| Ask, tell, or show a dialog | `Alert`, `Confirm`, `Prompt` and `ShowDialog` of [Root](../radui/widget/README.md#Root) |
| Open a web link, or a file in the user's program | `Open` of [sys/assoc](../radlib/sys/assoc/README.md), for instance from `RichText.OnLink` |
| Keep to one running copy | `SingleInstance` of [AppOptions](../radui/widget/README.md#AppOptions) |
| Show an icon in the tray, or a notification | [widget/tray](../radui/widget/tray/README.md), [sys/notify](../radlib/sys/notify/README.md) |
| Print | [widget/print](../radui/widget/print/README.md) |
| Offer updates | [widget/updateprompt](../radui/widget/updateprompt/README.md) |

## Test without a screen

[widget/widgettest](../radui/widget/widgettest/README.md) runs a window's content in `go test`, without a display: find a button by its name, click it, type, and compare what shows with a picture. [examples/miniedit](../radui/examples/miniedit/main_test.go) is tested this way. It cannot show how the real desktop behaves, so try file dialogs, input methods, a screen reader and display scaling by hand on each [supported system](../SUPPORT.md) before a release.
