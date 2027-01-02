# Cookbook

Find the task in your own words, then open the example. Every link and name on
this page is checked by `go test ./internal/docscheck`. Examples that open a
window are compiled by tests but need a display to run.

One line per package: [RadLib](../radlib/docs/PACKAGES.md), [RadUI](../radui/docs/PACKAGES.md).
New to RadUI: take [the tour](tour/README.md). Building an app: [apps.md](apps.md). Missing a piece: [library-first.md](library-first.md).

## Windows and screens

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| Open a window, app startup, main loop | [widget](../radui/widget) | `RunApp`, `AppOptions` | [ExampleRunApp](../radui/widget/run_example_test.go) |
| Window with a list, listbox, rows, master list | [widget](../radui/widget) | `NewList`, `List.OnSelect` | [Example_windowWithList](../radui/widget/cookbook_example_test.go) |
| Table, data grid, columns | [widget](../radui/widget) | `NewTable`, `TableColumn` | [ExampleNewTable](../radui/widget/example_usage_test.go) |
| Sort and filter a table, keep the selection | [widget](../radui/widget) | `NewTableOf`, `TableOf.SetSortColumn`, `TableOf.TextFilter` | [ExampleTableOf](../radui/widget/tableof_example_test.go) |
| Wide table, scroll sideways | [widget](../radui/widget) | `Table.ScrollSideways`, `Table.ScrollToColumn` | [ExampleTable_ScrollToColumn](../radui/widget/tablesideways_example_test.go) |
| Form, input fields, validation | [widget](../radui/widget) | `Form`, `NewTextField`, `ValidateAll` | [ExampleValidateAll](../radui/widget/validate_example_test.go) |
| Settings window, preferences dialog | [widget](../radui/widget) | `NewSettingsView`, `NewSettingsRow` | [ExampleNewSettingsView](../radui/widget/settings_example_test.go) |
| Second window, multi-window | [widget](../radui/widget) | `App.OpenWindow` | [ExampleApp_OpenWindow](../radui/widget/appwindows_example_test.go) |
| Toast, snackbar, in-app message | [widget](../radui/widget) | `Root.ShowToast`, `Toast` | [ExampleRoot_ShowToast](../radui/widget/example_test.go) |
| Dialog, message box, confirm, alert, prompt | [widget](../radui/widget) | `NewDialog`, `Root.Confirm`, `Root.Alert`, `Root.Prompt` | [ExampleRoot_ShowDialogWindow](../radui/widget/dialogwindow_example_test.go) |
| Background work, async, goroutine, progress, cancel, spinner | [widget](../radui/widget) | `Root.Go`, `Root.Post`, `NewTaskView` | [ExampleRoot_Go](../radui/widget/task_example_test.go) |
| Markdown view, rich documents, pinch to zoom the text (`Zoomable`) | [widget](../radui/widget) | `NewMarkdownView` | [ExampleNewMarkdownView](../radui/widget/example_test.go) |
| Draw your own shapes, canvas, custom drawing | [widget](../radui/widget) | `NewDrawing`, `Painter` | [ExampleNewDrawing](../radui/widget/drawing_example_test.go) |
| Tabs at the bottom or at a side, side tabs | [widget](../radui/widget) | `NewTabs`, `Tabs.Side` | [ExampleTabs_side](../radui/widget/containers_example_test.go) |
| Type a date, date entry, birthday, expiry | [widget](../radui/widget) | `NewDateField`, `DateField.Calendar` | [ExampleNewDateField](../radui/widget/containers_example_test.go) |
| Terminal, run a shell or a command, coloured output of a program | [terminal](../radui/widget/terminal) | `NewView`, `View.Start`, `NewOutput` | [ExampleNewOutput](../radui/widget/terminal/example_test.go) |
| Card, titled box, panel that follows dark mode | [widget](../radui/widget) | `NewCard` | [ExampleNewCard](../radui/widget/containers_example_test.go) |
| Document tabs with pages and a + button | [widget](../radui/widget) | `NewDocTabs`, `TabBar.OnNew` | [ExampleNewDocTabs](../radui/widget/containers_example_test.go) |
| Windows inside a window, MDI, palettes | [widget](../radui/widget) | `NewDesk`, `Desk.Open`, `InnerWindow` | [ExampleNewDesk](../radui/widget/containers_example_test.go) |
| Percent on a progress bar, download progress | [widget](../radui/widget) | `NewProgressBar`, `ProgressBar.ShowPercent` | [ExampleProgressBar_percent](../radui/widget/containers_example_test.go) |
| Vertical slider, volume fader, equalizer bands | [widget](../radui/widget) | `NewSlider`, `Slider` | [ExampleSlider_vertical](../radui/widget/example_test.go) |
| Centre a widget in the window | [widget](../radui/widget) | `Centered` | [ExampleCentered](../radui/widget/example_test.go) |
| Animation that repeats, loops, pulses or goes back | [widget](../radui/widget) | `Root.TweenRepeat`, `Repeat` | [ExampleRoot_TweenRepeat](../radui/widget/example_test.go) |
| Data binding, show a number as text, two-way field | [widget](../radui/widget) | `Bind`, `NewValue` | [ExampleBind_number](../radui/widget/example_test.go) |
| Toolbar and menu icons | [widget/icon](../radui/widget/icon) | `Lookup`, `Names`, `Save` | [ExampleLookup](../radui/widget/icon/example_test.go) |
| Charts, graphs, plot, sparkline, gauge | [widget/chart](../radui/widget/chart) | `NewLineChart`, `NewBarChart`, `NewSeries` | [ExampleLineChart](../radui/widget/chart/example_test.go) |
| Code editor with several cursors, column selection | [widget](../radui/widget) | `NewCodeEditor`, `CodeEditor.SelectAllMatches`, `CodeEditor.SelectColumns` | [ExampleCodeEditor_SelectAllMatches](../radui/widget/codecursors_example_test.go) |
| Unsaved changes, saved mark, dirty flag | [widget](../radui/widget) | `CodeEditor.MarkSaved`, `CodeEditor.Modified`, `CodeEditor.WatchModified` | [ExampleCodeEditor_MarkSaved](../radui/widget/codemarks_example_test.go) |
| Music visualizer, animated background, shader effect | [gfx/effect](../radui/gfx/effect) | `New`, `Layer`, `Effect.Draw` | [Example](../radui/gfx/effect/example_test.go) |
| Show a shader effect in a window | [widget/effectview](../radui/widget/effectview) | `New`, `View` | [Example](../radui/widget/effectview/example_test.go) |
| Test the UI without a display, golden image | [widget/widgettest](../radui/widget/widgettest) | `New`, `Harness.Find` | [Example](../radui/widget/widgettest/example_test.go) |

