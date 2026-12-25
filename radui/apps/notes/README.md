# Notes

A Markdown notes app built on radui-go and radlib-go, to use both
libraries the way a real app does. Pure Go, no cgo.

![Notes in the light theme: notes tree, editor with Markdown highlighting and a spelling mark, live preview](docs/notes-light.png)

```sh
go run ./apps/notes                 # notes in Documents/Notes
go run ./apps/notes -dir ~/notes    # another folder
go run ./apps/notes -gpu            # drawn by the graphics card, where that works
go run build.go package  # from the repo root: Notes.app, AppImages, Flatpak manifest, archives
```

- Notes are plain `.md` files in a folder; subfolders group them. Other
  editors and sync tools can work on the same files: changes made outside
  show up. A note you have not edited is reloaded. A note with unsaved
  edits asks "Keep mine" or "Load theirs", and nothing is saved over the
  outside text until you answer; leaving the note without an answer
  keeps both, yours as a new note named "… (my edits)".
- Typing into the empty window makes a note named after its first line,
  and the name follows that line at each save while the note stays open.
  Once you leave the note, rename it yourself, or it is changed outside,
  the name stays. A name that is taken gets " 2", and a note that
  another note links to is not renamed.
- Sidebar with the notes tree and full-text search (radlib-go
  `text/fts`): every word must match, the word being typed matches as a
  prefix, `"quoted phrases"`, `OR`, `-word`, `typo~`, `title:word`; case
  and accents are ignored and title matches come first.
- Editor with a live preview side by side, or either alone (Ctrl+E);
  scrolling one scrolls the other to the same place (View → Sync
  Scrolling).
  Ticking a task box in the preview edits the note. Links to other notes
  (`[x](Other.md)`) open them; images next to the note show in the
  preview.
- Notes open in tabs (TabBar): Ctrl+W closes, Ctrl+Tab and Ctrl+Page
  Down/Up switch, a dot marks unsaved edits, each tab keeps its caret, and the
  tabs come back after a restart.
- Markdown highlighting in the editor and coloured code blocks in the
  preview (radlib-go's bundled grammars, VS Code Light+ and Dark+
  following the theme; View → Syntax Highlighting).
- Spell checking as you type (Hunspell dictionaries via radlib-go
  `text/spell`): wavy underlines, fixes and "Add to Dictionary" on right
  click, code and links skipped; View → Check Spelling. The language
  follows the system (or `spell_language` in settings); dictionaries come
  from the system (`hunspell-en` on Fedora) or
  `~/.local/share/radui-notes/dictionaries`. Added words live in
  `words.txt` in the config folder.
- Export as PDF (File menu, Ctrl+Shift+E): the preview's look on A4
  pages with page numbers, heading bookmarks and clickable links.
- Autosave after a pause, atomic writes, delete to `.trash` with Undo.
- Formatting commands and shortcuts (Help → Keyboard Shortcuts, Ctrl+/): Ctrl+B, Ctrl+I, Ctrl+K, headings,
  lists, tasks, quotes.
- Settings in `settings.toml` in the config folder (theme, font size,
  view, sidebar, scroll sync, highlighting, spelling and its language,
  autosave delay, tray), and a `[look]` table of design tokens to
  restyle the app (`accent = "#009688"`, `neutral`, `radius`,
  `density`; see `widget.Tokens`).
- One instance per user (a second launch opens its files in the first),
  a tray icon, desktop notifications; a macOS `.app`, AppImages and a
  Flatpak (see Packages).
- Quitting is bounded: once the window has closed (the note is saved
  by then), a shutdown step that takes more than 3 seconds is named in
  the log and the program ends. Saving the note and the settings is
  never cut short. `RADUI_NOTES_DEBUG_QUIT=1` logs each step, and the
  goroutine stacks when one overruns (#326).

| Dark theme | Full-text search |
|---|---|
| ![Dark theme](docs/notes-dark.png) | ![Search results with snippets](docs/notes-search.png) |

The screenshots are drawn by the app's own tests:
`RADUI_SNAP=docs go test -run ReadmeShots` in this folder.

## Packages

`go run build.go -Dversion=0.1.0 package`, from the repository root,
builds every format from any OS into dist/, with radlib-go `app/build`
and `app/pack` (`go run build.go -l` lists the steps):

| File | What |
|---|---|
| `Notes.app` | Universal macOS bundle (arm64 + amd64), icon, Markdown document type |
| `Notes-0.1.0-x86_64.AppImage`, `-aarch64.AppImage` | Single-file Linux apps for any distribution: `chmod +x` and run |
| `flatpak/win.radon.Notes.json` | flatpak-builder manifest for the prebuilt program (Freedesktop 25.08 runtime; Documents folder, Wayland, tray) |
| `notes-0.1.0-OS-ARCH.tar.gz`, `notes-0.1.0-windows-amd64.zip` | The bare programs for Linux, macOS and Windows |
| `SHA256SUMS` | Checksums of the AppImages and archives |

The AppImage runtime is downloaded once from
[AppImage/type2-runtime](https://github.com/AppImage/type2-runtime)
into .build-cache; `-Dappimage-runtimes=DIR` points at local copies instead.
Build and install the Flatpak with:

```sh
flatpak-builder --user --install --force-clean build dist/flatpak/win.radon.Notes.json
flatpak run win.radon.Notes
```

Libraries used: `radui-go/widget`, `widget/pdfexport`, `widget/syntax` and `widget/spellcheck` (MarkdownView, TabBar, Tree, SearchField,
Toolbar, StatusBar, toasts, dialogs), `radlib-go/doc/markdown`,
`text/fts`, `text/highlight` (with its grammars and themes), `text/spell`, `intl/locale`, `doc/pdf`, `encoding/toml`, `sys/fswatch`, `sys/dirs`, `app/instance`, `sys/tray`,
`sys/notify`, `sys/portal`, `app/pack`, `image/webp`.

What is still rough is listed in radui-go's PLAN.md under "Notes app:
known snags".
