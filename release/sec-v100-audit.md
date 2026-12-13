# Security audit: radui-go v1.0.0 release range

Auditor: engineer-security-auditor (Fable 5.2). Date: 2026-12-13 (US Central).
Machine: linux/amd64, 16 GB, go1.26.12 (`GOTOOLCHAIN=go1.26.12`), fresh clones.

Range audited: radui-go `v0.5.2` .. `main` (a395307d6a0b38e4c2d899f58ffdd93959198232):
153 commits, 149 files, +33044/-396. radlib-go was read at v1.0.0 (0aaded7 is one docs
commit after the tag) only where radui calls into it. No security pass was recorded for
radui after v0.5.2; radlib's own passes are in radlib-go `release/sec-v050-audit.md`
(Addenda 20 and 21 for radlib 1.0).

Nothing was fixed. Test and fuzz harnesses were local files in a scratch copy, deleted
afterwards, not committed.

## Verdict

**TAG WITH KNOWN ISSUES. Overall risk: Low** (updated 2026-12-13: T1, the one Medium finding, is fixed, see its addendum; what remains is four Low findings, #78-#81, plus radlib-go #182).

Nothing found is High or Critical. There is no memory-safety problem, no crash on
malformed input, no secret in the history and no path from a password field to an
input method or to assistive technology.

The one Medium finding (T1) is a denial of service that needs the app to load a
hostile colour font. Apps that draw only their own bundled fonts or the system's are
not exposed. If any 1.0 app loads fonts from documents or from users, fix T1 before
the tag; otherwise list it in the release notes and fix it in the first patch
release. The four Low findings each need a specific setup and are listed for the
release notes or v1.1.

The new X11, XDND, selection and IBus code is careful work: every length from the
server or another client is checked, every wait has a deadline, every queue has a
cap, and the password rule holds under the races the reviews tried.

## Findings in the range

### T1 (Medium): text: a hostile COLR v1 font costs minutes of CPU and gigabytes of memory per glyph

- Where: `text/color.go:361` (`colorPainter.PushGroup` calls `c.SaveLayer` for every
  PaintComposite), `text/color.go:199` (`fill` paints the whole canvas for every
  gradient or solid), reached from `text/color.go:75` (`Font.DrawColorGlyph`, new in
  the range, PR #43) and from the Renderer for glyphs too big to cache
  (`text/render.go`, "Too big to cache: paint it in place"). The cached path
  (`text/color.go:490`, `colorGlyph`, at most 512 px a side) has the same cost in
  time but a small one in memory.
- What happens: radlib's `font/color` bounds a glyph's paint walk as HarfBuzz does
  (64 levels, 16384 graph edges), and that walk is cheap. radui then does real
  pixel work for each of those operations, with no budget of its own. Each
  PaintComposite makes two layers the size of the whole canvas, whatever the
  glyph's size or clip, and nested composites hold them all at once. So the cost is
  (operations) x (canvas pixels), set by the font, and the font needs only about
  1 KB of COLR data.
- Measured on a395307 (one glyph, one call, COLR table swapped into
  `text/testdata/colr.ttf`):

| Font | Call | Result |
|---|---|---|
| 64 x 255 layers of PaintComposite | `DrawColorGlyph` at 16 px on a 1920x1080 surface | 2 min 9 s |
| same | `DrawColorGlyph` at 1000 px on 1920x1080 | 2 min 22 s |
| same | Renderer cache path, 400 px glyph | 8.6 s |
| same | Renderer cache path, 16 px glyph | 34 ms (per glyph, per size) |
| 64 x 255 layers of PaintGlyph + linear gradient | `DrawColorGlyph` at 1000 px on 1920x1080 | 52 s |
| same | Renderer cache path, 400 px glyph | 8.1 s |
| 60 nested PaintComposite (about 1.3 KB of COLR) | `DrawColorGlyph` at 16 px on a 3840x2160 surface | 3.8 GiB heap held, 10.5 s |
| 30 nested PaintComposite | same | 1.9 GiB |

- Impact: an app that draws text in a font it does not trust (a document's embedded
  font, a user-picked font file) can be frozen or run out of memory by one glyph.
  A terminal that calls `DrawColorGlyph` straight onto the window canvas, which is
  the use #43 was written for, is the worst case. No memory corruption.
- How sure: confirmed by the reproducer below.
- Suggested fix, in order of value:
  1. Paint a colour glyph into an offscreen surface bounded by its clip box (or the
     canvas clip, whichever is smaller) and composite that once, so layers are the
     glyph's size and never the canvas's. This alone removes the canvas-size factor.
  2. Give `colorPainter` its own work budget per glyph: a cap on live layers (HarfBuzz
     and Skia effectively cap by depth; 8 to 16 is plenty for real fonts), on total
     layer pixels and on total filled pixels; stop painting when it is spent and
     report the glyph as drawn-with-nothing, as a broken bitmap already is.
  3. Export the caps as `DefaultMax...` constants (API.md) and add a hostile-font
     test and a fuzz target for `text` like radlib's `FuzzPaint`.
- Reproducer (package `text`; prints the timings above). `swapTable` rebuilds the
  sfnt directory with the COLR table replaced; `colrV1` is the builder from
  radlib-go `font/color/hostile_test.go`:

```go
func nestComposite(g uint16, depth int) []byte {
	a := []byte{10, 0, 0, 6, byte(g >> 8), byte(g), 2, 0, 0, 0x40, 0} // PaintGlyph(g, PaintSolid)
	if depth == 0 {
		return a
	}
	// PaintComposite: source offset, mode SrcOver, backdrop offset
	out := []byte{32, 0, 0, byte(8 + len(a)), 12, 0, 0, 8}
	return append(append(out, a...), nestComposite(g, depth-1)...)
}

func TestHostileNest(t *testing.T) {
	b, _ := os.ReadFile("testdata/colr.ttf")
	colr := colrV1(map[uint16][]byte{1: nestComposite(1, 60)}, nil)
	f, err := Parse(swapTable(t, b, "COLR", colr))
	if err != nil {
		t.Fatal(err)
	}
	s := gfx.NewSurface(3840, 2160)
	var m runtime.MemStats
	start := time.Now()
	f.DrawColorGlyph(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0))
	runtime.ReadMemStats(&m)
	t.Logf("%v, heap sys %d MiB", time.Since(start), m.HeapSys>>20) // 10.5 s, 3843 MiB
}
```

  The CPU case is the same with base glyph 1 = PaintColrLayers(64 layers), each of
  them PaintColrLayers(255 layers) of one PaintComposite(PaintGlyph solid,
  PaintGlyph solid).

**Addendum, 2026-12-13: T1 fixed on `fix/77-colr-budget` (14de5f4, fa54e13, 5a99430), merged to main as 26c00ee, radui-go #77. Status: closed. Residual: radlib-go #182 (Low).**

The COLR painter now counts each colour glyph's work in a first pass that draws nothing, and paints only a glyph that fits the budget, on a surface of the glyph's own size that is drawn onto the canvas once. A glyph over budget draws nothing, `DrawColorGlyph` reports false, and the Renderer fills the glyph's outline instead. Budget per glyph (unexported constants in `text/color.go`): 16 groups open at once; 16 Mi pixels (64 MiB) in the glyph's surface and open groups; 256 Ki outline segments loaded, each outline once per paint; 64 Mi units of work, weighted for rows, operations, outline edges, gradient tables, colour line stops (1024 a stop, charged before the line is read), gradient pixels and blend modes.

Re-checked by the auditor at 5a99430 with independent reproducers (linux/amd64, 4 cores):

- The audit's fonts: 60 nested composites on 3840x2160 (was 3.8 GiB) are rejected in under 1 ms with nothing allocated; 16,320 composites on 1920x1080 (was 39 to 65 s) are rejected in 2.4 ms at 1000 px and painted in 24 ms at 16 px.
- Review round 1 (B1, canvas width; B2, outline reloaded per layer): 86 to 102 s and 27 s down to 0.3 to 4 ms.
- Review round 2 (S1, colour line stops): 16 gradients of 65,535 unsorted stops, 1.8 to 2.0 s down to a rejection in about 50 ms.
- Worst glyphs that fit the budget: 0.15 to 0.42 s (flat fills of a long thin glyph, hue blends, a 26,000-point outline), 0.10 to 0.12 s for colour line stops. Memory: at most 64 MiB for the glyph's surface and groups.
- A glyph that would need a surface over 16 Mi pixels (a glyph with no usable bounds on a canvas over 4096 x 4096) is rejected before anything is allocated; checked on real 8192x8192 and 4096x4097 surfaces (1 KiB allocated, canvas untouched).
- `FuzzColorPaint`, 60 s, 1.09 M execs, clean; `go test -race ./...` and the 386 run pass; no API change.

Residual (Low, radlib-go #182, planned for v1.1.0): for a colour glyph with no clip box, radlib's `font/color` `Extents` walks the whole paint to find its bounds, loading up to 16 Mi outline segments. A hostile font can make that cost 0.4 to 0.8 s and about 220 MiB of short-lived memory per uncached glyph, before radui's budget applies. It is bounded and not fixable in radui without a radlib API change. The exposure condition is the same as T1's: the app must load an untrusted font.

Accepted behaviour changes: a colour glyph is blended with the canvas as one image (as the cached path always did); clearing COLR blend modes clear only the glyph's box; a very large or very complex real colour glyph can go over the budget and is then drawn as its outline, which for a COLR base glyph may be empty.

### T2 (Low): text: bitmap colour glyphs decode a PNG of up to 4096x4096 on every uncached draw

- Where: `text/color.go:413` (`decodePNG`), called from `colorPainter.Image`
  (`text/color.go:385`). Older than the range; `DrawColorGlyph` (new) has no cache at
  all, so every call decodes again.
- What happens: an sbix or CBDT strike may hold a PNG of 4096x4096. Each draw
  decodes it (64 MiB), copies it pixel by pixel through `image.Image.At` into a
  second 64 MiB surface, and may reduce it. Not measured; by reading, roughly half a
  second and 130 MiB per draw. Bounded, but large for one glyph, and a terminal
  redrawing a grid of them pays it per cell per frame.
- Fix: cap the decoded size nearer to what is drawn (for example 1024 a side, or
  refuse strikes more than a few times the requested ppem), copy rows through the
  concrete `*image.NRGBA`/`*image.RGBA` types, and keep the decoded strike in the
  Font or Renderer keyed by glyph and strike.

### X1 (Low, needs a specific setup): internal/x11: fallback from the display's socket to the abstract socket and to TCP sends the Xauthority cookie to whoever listens there

- Where: `internal/x11/conn.go:121-128` (the loop over `SocketPaths`, then
  `net.DialTimeout("tcp", ...)` when `Protocol == ""`), `internal/x11/display.go:85`
  (`"@" + p`), `internal/x11/auth.go:103` (`authFor` picks the FamilyLocal cookie for
  a loopback TCP peer too).
- What happens: for `DISPLAY=:N`, when `/tmp/.X11-unix/XN` cannot be connected, the
  client tries the abstract socket of the same name and then `localhost:6000+N`,
  and sends the MIT-MAGIC-COOKIE-1 for the display in its first packet. Both
  fallbacks are names any local user can listen on when the real server does not
  (current Xwayland under GNOME does not bind the abstract name, and almost no
  server listens on TCP). Whoever answers gets the cookie, which opens the user's
  real X server (keyboard, screen, clipboard) through its file-system socket, and
  can also play X server to the app.
- When it matters: only when the file-system socket is missing or refused while
  the network namespace is shared with an attacker: a container or sandbox with
  host networking and `DISPLAY` set but no `/tmp/.X11-unix` mount, or a stale
  `DISPLAY`. On an ordinary desktop the first connect succeeds and nothing else is
  tried.
- How sure: by reading the code; not exploited. Xlib has the same TCP fallback
  history; it is still not worth keeping.
- Fix: for a display with no host and no protocol, try the file-system socket
  only (keep the abstract name only behind an explicit `unix:` + abstract request,
  or drop it); use TCP only when the display names a host or `tcp/`; never send a
  FamilyLocal cookie over TCP that was reached by fallback.

### I1 (Low, needs a specific setup): internal/ibus: the daemon behind the address is not checked to be the user's

- Where: `internal/ibus/client.go:224` (`dbus.DialContext` to the address from
  `IBUS_ADDRESS` or the address file, `internal/ibus/address.go:84`), and
  `client.go:271` (on IBus's own bus signal senders are not checked, by design).
  radlib `sys/dbus` has no peer-credential check to call.
- What happens: the address file may name an abstract socket (older IBus writes
  `unix:abstract=...`; the name is visible to every local user in `/proc/net/unix`
  while the daemon runs). After the daemon dies and before a new one rewrites the
  file, another local user can bind that name. A radui app that connects then
  sends that process every non-password key the user types in text fields and
  accepts its CommitText and ForwardKeyEvent as typed input. Password fields stay
  safe: their keys are never offered.
- When it matters: a multi-user machine, an IBus old enough to use abstract
  sockets, and a dead daemon with a stale address file. libibus has the same
  exposure on the client side.
- Fix: after connecting to a unix socket for IBus, read `SO_PEERCRED` and refuse a
  peer whose uid is not the process's own (needs a small radlib `sys/dbus`
  addition, for example `Conn.PeerUID`); or refuse `unix:abstract=` addresses that
  come from the address file.

### D1 (Low, informational): window (macOS): RADUI_COCOA_DEBUG prints input-method text to stderr

- Where: `window/ime_darwin.go:318` (`println("radui ime:", ..., txt, ...)`), gated
  by the environment variable `RADUI_COCOA_DEBUG`.
- What happens: with the variable set, every text the input context inserts or
  marks is printed, whatever the field. Key presses of a password field bypass
  the input method (#61) so typed passwords do not pass through here, but text
  the system inserts by other means (the character palette, dictation) does, even
  while the password field has the focus.
- Fix: skip the text (print only its length) when `cw.text.Password` is set, and
  say in the doc for the variable that it logs typed text.

## Checked and found sound

**X11 wire and server replies** (`internal/x11/conn.go`, `wire.go`, `proto.go`,
`randr.go`, `xinput.go`, `events.go`). Packets over 64 MiB end the connection
before anything is allocated (`packetLen`); lengths are compared in uint64 so 386
cannot wrap; every variable-length reply (setup, GetProperty, GetKeyboardMapping,
GetModifierMapping, GetAtomName, RandR resources, CRTC info and monitors, XInput
device and class lists, XI2 device events) checks its counts against the bytes
present and has a count cap (256 CRTCs, 256 monitors, 64 outputs, 1024-byte atom
names, 256 XDND types, 128 valuator mask bytes). Fixed-offset reads rely on every
packet being at least 32 bytes, which the reader guarantees. `NewID` refuses a
zero or exhausted resource mask. Descriptors passed by the server are not
received (plain reads), so none can leak. Local fuzzing, 25 s each, no failures:
`parseSetup` 1.9M execs, `ParseXauthority` + `FindAuth` 2.5M, all reply and event
decoders together 2.5M, `ParseDisplay` 2.7M; the three committed targets
(`FuzzDndDecode`, `FuzzRandRDecode`, `FuzzXIDecode`) cover part of that.

**Selections, clipboard and INCR** (`internal/x11/selection.go`). Reads are capped
at `MaxSelection` (64 MiB) in both the one-shot and INCR paths, and by one clock:
2 s after the last answer, 10 s in all. An answer is taken only if it matches the
request's selection, target, time and property. Outgoing INCR transfers are
capped at 16 with a fair victim rule and expire when stalled. Requests naming the
app's own windows or a root window as requestor are refused (they would clobber
the app's event masks). MULTIPLE is refused. Password fields never own the
primary selection and cannot be copied or cut (`widget/editor.go`).

**XDND** (`internal/x11/xdnd.go`, `window/x11dnd_linux.go`). Messages are decoded
from fixed 32-byte events; the type list is capped at 256 atoms, the name cache
at 4096 entries, the target search at 16 levels; a proxy must name itself. Drop
data is read through the selection code, so the same size and time caps apply.
A drop is delivered to the app only for a MIME type the app accepted. Data is
handed to the app as bytes; radui does not open, resolve or follow any URI or
path from a drop.

**IBus client** (`internal/ibus`). Messages over 64 KiB and texts over 16 KiB are
dropped; the call queue (64), unanswered calls (256), inbox (1024) and messages
skipped during connect (256) are capped, and reaching a cap ends the connection;
every call must be answered in 500 ms; connecting is bounded at 1 s and runs off
the UI goroutine. The address file is read with `O_NONBLOCK`, must be a regular
file, and is capped at 16 KiB; the object path is validated before it goes into a
match rule; descriptors attached to messages are closed. On a session bus only
the owner that created the context is listened to. Local fuzzing of the address
and path helpers: 2.7M execs, no failures.

**Password fields and input methods.** X11: `imeCan` decides at send time, not at
queue time; a key is held until the app has handled every event pushed before
it, so a click or Tab that moves the focus to a password field is in effect
first; text and forwarded keys from the daemon are dropped while no usable field
has the context (`window/x11ime_linux.go`, tests in `TestX11IMEE2E`). macOS (#61):
key presses of a password field skip the input context, marked text is ignored,
input sources are limited to Roman ones, and secure event input is held only
while the app is active with a password field focused, through a balanced
switch (`window/secureinput.go`, tested on every platform) that is released on
window close, backend close and before a modal panel. Wayland still uses the
password content purpose (older than the range; a deliberate difference,
DECISIONS.md 2026-12-12).

**Password fields and accessibility.** `widget/access.go` gives assistive
technology bullets in place of the text (the length is visible, as in every
toolkit) and refuses every text request except SetText; the UIA tables never
give a password the Text pattern.

**AT-SPI adapter change** (`a11y/atspi_linux.go`). `Open(ctx, *Options)` only adds
cancellation and a 2 s dial bound; replies are still type-checked; the failure
path closes what was opened and removes the pending reply entry.

**Wayland** (`platform/wayland/data.go`, #67). The DataOffer handlers now return
before touching state when the decoder has an error; no descriptor handling
changed in the range. `DataOffer.Mimes` has no cap on the number of types a
source may announce (older than the range, each one costs the source a request);
worth a cap of a few hundred in v1.1.

**Windows** (`window/uithread.go`, `win32_windows.go`, `winapp_windows.go`). The
live-resize change moves the backend to its own UI thread; it adds no new input
from other processes. The UIA COM core (`a11y/uiacom.go`, `uiavariant.go`) is not
wired to any window yet (`provideRoot` has no caller). Read anyway: `this` pointers
from callers are looked up in a map and never dereferenced as Go objects, no Go
pointer is handed out, out-parameters are null-checked and zeroed, strings from
clients are capped at 1 MiB of UTF-16 units, and a panic in a callback becomes
`E_FAIL`. It needs its own pass when it is wired up, on real Windows.

**Logging.** No library code in the range logs clipboard, drag, selection or
typed data on Linux or Windows. The only debug prints are the macOS ones in D1
and two drag-and-drop lines that print types and lengths.

**Secrets.** Pattern scan of every patch in `v0.5.2..main` (49525 lines): 0 hits
for private keys, tokens or passwords. Whole-history scan for key and token
patterns: 0 hits.

**Dependencies and licences.** `go.mod` requires only
`git.radon.win/radon/radlib-go v1.0.0` (MIT, same owner); `go list -m all` shows
nothing else. No cgo, no `golang.org/x`. LICENSE is MIT. No binary or font files
were added in the range; the colour test fonts are generated by radlib's
`gen.py` and DejaVu and Inter carry their licence files.

**CI** (`.forgejo/workflows/ci.yml`). The new desktop job follows the existing
pattern: the token is in one step's environment, reaches git only through an
`http.extraHeader` for git.radon.win, and build and test steps never see it.

## Accepted by design (X11)

These are properties of X11, not defects in radui; recorded so they are not
raised again:

- Any client on the display can read the clipboard and primary selection, take
  them, and send synthetic key, pointer and XDND events, which the backend
  accepts as GTK and Qt do. An XdndDrop with no real drag reaches the app only
  for a type the app accepts.
- XdndSelection stays served after a drop times out, until the next drag, so a
  slow target can finish reading (DECISIONS.md 2026-12-12).
- The X server and the window manager are trusted for sizes: a ConfigureNotify
  near 65535x65535 makes `newBuffer` (`window/x11_linux.go:742`) ask for 16 GiB,
  and on 386 `w*h*4` wraps. Xorg will not send that; a clamp would cost nothing.
- A server or daemon that floods valid traffic can keep the UI goroutine busy.

## Claims against the code

- README.md:89 still says the X11 fallback has "no IME or drag and drop yet". Both
  are on main (`window/doc.go` is right). The release notes and README should say
  instead that the X11 backend is untested on real machines (Josh, DECISIONS.md
  2026-12-12).
- There is no `release/v1.0.0-notes.md` in radui yet. It must list T1 (unless
  fixed), the Experimental packages, X11 as untested, and Windows and macOS as
  experimental.
- The library rule "every decoder of untrusted data has tests and fuzzing" is not
  yet met by `parseSetup`, `ParseXauthority`, `parseProperty`, `ParseDisplay`, the
  IBus address and signal decoding, or `text`'s colour painter. They passed the
  local fuzzing above; committing those targets is cheap.

## Method

- Read every non-test Go change under `internal/x11`, `internal/ibus`,
  `window/x11*`, `window/ime_darwin.go`, `window/secureinput.go`,
  `window/uithread.go`, `window/win*_windows.go`, `text/`, `a11y/atspi_linux.go`,
  `a11y/uiacom.go`, `a11y/uiavariant.go`, `platform/wayland/data.go`, and the
  password paths in `widget/`.
- `go build ./...` and `go vet ./...` on linux/amd64: clean. `CGO_ENABLED=0 go vet
  ./...` for linux/386, linux/arm64, darwin/arm64, windows/amd64, windows/386:
  clean. `gofmt -l .`: empty.
- `go test -race ./...` on linux/amd64: all packages pass (widget 132 s, text
  22 s).
- `govulncheck ./...` (go1.26.12): "No vulnerabilities found."
- Local harnesses: the hostile COLR font tests of T1, five fuzz targets (20 to
  25 s each, 1.9M to 2.7M execs, no failures).

## Limits of this audit

- Nothing was run on a real X server, a real IBus or Fcitx5 daemon, macOS or
  Windows. The X11 e2e tests need Xvfb and were not run here; the macOS secure
  input and the Windows UI thread were read, not exercised.
- Test files in the range were not audited.
- `widget/menu.go`, `widget/list.go`, `widget/run.go`, `widget/root.go` and the
  example apps were skimmed for file, process and network use only (none found).
- radlib-go's parsers that radui calls (`font/color`, `font/sfnt`, `sys/dbus`,
  `image/gfx`) were audited in radlib's own passes and not again here, except
  for how radui spends their output (T1, T2).
- T2, X1, I1 and D1 were found by reading and were not reproduced.