## The desktop

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| Open file, save file, file picker, choose folder | [widget](../radui/widget) | `Root.ShowFileDialog` | [Example_openAndSaveFile](../radui/widget/cookbook_example_test.go) |
| Drag and drop, dropped files from the file manager | [widget](../radui/widget) | `List.OnDrop`, `Drag` | [Example_dropFiles](../radui/widget/cookbook_example_test.go) |
| Clipboard, copy and paste | [widget](../radui/widget) | `Root.SetClipboard`, `Root.Clipboard` | [Example_clipboard](../radui/widget/cookbook_example_test.go) |
| Tray icon, menu bar icon, status icon | [widget/tray](../radui/widget/tray) | `New`, `Options` | [ExampleNew](../radui/widget/tray/example_test.go) |
| Notification, desktop alert, push message | [sys/notify](../radlib/sys/notify) | `New`, `Notifier.Send`, `Notification` | [Example](../radlib/sys/notify/example_test.go) |
| Open a link or file with the default app, reveal in folder | [sys/assoc](../radlib/sys/assoc) | `Open`, `Reveal` | [ExampleOpen](../radlib/sys/assoc/example_topics_test.go) |
| Single instance, second launch hands over its files | [app/instance](../radlib/app/instance) | `Start`, `Call` | [Example](../radlib/app/instance/example_test.go) |
| Start at login, autostart | [sys/autostart](../radlib/sys/autostart) | `Enable`, `Disable` | [ExampleEnable](../radlib/sys/autostart/example_topics_test.go) |
| Global hotkey, system-wide shortcut | [sys/hotkey](../radlib/sys/hotkey) | `Register` | [Example](../radlib/sys/hotkey/example_test.go) |
| Watch a file or folder for changes | [sys/fswatch](../radlib/sys/fswatch) | `New`, `Watcher.Add` | [Example](../radlib/sys/fswatch/example_test.go) |
| Passwords, tokens, secrets, keychain | [sys/keyring](../radlib/sys/keyring) | `Keyring.SetPassword` | [ExampleKeyring_SetPassword](../radlib/sys/keyring/example_topics_test.go) |

