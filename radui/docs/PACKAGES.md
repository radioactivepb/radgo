# RadUI package index

One line per package, from its package comment. Use `go doc <import path>` for the full overview and examples.

| Package | Summary |
|---|---|
| [`a11y`](../a11y) | describes a user interface to assistive technologies such as screen readers, and serves that description to the platform's accessibility service: AT-SPI over D-Bus on Linux, NSAccessibility on macOS. |
| [`gfx`](../gfx) | radui's 2D drawing API: the CPU rasterizer from radlib-go's git.radon.win/radon/radlib-go/image/gfx, under the name radui has always used. |
| [`gfx/effect`](../gfx/effect) | draws moving pictures that an app describes with small programs, one for the colour of each pixel: visualizers for music, animated backgrounds, transitions. |
| [`gfx/gpu`](../gfx/gpu) | draws windows with the graphics card instead of the processor (Experimental; Linux with Wayland, Windows, and Macs with Apple silicon, no cgo). |
| [`gfx/gpu/gpuhelper`](../gfx/gpu/gpuhelper) | runs the graphics driver for an app that uses package gpu and is in Apple's App Sandbox (Experimental). |
| [`gfx/pdfcanvas`](../gfx/pdfcanvas) | draws radui graphics into PDF pages: a gfx.Canvas over a page of radlib-go's doc/pdf writer. |
| [`platform/darwin`](../platform/darwin) | the macOS layer under package window: an Objective-C runtime bridge built on radlib-go/sys/ffi (no cgo), plus the few C APIs the window backend needs (IOSurface for framebuffers, Core Foundation basics, and the keyboard layout for text input). |
| [`platform/wayland`](../platform/wayland) | a Wayland client that speaks the wire protocol directly over a Unix socket, using only the Go standard library. |
| [`platform/wayland/staging`](../platform/wayland/staging) | Has Wayland bindings for protocols that are still settling: ext-background-effect-v1 and xdg-session-management-v1 from the wayland-protocols staging/ directory, and KDE's org_kde_kwin_blur from plasma-wayland-protocols. |
| [`platform/wayland/xkb`](../platform/wayland/xkb) | reads the text keymaps Wayland compositors send and maps key presses to keysyms and characters. |
| [`platform/wayland/xkb/compose`](../platform/wayland/xkb/compose) | reads X11 Compose tables (the files behind dead keys and the Compose key) and runs the key sequences through them. |
| [`text`](../text) | rasterizes and caches glyphs, shapes runs and breaks lines, drawing through a gfx.Canvas. |
| [`widget`](../widget) | radui-go's retained widget toolkit: a tree of widgets laid out with flex-style rows and columns, themed (light and dark), and driven by the same explicit poll loop as package window. |
| [`widget/chart`](../widget/chart) | draws charts for dashboards, monitors and reports with the radui Painter: lines and areas over numbers or time, bars, sparklines, gauges and donuts. |
| [`widget/dock`](../widget/dock) | lays out panels the user can move, as IDE-style editors and CAD apps do: tab groups and splits around an optional central widget, with the layout saved and restored as plain data. |
| [`widget/effectview`](../widget/effectview) | shows an effect of package gfx/effect in a radui window: a music visualizer, or a background that moves. |
| [`widget/emojipicker`](../widget/emojipicker) | is an emoji picker for radui: a panel with a search field, a category bar, a scrolling grid of emoji, a preview line, a skin tone choice and a list of recently used emoji. |
| [`widget/icon`](../widget/icon) | a set of line icons for widget.Button.Icon, widget.MenuItem.Icon, toolbars and search fields. |
| [`widget/inspect`](../widget/inspect) | is a debugging overlay for a radui window, for app developers working on layout, focus, accessibility and repaint cost. |
| [`widget/lspedit`](../widget/lspedit) | gives a widget.CodeEditor the features of a language server, through radlib's net/lsp: diagnostics as gutter marks and wavy underlines, completion, hover text, signature help, go to definition, find references, rename, formatting and quick fixes. |
| [`widget/pdfexport`](../widget/pdfexport) | prints radui widget trees to PDF: a Markdown document, a report, a form, anything built from widgets. |
| [`widget/playerview`](../widget/playerview) | is a video player for a radui window: the picture and the controls over it. |
| [`widget/print`](../widget/print) | prints through the desktop's own print dialog: a radui widget tree (laid out on pages by widget/pdfexport) or a PDF the app already has. |
| [`widget/spellcheck`](../widget/spellcheck) | marks misspelled words in a radui TextArea with a wavy underline and offers corrections, using radlib-go's text/spell (Hunspell dictionaries, as LibreOffice, Firefox and most Linux desktops install them). |
| [`widget/syntax`](../widget/syntax) | colours text in radui widgets with TextMate grammars and VS Code colour themes, using radlib-go's text/highlight: the same grammars and themes VS Code, Sublime Text and GitHub use, so any language with a grammar can be highlighted. |
| [`widget/terminal`](../widget/terminal) | shows a terminal screen (package text/vt) in a radui window. |
| [`widget/terminal/keymap`](../widget/terminal/keymap) | turns the key events of package window into the keys and modifiers that radlib/text/vt/keys encodes for the program in a terminal. |
| [`widget/tray`](../widget/tray) | is opt-in glue between a radui app and radlib's system tray (sys/tray), desktop notifications (sys/notify) and the app icon's badge (sys/launcher): the tray's menu is made of widget.MenuItem values, including items that show a widget.Action, and every callback runs on the UI goroutine, so it may touch widgets, Actions and the Root like any other event handler. |
| [`widget/updateprompt`](../widget/updateprompt) | is the ready-made user interface for updates found by radlib's app/update: "Version 1.4.0 is available" with the release notes and Skip, Later and Install buttons, a download with progress and Cancel, and "Restart to update" once it is installed. |
| [`widget/videoview`](../widget/videoview) | shows video in a radui window. |
| [`widget/widgettest`](../widget/widgettest) | drives a widget tree in tests, with no window and no display: build the tree, give it a size, send key, mouse, text and input-method events, run frames on a fake clock, find widgets by role and accessible name, and check their text, focus, selection and pixels, against a golden image if wanted. |
| [`window`](../window) | opens native windows and delivers their input events through one API on every supported platform (Wayland on Linux, macOS and Windows). |
