// Package widget is radui-go's retained widget toolkit: a tree of
// widgets laid out with flex-style rows and columns, themed (light and
// dark), and driven by the same explicit poll loop as package window.
//
// Use it for desktop application windows: forms, lists, editors,
// documents, dialogs and menus. It is not a web view and does not lay out
// HTML. An app that draws everything itself (a game, a canvas) needs only
// package window and gfx; to render without a window, give a Root an
// offscreen Host (see Host) or print with package widget/pdfexport.
// To test an app's widgets without a display, use package
// widget/widgettest.
//
// Before writing file dialogs, a "Save changes?" question, a search or a
// settings file by hand, see docs/desktop-tasks.md in radgo: it lists, by
// task, what a desktop app gets ready-made, here and in radlib.
//
// # Quick start
//
// A Root binds a widget tree to a window. Feed it the window's events and
// call Frame once per loop iteration; it lays out, paints and presents
// only when something changed:
//
//	app := window.NewApp()
//	defer app.Close()
//	w, _ := app.NewWindow(window.Options{Title: "hello"})
//	th, _ := widget.NewTheme(widget.Light)
//	root := widget.NewRoot(w, th)
//	root.SetContent(widget.Padded(widget.Pad(16), widget.Column(
//		widget.NewLabel("Hello"),
//		widget.NewButton("Quit", func() { w.Close() }),
//	)))
//	widget.Run(app, root)
//
// A window's content reaches its edges, so that toolbars, lists and
// editors sit flush; wrap the rest in Padded, or give a Row or Column
// padding (Flex.WithPadding).
//
// RunApp does those steps in one call for the common one-window app,
// and returns their first error:
//
//	err := widget.RunApp(ctx, &widget.AppOptions{
//		Window: window.Options{Title: "hello"},
//	}, func(root *widget.Root) widget.Widget {
//		return widget.Padded(widget.Pad(16), widget.Column(
//			widget.NewLabel("Hello"),
//			widget.NewButton("Quit", root.Close),
//		))
//	})
//
// The App that RunApp runs (Root.App) opens more windows in the same
// loop, with the same theme, locale and accessibility connection
// (App.OpenWindow), lists them (App.Roots, App.Active) and quits
// (App.Quit); RunApp returns when the last window has closed. More than
// one window was tested on X11 (Xvfb) and Wayland (sway headless), not on
// Windows or macOS.
//
// For an app's navigation shell, NavView is a sidebar of destinations
// (icons, labels, badges, sections) that shows each one's page and
// collapses to icons or a drawer when narrow; PageStack pushes and pops
// drill-down pages under a back button and title; Wizard leads through
// steps with Back, Next and Finish, full-window or in a dialog
// (Root.ShowWizard).
//
// A document-based app (an editor, notes, an image editor) hands its
// file side to a DocumentController: the file path and modified state
// in the window title, "Save changes?" before the document is replaced
// or the window closes (Root.OnClose = doc.MayClose), Open and Save As
// through the desktop's file dialogs, recent-files lists, and files
// opened from a second launch. Tied to a CodeEditor, TextArea or
// RichEditor (DocumentController.SetEditor), it follows their edits, and
// undo back to the saved text.
//
// A CommandPalette (Root.ShowCommandPalette) is a searchable list of
// commands for "run any command"; MenuBar.Commands builds its commands
// from the app's menus.
//
// An Action is one command (Save, Undo, Word Wrap) with a label, icon,
// shortcuts and enabled and checked state, kept in one place and shown
// in several: Action.MenuItem in a MenuBar or context menu,
// Action.ToolButton in a Toolbar, Action.SplitButton for a default
// command with alternatives in a menu (as MenuButton opens a menu of
// items), ActionCommands in a CommandPalette.
// Each follows the action, so SetEnabled(false) greys the command out
// everywhere at the next frame. Root.AddActions makes actions'
// shortcuts work in the whole window, also for commands that are in
// no menu, and UpdateUndo keeps Undo and Redo actions in step with an
// undo stack:
//
//	save := widget.NewAction("file.save", "Save", doSave)
//	save.SetShortcuts("Primary+S") // Command-S on macOS, Ctrl+S elsewhere
//	root.AddActions(save)
//	bar := widget.NewMenuBar().AddMenu("File", save.MenuItem())
//	tools := widget.NewToolbar(save.ToolButton())
//
// Actions are new in 0.3 and tested headless; in the macOS menu bar and
// with real screen readers they are not yet tried on a machine.
//
// A Keymap makes actions' shortcuts user-editable: a ShortcutEditor
// records new shortcuts, marks shortcuts two actions share and resets
// them to the defaults, and Keymap.State and Restore keep the user's
// changes as a SavedKeymap, plain data for the app's settings (see
// ExampleKeymap). Recorded shortcuts use Primary for Command on macOS
// and Control elsewhere. Status: tested
// headless; recording has not been tried on a real desktop (an input
// method or the macOS menu bar may take some key presses first).
//
// # Writing widgets
//
// Widgets embed Base, which holds the tree links, the widget's rectangle
// and its layout hints, and supplies defaults for the Widget methods. A
// custom widget embeds Base and overrides what it needs: Measure and
// Arrange for layout, Paint for drawing and Event for input. Sizes and
// coordinates are logical pixels; the Painter applies the window's
// scale. Each widget's rectangle is relative to its parent.
//
// Keyboard focus: one widget at a time has the keyboard (Root.Focus).
// Tab and Shift+Tab move it through the focusable widgets of the top
// layer that takes the keyboard, in tree order, skipping hidden,
// disabled and zero-size ones. A RadioGroup is one Tab stop (its
// checked radio, or its first when none is checked) and the arrow keys
// move inside it. A click gives the focus to the nearest focusable
// widget under the pointer, except on a menu bar, whose menus hand it
// back. Focus moved with Tab or by SetFocus scrolls the ScrollViews
// around the widget to show it; a press does not, but
// typing then scrolls to the caret. Root.Push remembers
// where the focus was, and a modal layer takes it away from anything
// below; Root.Pop gives it back if the layer had it (or nobody does and
// it was not cleared on purpose with SetFocus(nil)) and that widget can
// still take it; layers closed out
// of order pass their saved focus up to the layer above. Escape calls Dismiss
// on the top layer that takes the keyboard, and goes no further down
// than a modal layer. The Menu key and Shift+F10 open the context menu
// (Base.ContextMenu) of the focused widget or its nearest ancestor that
// has one, at the caret in a text widget. With Num Lock off the keypad's
// keys are Home, the arrows, Delete and so on to every widget: a press
// nothing used under its own name (KeyKP7) is sent again as that key
// (KeyEvent.NavKey, Root.OnKey). Hiding or disabling the focused widget, or a
// container around it, moves the focus to the nearest ancestor that
// can take it (a Tabs whose page was hidden), or clears it.
//
// Input methods: a TextField or TextArea that is composing (an
// underlined preedit from an input method) when it or the window loses the
// focus, or it leaves the tree, keeps the composed text, as a native
// control does: it is committed into that field and the input method is
// reset. The same goes for a click in the field, Undo, and a key the input
// method leaves to it that moves the caret or edits. Inside an
// event handler (an OnClick, OnChange or OnEvent called from
// Root.Handle) the commit and its OnChange arrive when the handler
// returns, not inside it, so right after b.Focus() the old field's Text
// does not include the composed text yet. Outside an event (a timer, a
// Post) they arrive before the call that moved the focus or changed the
// tree returns. A List row that scrolls out of view while its field
// holds the focus is never rebound to another row in the same pass: it
// loses the focus and its composition goes to the row it showed. An app
// that runs a nested event loop inside a handler gets no commit until
// the handler returns.
//
// Nothing in the package is global: two Roots, or two apps, never share
// state.
//
// # More containers and fields
//
// Card is a titled box in the theme's colours. DocTabs is a TabBar that
// holds its pages, with a "+" button (TabBar.OnNew), and Tabs.Side puts
// tabs under or beside their pages. A Desk holds InnerWindows: windows
// inside a window, to move, resize, maximize and close. DateField is a
// date typed or picked, Slider.Axis stands a slider upright,
// ProgressBar.ShowPercent writes the share done, Help puts a line under
// a Form's field and Centered puts a widget in the middle.
//
// # Right-to-left layout
//
// Root.SetDirection(DirRTL) mirrors the layout for Arabic, Hebrew and
// other right-to-left languages; LocaleDirection gives the direction
// for a locale. The Root never mirrors by itself, so an app that is
// not translated keeps its layout. Base.SetDirection sets a subtree's
// direction, which its descendants and the popups it opens inherit: pin
// a block of numbers or media controls to DirLTR inside a mirrored
// window. Rows, Forms, Tabs, Stacks and Padding are laid out as the
// mirror image of their left-to-right layout (Margin.Left and
// Padding.Left act as the start side), labels align to the right, and
// Left and Right in Tabs, Toolbars and radio groups follow what is on
// screen. Tab keeps moving focus in tree order, which is reading order.
// The menu bar's titles start at the right, menus hang from the right
// edge of their title and submenus open to the left (a Layer's Side is
// mirrored, see window.PopupSide.Mirror); TabBar, SplitView, Panes,
// Expander, Checkbox, Radio, Switch, Button icons, Dropdown, MenuButton and
// SplitButton arrows, SearchField, SpinBox, ComboBox, ProgressBar, Breadcrumb,
// Chip, Badge, SegmentedControl, Avatar's status dot, NavView's
// sidebar, PageStack's back arrow and Wizard's steps are mirrored
// too. Scroll bars are at the left, and a
// ScrollView that scrolls sideways starts at the content's right edge.
// TextField and TextArea put their start, caret and placeholder at the
// right; text with no letters (numbers, an empty field) is laid out
// right to left there. Their Left and Right keys go by the paragraph, in
// any layout: where it runs right to left, Left goes on in the text and
// Right goes back. List rows, Table columns, Tree indents and
// GridView rows start at the right (Left expands a Tree node), a
// Slider's Min is at the right (pin a media position to DirLTR; SeekBar
// and TransportControls pin themselves), and Calendar, DatePicker and
// TimePicker follow the layout direction, not the locale (a
// TimePicker's fields follow the locale's order and digits). A
// ZoomView's picture is not mirrored; its Home and End go to the start
// and end corners. A SpinBox with
// LocaleFormat set shows and reads numbers in the locale's digits,
// separators and sign placement (SpinBox.Locale or the Root's locale),
// still accepting plain ASCII input. Pictures and icons move
// with the layout but are never flipped, except the ones that point
// along the reading direction: DirectionalIcon makes one (package
// widget/icon's Back, Forward, Undo and Redo), and Painter.Direction
// tells a PaintRow or an Icon which way the widget it paints runs.
// Text is not mirrored: the order of characters within a string comes
// from the Unicode bidirectional algorithm.
//
// # Forms and validation
//
// TextField, SpinBox and Dropdown check their own values: set Validate
// (on the text, the number or the chosen index) and the field shows an
// error under its box, with the box's border in the theme's Danger
// colour, when the user leaves the field after an edit (a text field)
// or changes the value (a spin box or dropdown). While a message shows,
// every change validates again, so a value put right clears it at once.
// A FieldWarning shows in the Warning colour and keeps the value valid.
// SetError shows an error only the app knows (a name the server says is
// taken). ValidateAll checks every field of a form or dialog, shows each
// one's message, focuses the first invalid one and returns its error:
// a dialog's confirm button returns ValidateAll(d) == nil to stay open
// until all is well. Valid reports a field's state, for an app that
// enables its own buttons. The message is one line, cut short with an
// ellipsis when the field is narrower; the field grows by its height
// while it shows (in a Form the labels stay centred on the boxes, in
// a Row they centre on box and message). Screen readers get the
// message as the start of the field's accessible description; that has
// been checked in the tree AccessTree builds, not yet with Orca,
// VoiceOver or Narrator.
//
// # Drag and drop
//
// List, Table, Tree and GridView drag their selected rows or tiles
// (OnDragStart) and take drops (OnDragOver and OnDrop, with a DropAt:
// onto an item, such as a folder or a playlist, or into the gap between
// two), and a TabBar takes drops onto its tabs. A Drag carries the
// items as Go values between the widgets of the app, with a drag image
// that follows the pointer; it moves unless the copy key (Control,
// Option on macOS) is held. Lists and grids scroll while a drag hovers
// near their edges, and a closed Tree node or a TabBar tab opens when a
// drag rests on it. When the pointer leaves the window the drag goes to
// the desktop with Drag.Files (text/uri-list) and Drag.Text, so files
// can be dragged out to a file manager; files dropped from other apps
// arrive as a Drag with no Source. Another program using this package is
// such an app: Items stay in their process, and a drag from it that
// carries nothing else is refused. Root.BeginDrag and DragTarget let
// widgets of your own take part. TextField and TextArea take a drag's
// Text or Files, from this app or another, through DropTarget, the
// lower-level interface. Tabs
// dragged between windows (package widget/dock) were tried by hand on
// Windows 11, macOS and Fedora KDE Plasma; other drags were tested
// mostly offscreen.
//
// # Zoom
//
// Root.SetUIScale zooms the whole interface, as a browser does: 1.25
// makes text, controls, icons, borders and gaps a quarter larger, and a
// quarter less fits in the window. It is a factor on top of the
// window's HiDPI scale. An app that sets FollowTextScale also has it
// multiplied, while FollowSystem is on, by the desktop's text size
// setting (window.AppearanceEvent.TextScale: GNOME's text scaling
// factor, Windows' "Text size"); by default that setting does not zoom
// the UI, as GTK and Windows apps scale only their text with it. ZoomIn, ZoomOut and ResetZoom step through the usual
// 50 to 300 percent; ZoomKeys binds them to Primary+Plus, Minus and 0,
// or a View menu can (see the Root.ZoomIn example). Widgets need do
// nothing: the Root lays the tree out in the window's size divided by
// the scale and paints at the window's scale times it, so their
// logical pixels simply get larger. The Root does not remember the
// scale; save it from OnUIScaleChange. Following the desktop's text
// size has not been run on a real GNOME or Windows desktop.
//
// # Dialog windows
//
// Root.ShowDialogWindow shows a Dialog in a window of its own, owned by
// the Root's window and modal to it, so it can be moved off the window
// and be bigger than it. Set Root.DialogWindows to make ShowDialog do so
// for every dialog, the built-in ones (Alert, Confirm, Prompt, wizards,
// DocumentController, updateprompt) included; where a window cannot open
// (an offscreen host, a fullscreen window, an error from the window
// package), the dialog shows in the window as before. In-window dialogs
// stay the default.
//
// On macOS, set Root.DialogSheets as well to show those windows as
// sheets, attached under the title bar of the window they belong to
// (window.Options.Sheet). It is off by default, and ignored on other
// platforms. A sheet has no title bar, so the dialog needs a Cancel
// button or OnCancel (Escape, Command-W); it cannot be moved or resized
// by the user. ShowDialog then uses a sheet in a fullscreen window too.
// A window shows one sheet at a time: a second dialog of the same Root
// waits, unseen, until the first closes (the input still goes to the
// one on the screen), and a dialog shown from a sheet is a sheet on it.
//
// The dialog gets a Root of its own, driven by the owner Root's Step, so
// Run, RunApp and hand-written loops need no change. It takes the
// owner's theme, Strings, locale, UI scale and direction each frame.
// Escape and the window's close button run the dialog's OnCancel;
// closing the owner closes its dialog windows without it. Screen readers
// are told it is a dialog. This was checked with fake hosts and window
// tests, and tried by hand on Windows 11 and macOS (0.3), which
// found faults; Cmd+Q and keyboard return on macOS are fixed since
// (#111). Real Linux desktops are untested (see window's "Owned and modal
// windows").
//
// Known gaps: GNOME by default attaches a modal dialog to its owner, so
// there it cannot be moved off the window. On Wayland the desktop decides
// which window gets the focus when the dialog closes. On macOS the View
// menu's full-screen command still acts on the owner while a dialog
// window is open.
//
// A program with no window of its own, such as a tray program, makes a
// Root with NewDialogRoot, and one run by RunApp asks App.DialogRoot.
// Such a Root has no window: its Alert, Confirm, Prompt and ShowDialog
// each open a dialog window with no owner, not modal, and bring it to
// the front. That was tried on Windows 11 and macOS.
//
// # Tool windows
//
// Root.OpenToolWindow shows a widget in a tool window owned by the
// Root's window (window.Options.ToolWindow): a floating panel or a
// palette. It stays above its owner, is left out of the task bar, and
// hides and closes with it, but is not modal: the owner keeps its input.
// Its Root is driven by the owner's as a dialog window's is, and key
// presses its widgets leave unused go to the owner's menu shortcuts and
// Actions. TabBar.OnDragOut starts a Drag when a tab is dragged out of
// its bar, and Drag.DroppedOutside and DropPoint tell, from OnEnd,
// whether it ended outside every window of the app and where. Package
// widget/dock builds its floating panels on these; they
// were tried by hand on Windows 11, macOS and Fedora KDE Plasma
// (Wayland). Other Linux desktops are untested.
//
// # Remembering window and layout state
//
// A StateKeeper restores a SavedState (window size, maximized and
// fullscreen, SplitView ratios, Panes sizes and collapsed panes, Table
// column widths, sorting and shown columns, the shown Tabs page,
// expanded Tree nodes) and captures it again, for the app to keep
// between launches, typically as a field of its settings struct in
// radlib's app/settings (see ExampleStateKeeper). Widgets are opted in
// one by one under names the app picks. The window's position is not
// kept (radui cannot place a top-level window, and Wayland lets no app
// do it). Status: the widget part is tested; the window part is tested
// against a stand-in window only, not yet on a real desktop.
//
// # Table cells and columns
//
// A Table draws plain text cells unless Table.PaintCell draws them:
// TableCell's PaintIcon, PaintCheck, PaintProgress and PaintBadge cover
// a file's icon and name, a check box, a progress bar and a status
// badge. Table.OnCellClick reports clicks on Clickable columns (and
// Space), and columns can be hidden by the app (TableColumn.Hidden,
// Table.ShowColumn) or by the user from a header menu
// (Table.ColumnMenu). Status: tested in this package
// only, not yet in a real app or on a real desktop.
//
// Columns wider than the table are cut off, unless Table.ScrollSideways
// lets it scroll sideways. A plain Table shows rows by their number and
// leaves their order to the app; a TableOf holds the items, sorts them at a
// click on a header, filters them, and keeps the selection on them. Status
// of both: tested offscreen only.
//
// # Code editing
//
// CodeEditor can have several cursors, and typing, deleting and pasting work
// at all of them: Primary+D adds the next match of the selection,
// Primary+Shift+L all of them, Alt+click places one and Shift+Alt+drag
// selects a column (see ExampleCodeEditor_SelectAllMatches).
//
// CodeEditor, TextArea and RichEditor know whether their text is saved:
// MarkSaved marks it, Modified tells, also after undo and redo, and
// WatchModified reports each change of the answer (see
// ExampleCodeEditor_MarkSaved). DocumentController.SetEditor does the saving
// questions and the window title from this. Status of both: Experimental.
//
// # Rich text editing
//
// RichEditor edits styled text for a mail or chat composer: bold, italic,
// strikethrough and code, links and pictures, in paragraphs, headings,
// lists, task lists, quotes and code blocks. It reads and writes Markdown
// (SetMarkdown, Markdown), DocView blocks (SetBlocks, Blocks) and HTML for
// mail (HTML). FormatActions gives its commands as Actions with shortcuts,
// for a toolbar or a menu. A click or Primary+Enter ticks a checklist item
// (Primary+Shift+Enter where Primary+Enter submits), and screen readers get
// a check box for each. Copy puts Markdown, HTML and plain text on the
// clipboard; Paste takes them back in that order, then a picture
// (OnPasteImage), then plain text. Markdown typed in it is formatted as it
// is typed (Autoformat), and package spellcheck marks its misspelled words.
// Markdown it cannot show as formats, such as a table or raw HTML, is kept
// as source and written back unchanged. Code and kept source are laid out
// left to right, as in CodeEditor. It was tried by hand on macOS and
// Windows 11, with pasting from a browser;
// pasting from Word and Google Docs was tested with copies of what they
// put on the clipboard.
//
// # Built-in text
//
// The text radui itself shows (dialog buttons, the editors' context
// menus, accessibility names such as a Calendar's "Next month") comes
// from the Root's Strings table, chosen by the environment's messages
// locale (LANGUAGE, LC_ALL, LC_MESSAGES, LANG) or, once the app calls
// Root.SetLocale, by that locale: radui ships tables for German,
// Spanish, French, Italian, Japanese, Dutch, Polish, Portuguese,
// Russian and Simplified Chinese (StringsFor), and English for the
// rest. Counts ("3 of 12", "5 matches") are MessageFormat patterns with
// the language's plural forms and digits. Root.SetStrings overrides any
// part of the table, such as to add a language. On Windows and macOS
// those variables are usually unset, so the text is English there until
// the app calls SetLocale with the user's language.
//
// # The event loop
//
// widget.Run(app, root) is the whole loop: it handles events, draws
// frames, sleeps until the next timer or animation, and connects to the
// platform's accessibility service in the background. RunWith takes a
// context and options (an existing Access, no accessibility, an OnTick
// hook); it returns ctx.Err() when the context is done, leaving the
// windows open. An app that must own its loop (to multiplex its own
// channels, or embed radui in another loop) calls Root.Step for each
// event and Root.Step(nil) once after each poll, sleeping until
// Root.Deadline, and makes its roots accessible with StartAccess (or
// OpenAccess, which waits) and Access.Add; whoever makes an Access
// closes it. Everything here runs on the UI goroutine, the one that
// created the window.App.
//
// # Threading
//
// Widgets, Roots and Themes are not safe for concurrent use. Create,
// read and change them only on the UI goroutine: the one that polls the
// window's App, which is the goroutine running Run (or your own loop of
// Root.Step). On macOS that is the main goroutine, since
// window.NewApp must be called from main; on Windows it is the goroutine
// that called window.NewApp. NewApp does not lock that goroutine to an OS
// thread: the windows live on a UI thread of their own.
//
// Every callback the package makes runs on that goroutine, from Handle
// or Frame: the On... fields, hooks such as List.Text or DocView.Custom,
// Layer.Dismiss, and the functions given to Root.After, Root.Animate and
// Root.Post. A callback may change any widget directly.
//
// From any other goroutine (a file watcher, a network reply, a tray
// callback), hand work back with Root.Post, which runs a function on the
// UI goroutine at the Root's next Frame and wakes the loop, or post an
// event of your own with window.App.Post, which reaches Root.OnEvent.
// These two, Value.PostSet, Task.Cancel, Task.Done and Access.Err are
// the only calls that are safe from other goroutines. Run (or an Access) itself forwards assistive technologies' requests to the UI goroutine.
// Slow work (loading a file, highlighting a large document) belongs on
// another goroutine, with the result posted back: while a callback runs,
// the window does not repaint. Root.Go does that for you: it runs a
// function on its own goroutine with a context that closing the window
// cancels, delivers its progress reports and its end on the UI
// goroutine, and a TaskView shows one or more such tasks with a progress
// bar and a Cancel button. Where a new request replaces the one before (a
// search as the user types), a LatestTask cancels the old one and drops its
// results. For pictures, AsyncImage loads in the
// background with Root.Go, from an ImageCache (whose methods are also
// safe from any goroutine) that downsamples and keeps them; it loads the
// newest first, and ImageCacheOptions has it try again after failures
// that may pass and keep downloads on disk.
//
// # Data binding
//
// A Value is an observable value (Get, Set,
// Subscribe), and binding keeps widgets and Values in step both ways,
// so one settings struct of Values can drive a form and the rest of
// the app:
//
//	dark := widget.NewValue(false)
//	sw := widget.NewSwitch("Dark mode", nil)
//	unbind := sw.BindOn(dark) // the switch shows dark; toggling it sets dark
//	dark.Subscribe(func(on bool) { applyTheme(on) })
//	defer unbind()
//
// The input widgets bind their main value with a Bind... method
// (Checkbox.BindChecked, Switch.BindOn, RadioGroup.BindSelected,
// Slider.BindValue, SpinBox.BindValue, TextField.BindText,
// TextArea.BindText, Dropdown.BindSelected, DropdownOf.BindSelectedItem,
// SegmentedControl.BindSelected, Tabs.BindSelected, NavView.BindSelected,
// Calendar.BindSelected, DatePicker.BindSelected, TimePicker.BindTime,
// ComboBox.BindText, ColorPicker.BindColor,
// ColorButton.BindColor, Chip.BindSelected, SeekBar.BindPosition,
// VolumeControl.BindVolume and BindMuted, TransportControls.BindPlaying,
// Action.BindChecked, ListOf.BindItems, and Label.BindText one way),
// which leaves the widget's On... callback to the app. Anything else
// with an On... callback and a setter binds through the function Bind.
// Every input widget's On... callback is called for the user's edits;
// its doc says whether the program's setters call it too (most do not;
// TextField.SetText does). While a widget is bound, change the Value,
// not the widget: a setter that does not report (Checkbox.SetChecked)
// leaves the Value stale, and a later Set of its old value does nothing.
//
// The rules that keep this predictable, also for a view-model package
// built on top: a binding shows the Value at once and after each
// change; a user edit sets the Value before the widget's On...
// callback runs, and that callback is then called once with what the
// widget shows after the Value's subscribers ran (not at all when they
// put the old value back); a subscriber or binding is never told of a
// change it made itself, and edits a setter reports while a binding
// applies a value are ignored (but a change an On... callback then
// makes with the widget's setter is an edit), so bindings do not echo
// or loop; every binding and
// subscription ends with the function it returns (nothing ends it when
// a widget leaves the tree); and there is no global state. Values, like
// widgets, belong to the UI goroutine: other goroutines change one with
// Value.PostSet, which goes through Root.Post and keeps only the latest
// of the updates waiting.
//
// docs/mvvm.md in the radui-go repository shows a simple MVVM built
// on these pieces (Values in a view-model, widgets bound to them,
// Actions as commands), with the runnable program examples/mvvm.
//
// # Animation
//
// Root.Animate calls a function every displayed frame; Root.Tween is
// the timed form on top of it: it calls a function with the eased
// progress, from 0 to exactly 1, over a duration. Easing curves are
// Linear, EaseIn, EaseOut, EaseInOut and CubicBezier (CSS's
// cubic-bezier); Lerp, LerpRect and Mix move a number, a rectangle
// and a colour part of the way. Root.TweenRepeat plays a timed
// animation several times or until it is stopped, and back and forth
// with Repeat.Reverse. Setting Root.Transitions (off by
// default) plays the built-in transitions: Tabs fade the new page in,
// an Expander slides open and closed, and toasts slide in. They change
// only what is drawn: Tabs.Selected, Expander.Expanded and what is
// hidden for focus and accessibility change at once (except that a
// closing Expander's content stays until the slide ends). When the
// desktop asks for reduced motion (window.AppearanceEvent.ReduceMotion),
// or the app sets Root.ReduceMotion, Root.ReducedMotion reports it:
// Tween and the transitions jump to their end, scroll views jump
// instead of gliding, and animated Images hold their frame; apps check
// it for their own Animate calls. Status: tested offscreen
// only, not yet on a real desktop.
//
// # Zero values
//
// Make widgets with their New function (NewButton, NewList, Row, ...):
// most keep internal state that the constructor sets up, such as
// focusability, scroll state and selection, and their zero value is not
// usable. The exceptions are said in their docs: Base, Flex, Stack,
// Spacer, Padding, Grid, Label, Separator, IconView, Drawing, Image,
// AsyncImage, ProgressBar, Spinner, Badge and Avatar work as zero values
// (or struct literals), with the zero fields meaning what their docs say.
//
// The zero Root and the zero Theme are not usable: use NewRoot, and
// NewTheme or NewThemeFonts.
//
// Plain data types are made as literals, and their zero fields mean the
// default: Layer, MenuItem, Toast, Span, Block, TableColumn, Pane, TextStyle,
// Tokens, Insets, Size and Constraints. A zero Tokens is the built-in
// look.
//
// A nil callback means nobody is listening: OnClick, OnChange and the
// other On... fields, and the onChange and onClose arguments of the New
// functions, may be nil, and nil ones are not called. Fields that supply
// content say when they are required (Table.Cell and Tree.Children are);
// optional ones say what nil does.
//
// # Errors
//
// Few calls return errors. NewTheme fails when no UI font is installed
// (MustTheme panics then).
// Root.Frame, and so Root.Step(nil), Run and RunWith, return the error
// of presenting a frame; with a
// window.Window host that error is fatal (the connection to the display
// is gone) and window.App.Err reports it too. Run otherwise returns the
// app's error once it stops. File dialogs answer through
// window.FileDialogEvent.Err: window.ErrDialogCancelled when the user
// dismissed the dialog, window.ErrNoFileDialogs where the desktop has no
// file dialog service.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package widget