## Data and files

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| Save settings, config file, persist preferences | [app/settings](../radlib/app/settings) | `Open`, `Store.Update` | [ExampleStore_Update](../radlib/app/settings/example_test.go) |
| Write a file safely, atomic save | [sys/atomicfile](../radlib/sys/atomicfile) | `WriteFile`, `Create` | [ExampleWriteFile](../radlib/sys/atomicfile/example_test.go) |
| Key-value store, embedded database, cache on disk | [storage/kv](../radlib/storage/kv) | `Open`, `DB.Update`, `Bucket.Put` | [Example](../radlib/storage/kv/example_test.go) |
| Read a SQLite database | [encoding/sqlite](../radlib/encoding/sqlite) | `Open` | [Example](../radlib/encoding/sqlite/example_test.go) |
| In-memory cache, LRU | [storage/lru](../radlib/storage/lru) | `New`, `Cache.GetOrLoad` | [ExampleCache_GetOrLoad](../radlib/storage/lru/example_test.go) |
| Undo, redo, history | [app/undo](../radlib/app/undo) | `New`, `Stack.Do` | [Example](../radlib/app/undo/example_test.go) |
| Unzip, extract an archive, 7z, tar | [archive/extract](../radlib/archive/extract) | `File` | [Example](../radlib/archive/extract/example_test.go) |
| Parse a DXF, CAD drawing | [cad/dxf](../radlib/cad/dxf) | `Read`, `Write` | [Example](../radlib/cad/dxf/example_test.go) |
| Read a DWG | [cad/dwg](../radlib/cad/dwg) | `Read` | [ExampleRead](../radlib/cad/dwg/example_test.go) |
| Write a PDF, make a report | [doc/pdf](../radlib/doc/pdf) | `NewWriter` | [ExampleNewWriter](../radlib/doc/pdf/example_writer_test.go) |
| Spreadsheet, Excel, XLSX | [doc/xlsx](../radlib/doc/xlsx) | `OpenFile` | [ExampleSheet_Rows](../radlib/doc/xlsx/example_test.go) |
| QR code, barcode | [image/qr](../radlib/image/qr) | `Encode` | [Example](../radlib/image/qr/example_test.go) |

## Network

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| HTTP client with retry, backoff (the client itself is net/http) | [net/retry](../radlib/net/retry) | `Do`, `ResponseError` | [ExampleResponseError](../radlib/net/retry/example_test.go) |
| Download a file with progress and resume, checksum | [net/download](../radlib/net/download) | `File`, `Options` | [ExampleFile](../radlib/net/download/example_test.go) |
| WebSocket | [net/websocket](../radlib/net/websocket) | `Dial` | [Example](../radlib/net/websocket/example_test.go) |
| Sign in with OAuth 2, PKCE | [auth/oauth2](../radlib/auth/oauth2) | `Config`, `Config.AuthorizeLoopback` | [ExampleConfig_AuthCodeURL](../radlib/auth/oauth2/example_test.go) |

## Media

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| Play a video, movie player | [widget/playerview](../radui/widget/playerview) | `New` | [Example](../radui/widget/playerview/example_test.go) |
| Play a video from a web address, HLS or MPEG-DASH | [media/player/remote](../radlib/media/player/remote) | `Open` | [Example](../radlib/media/player/remote/example_test.go) |
| Video picture with your own controls | [widget/videoview](../radui/widget/videoview) | `New` | [Example](../radui/widget/videoview/example_test.go) |
| ASS subtitles with their styling: karaoke, signs, fansubs | [media/subtitle/ass](../radlib/media/subtitle/ass) | `New`, `Renderer.Render`, `View` | [Example](../radlib/media/subtitle/ass/example_test.go) |
| Closed captions (CEA-608, CEA-708) and teletext subtitles of TV | [media/subtitle](../radlib/media/subtitle) | `NewCaptionDecoder`, `NewTeletextDecoder` | [ExampleCaptionDecoder](../radlib/media/subtitle/example_test.go) |
| Play a sound, audio output, beep | [sys/sound](../radlib/sys/sound) | `Play`, `Open` | [ExamplePlay](../radlib/sys/sound/example_test.go) |
| Decode Speex speech, play a .spx file | [media/speex](../radlib/media/speex) | `NewReader`, `NewTrackReader` | [Example](../radlib/media/speex/example_test.go) |
| Decode WavPack, play a .wv file | [media/wavpack](../radlib/media/wavpack) | `NewReader`, `Options.Correction` | [Example](../radlib/media/wavpack/example_test.go) |
| Play sound on a HomePod, AirPlay speaker | [net/airplay](../radlib/net/airplay) | `Browse`, `NewSender`, `Sender.Connect` | [Example](../radlib/net/airplay/example_test.go) |
| Send another program's sound to an AirPlay speaker | [net/airplay](../radlib/net/airplay) | `Options.Live`, `Sender.Write`, `SampleRate` | [ExampleSender_Write](../radlib/net/airplay/example_test.go) |
| Turn decoded or captured sound into 16 bit bytes | [media/audio/dsp](../radlib/media/audio/dsp) | `NewPCM16` | [ExampleNewPCM16](../radlib/media/audio/dsp/example_test.go) |
| Play films from a media server (NAS, MiniDLNA), or on a TV | [net/dlna](../radlib/net/dlna) | `Find`, `Server.Browse`, `Renderer.Load` | [Example](../radlib/net/dlna/example_test.go) |
| Record the sound of one program, capture | [sys/sound](../radlib/sys/sound) | `CaptureProgram`, `CaptureOptions` | [ExampleCaptureProgram](../radlib/sys/sound/example_test.go) |
| Interlaced video, TV and DVD recordings, deinterlace | [video](../radlib/video) | `Frame.Split`, `Frame.Interlaced` | [ExampleFrame_Split](../radlib/video/example_test.go) |

## Running and shipping

| Task | Package | Names | Example |
| --- | --- | --- | --- |
| Prompt that follows a window being resized | [sys/term/lineedit](../radlib/sys/term/lineedit) | `Options.LiveResize` | [Example_liveResize](../radlib/sys/term/lineedit/example_test.go) |
| Mac App Sandbox, App Store, graphics helper | [app/build](../radlib/app/build) | `CodeSign`, `CodeSignOptions.Inherit`, `Program` | [ExampleCodeSign_sandbox](../radlib/app/build/example_test.go) |
| Log to a file, logging | [app/logging](../radlib/app/logging) | `OpenFile` | [ExampleOpenFile](../radlib/app/logging/example_test.go) |
| Crash report | [app/crash](../radlib/app/crash) | `Recorder` | [Example](../radlib/app/crash/example_test.go) |
| Command line flags, subcommands | [app/cli](../radlib/app/cli) | `Command` | [Example](../radlib/app/cli/example_test.go) |
| Scheduled jobs, cron, timer | [app/cron](../radlib/app/cron) | `Parse`, `Scheduler` | [ExampleScheduler](../radlib/app/cron/example_test.go) |
| Auto update | [app/update](../radlib/app/update) | `NewChecker` | [Example](../radlib/app/update/example_test.go) |
| Package an app: AppImage, .app, Flatpak, installer | [app/pack](../radlib/app/pack) | `App` | [Example](../radlib/app/pack/example_test.go) |
