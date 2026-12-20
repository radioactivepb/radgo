# radui-go second bug hunt (pre-2.0, whole tree)

Reviewer: engineer-reviewer + engineer-qa, Opus 5.5, 2026-12-14. Brief: ~/work/rules/bughunt2.md (on top of bughunt-v2.md).
Worktree: ~/work/wt/bh2-radui, detached at origin/v2 950b504 ("v2: pin radlib v2 ada7d09").
Scope: the whole tree. I gave most time to a11y/ (it serves D-Bus calls from other processes), platform/wayland and internal/x11 (wire parsing), window/ (clipboard and DnD from other apps), text/ (rich layout, inline boxes, positions), the new v2 widgets (CommandPalette, TabBar reorder, SpinBox locale), and apps/notes (files, images, links).
Before starting I read bigreview-v2-radui, bughunt-v2-breaks-radui, bughunt-v1.2-radui-{platform,widget}, and radui-go-v2-117/118/123. I also checked the open radui-go issues (#122, 116, 115, 109, 104, 94, 85, 81, 76, 61, 54, 52, 51, 50, 49, 47, 40, 20, 18). None of the findings below is already filed or listed in those reviews. P1, P2 and P3 from the v1.2 platform hunt are fixed on v2.

**Result: 1 high, 6 medium, 4 low.** The known lead (styleKey NUL collision) is real. It is B8 below.

| id | sev | package | file:line (v2 950b504) | bug | proof | fix | on main? |
|----|-----|---------|------------------------|-----|-------|-----|----------|
| B1 | high | a11y (AT-SPI) | a11y/atspi_linux.go:1284-1288 (GetText via `sub`), and every `s`-typed reply or signal (Name, Description, Text); widget/access.go:532, widget/codeeditor.go:1778 | Text or names holding invalid UTF-8 go onto the bus as is. dbus-daemon then **drops the app's whole a11y connection**, and the app disappears from the screen reader for the rest of the session. Ordinary data triggers it: a Latin-1 file in a CodeEditor or TextArea (both keep raw bytes), or a non-UTF-8 file name in a list or tree. | probe a11y/zz_bh2_probe_linux_test.go TestBH2InvalidUTF8Text, on a real dbus-daemon: `GetText err: …Error.NoReply`, then `Name err: …Error.ServiceUnknown` (connection gone). widget probe: `SetText("caf\xe9")` keeps `"caf\xe9"` | S: `strings.ToValidUTF8(s, "�")` at the a11y boundary (Update or reply/emit), and map offsets on the sanitised text | yes |
| B2 | medium | a11y (AT-SPI) | a11y/atspi_linux.go:1351-1375 (GetRangeExtents loop) | GetRangeExtents runs `bytesAt` (O(n)) once per character in the range, so it is O(range × text length). It holds `a.mu.RLock` on the bus reader goroutine the whole time. `GetRangeExtents(0, -1)` (−1 means the end) on a 1 MB text runs for minutes. Meanwhile every later a11y call waits, and `Update` (the UI thread) blocks on the write lock, so the app freezes. Even a short range near the end of a big CodeEditor buffer costs range × size. Any same-uid bus client can send it, and so can Orca or Accerciser. | probe TestBH2RangeExtentsQuadratic: 10k chars 67 ms, 20k 218 ms, 40k 838 ms (×4 per ×2) | S: walk byte offsets once (`for i := range s`) instead of `bytesAt` per character; cap the range to the laid-out lines | yes |
| B3 | medium | apps/notes | apps/notes/helpers.go:58 (loadImage) | `image.Decode` runs on the UI goroutine with no size check. A 72-byte PNG that declares 16000×16000 makes Go's decoder allocate about 1 GB before it fails. At 46000×46000 it needs about 8 GB, and the app is killed for lack of memory. A failed decode is not cached, so each preview refresh decodes again. The code itself says "a note may come from anywhere" (app.go:1030): a shared or synced notes folder with a crafted picture crashes the app when the note is opened. | /tmp/bh2png (copy in zz_probes/pngbomb.go.txt): `file 72 bytes, err png: invalid format: not enough pixel data, TotalAlloc 977 MB` | S: `image.DecodeConfig` first and refuse above a pixel cap (say 50 MP); cache failures by mtime | yes |
| B4 | medium | widget (CommandPalette) | widget/commandpalette.go:95-99 with widget/list.go:476 | A right click or middle click on any result except the selected one **runs that command**. The reason: List picks a row on a non-left press when the row is not selected (meant for context menus), and the palette's OnSelect runs the command. A user right-clicking "Delete note" or "Close Window" runs it. The doc says "a click on a result runs it". | probe TestBH2PaletteRightClickRuns: `ran after right click: [saveall], open false` | S: run only on a left press (an unexported List hook, or check the button in the palette) | no (v2 only) |
| B5 | medium | widget (TabBar) | widget/tabbar.go:412-416 (PointerDown: `t.pick(i)`, then `t.pressTab = i`) | Insert and Remove now cancel a drag (review fix c17814a). But `pressTab` is set *after* `pick` has called OnSelect. If the app's OnSelect adds or removes a tab (a preview tab that closes when another tab is picked, as in VS Code), pressTab holds a stale index, and the drag then **moves a different tab**. | probe TestBH2TabBarOnSelectRemove: tabs a,p,b,c,d, OnSelect removes the preview tab p, drag b to the front → order `cabd`, OnReorder(2,0) (c moved, not b) | S: set pressTab and pressX before `pick`, or re-find the tab after it | no (v2 only) |
| B6 | medium | apps/notes | apps/notes/store.go:237-239 (safeName) | `s[:120]` cuts bytes, not runes. firstLineTitle allows 60 runes (up to 240 bytes), so a first line like "a日本語…" gives a file name ending in half a character. On Linux the note gets an invalid UTF-8 name, and B1 then applies to the tree. On macOS, APFS refuses names that are not valid UTF-8 (EILSEQ, from reasoning: not run on a Mac). Then `edited` fails "Cannot create a note" on every keystroke, and the typed text is never saved. Rename goes through the same path. | apps/notes/zz_bh2_probe_test.go: `title 60 runes 178 bytes -> name 120 bytes, valid UTF-8 false` | S: back off to a rune boundary (`for !utf8.RuneStart(s[n])`), then TrimSpace again | yes |
| B7 | medium (a11y + big files) | a11y (AT-SPI) | a11y/atspi_linux.go:1269-1271, 1295, 1320, 1340 (all `bytesAt`), 565-582 (`textEvents`) | This is related to B2 but separate. Each text call converts character offsets by scanning from the start, and textEvents turns the whole old and new text into `[]rune` on every update. A 10 MB CodeEditor (#115 big files) costs about 80 MB of rune slices per keystroke while a screen reader is running. File open also sends the whole text in one TextChanged signal; above dbus's 128 MB message limit it fails silently. | reading; the B2 probe shows the per-call bytesAt cost | M: diff on bytes first and convert only the changed middle; cache a rune index | yes |
| B8 | low | widget (TextArea, CodeEditor) | widget/styler.go:102-130 (styleKey), used at widget/paralayout.go:155-158, widget/codeeditor.go:1036-1039, widget/codelong.go:177-178 | **The known lead is confirmed.** A plain paragraph is cached under its own text, and a styled one under `para + "\x00" + encoded styles`. Both kinds share one map, and so do CodeEditor's row pool and chunk cache. A line whose bytes equal another line's styled key takes that line's layout (or gives it its own). In the probe a 20-byte line was drawn as the red "a" of line 0. Only text that contains NUL can do this, so it needs a crafted file, but the result is that one line shows another line's text (spoofing in a code viewer). | probe TestBH2StyleKeyCollision: `para1 len 20, layout text end 1, lay==para0 true` | S: make the keys disjoint (prefix every key with a kind byte, or key styled entries in a second map) | yes |
| B9 | low | platform/wayland | platform/wayland/wire.go:132-141 (Decoder.Array) | On 32-bit, `n := int(d.Uint())` with n in 0x7FFFFFFD..0x7FFFFFFF makes `(n+3)&^3` overflow to a negative p. That passes the `p > len(d.b) \|\| n < 0` check, and `d.b[:n:n]` panics. The compositor is trusted, so this is a hardening gap that a buggy or hostile compositor can reach on linux/386. | probe platform/wayland/zz_bh2_probe_test.go: `GOARCH=386` → `panic: slice bounds out of range [::2147483646] with capacity 4`; amd64 ok | S: check `n > len(d.b)` (as uint32) before rounding | yes |
| B10 | low | widget (TabBar) | widget/tabbar.go:109-139 (Insert/Remove) | Insert and Remove reset `pressTab` but not `pressClose`. Say the user presses a tab's close button (or middle-clicks the tab), and a tab before it is removed before the release. The release then closes **the tab that slid under the pointer**, which may have unsaved changes. | probe TestBH2TabBarCloseAfterRemove: pressed close on `cccc`, Remove(0), release → `closed [dddd]` | S: `t.pressClose = -1` in Insert and Remove | yes (pressClose is on main) |
| B11 | low | widget (SpinBox locale) | widget/spinfmt.go:130 (`[]rune(rest)[0]`) | parse turns the whole rest of the string into runes once per character, so it is O(n²). Pasting a long run of digits into a SpinBox with LocaleFormat and pressing Enter (or moving focus away) freezes the UI. | probe TestBH2SpinParseQuadratic: 40k digits 4.75 s, 80k digits 18.5 s | S: `utf8.DecodeRuneInString(rest)`; optionally cap the input length | no (v2 only) |

## Details

### B1: invalid UTF-8 takes the app off the accessibility bus

The D-Bus spec requires every `s` value to be valid UTF-8, and dbus-daemon checks this on each message. A message that fails the check makes the daemon disconnect the sender. radlib's dbus encoder (sys/dbus/value.go:482) refuses NUL bytes but passes any other bytes through. radui's widgets keep raw bytes: `TextArea.SetText("caf\xe9")` and `CodeEditor.SetText` keep `"caf\xe9"`. widget/access.go:532 and codeeditor.go:1778 then hand the text to a11y unchanged.

The probe runs against a real dbus-daemon (privateBus). It shows the GetText call getting NoReply, and after that the app's unique name is gone (ServiceUnknown). The same thing happens without any screen-reader call, because Update sends Name and Description in PropertyChange signals. A file name or window title with invalid UTF-8 therefore drops the connection as soon as the tree updates.

A NUL byte has a milder effect: ReplyValues fails and the client gets `Error.Failed`, and signals carrying it are dropped silently.

Fix: sanitise once in `Adapter.Update`, keeping a map from offsets in the sanitised text back to the original, or sanitise in widget Access. ToValidUTF8 changes byte offsets, so Caret, SelStart and the line Start/End must be mapped too.

### B2 and B7: quadratic text calls under the adapter lock

`serve` runs on the connection's single reader goroutine and holds `a.mu.RLock` while `answer` runs. GetRangeExtents loops `for o := st + 1; o < en; o++ { charBox(tx, bytesAt(s, o)) }`, and `bytesAt` scans s from the start each time. Negative offsets clamp to the end (`clamp(-1) == n`), so `(0, -1)` covers the whole text. On a 1 MB text that is about 10^12 steps. While it runs, `Adapter.Update`'s `a.mu.Lock()` blocks the UI thread, and no other a11y call is answered.

B7 is the same scan-from-start cost in every other text method, plus the `[]rune` copies in textEvents. It is linear per call but heavy for #115-size documents.

### B3: decompression bomb in the notes preview

loadImage restricts images to the notes folder (store.abs), but it decodes whatever is there with no size limit. The decode runs synchronously during preview layout. Since `a.images` stores successes only, a bomb is decoded again on every preview refresh after a keystroke. Check DecodeConfig first.

### B4: right-click runs a palette command

list.go:476 picks the row when `e.Button == ButtonLeft || !l.selected[i]`. This is right for a plain List, where a right click should select the row its context menu is for. But the palette wires `OnSelect` to `run`, and `refilter` selects row 0 only, so a right or middle click on any other row runs it.

### B5: OnSelect re-entrancy leaves a stale press index

PointerDown left calls `t.pick(i)`, which fires OnSelect synchronously. If OnSelect calls Remove or Insert, cancelDrag runs and resets pressTab. Then line 415 sets `t.pressTab, t.pressX = i, …` with the old i. In the probe, b (index 2) was dragged after a preview tab at index 1 closed in OnSelect. The bar moved c instead, and OnReorder(2, 0) reported c's move to the app.

### B6: half a character in a note's file name

`firstLineTitle` caps at 60 runes, and `safeName` then caps at 120 bytes with `s[:120]`. Titles that mix ASCII with CJK, emoji or other multi-byte text cross 120 bytes in the middle of a character. On Linux the note is created with an invalid UTF-8 name, and its tree entry then hits B1. On macOS (reasoning only, not run) APFS refuses the name, and `edited` keeps failing until the user changes the first line.

### B8: styleKey collision (the lead)

`key := para; if len(styles) > 0 { key = styleKey(para, styles) }`. The styled key is `para`, a NUL byte, then the encoded styles, so a plain paragraph whose text equals some styled key collides with it. The probe lays out "a" (styled red) and `styleKey("a", styles)` (plain) in one paraCache. Paragraph 1 gets paragraph 0's layout, with `Lines[-1].End == 1` for a 20-byte paragraph. The caret and hit-test code clamp, so nothing panics, but the line draws the wrong text. CodeEditor's `c.pool` and `c.chunks` use the same keys. It cannot happen by accident: the text needs a NUL followed by exactly the right bytes.

### B9: Wayland array length overflow on 386

Messages are at most 64 KiB, so no well-formed event carries such a length. The fix is to compare n with `len(d.b)` before rounding.

### B10 and B11

See the table. Both are small and come with probes.

## Checked, nothing found

- **Fuzz targets, 60 s each, all PASS:** text FuzzColorPaint, FuzzLayout; xkb FuzzParse, FuzzKeysymFromName; xkb/compose FuzzParse; window FuzzParseShortcut; a11y FuzzUIAWords386; widget FuzzHTMLBlocks; internal/x11 FuzzDndDecode, FuzzRandRDecode, FuzzXIDecode.
- **Probe fuzzers I wrote (not committed), both PASS:**
  - text FuzzBH2Rich (90 s, 140k execs): LayoutRich with Inline boxes (any float sizes or descent), Super/Subscript, nil faces and wrapping, checking line cover, Caret, SpanOf, InlineRect, Index, SpanAt and DrawRich.
  - widget FuzzBH2SpinParse (60 s, 24 locales including Arabic, Persian, Bengali, Thai digits, de-CH, en-IN): parse never panics, and format→parse round-trips at 0–4 decimals.
- **`go test -race -short`:** window, a11y, platform/..., internal/..., text and apps/... all ok. widget -race was run by the big review on c17814a; v2 has not changed widget since.
- **internal/x11:** packet length limit, INCR (MaxSelection on both paths), GetProperty `after` capped at 1<<30, NewID overflow check.
- **internal/ibus:** reply and signal signatures checked before Values, owner check, and charsToBytes.
- **platform/wayland:** zombie fds, SendDestructor, MSG_CTRUNC, Release now uses destroy (v1.2 P2 fixed), and fallbackCursor nils the buffer (P1 fixed).
- **window clipboard and DnD on Wayland:** a 64 MiB limit and a 2 s deadline on reads. Self-drops are served from a goroutine. Note that more than 64 MiB is cut off silently and returned as ok (not filed: documented limit).
- **apps/notes:** Store.abs refuses `..` and non-canonical paths, Write is atomic (temp file, fsync, rename), and followLink allows only http, https and mailto (webLink). On macOS `open` gets the URL as one argument. loadImage never fetches remote URLs.
- **CommandPalette:** focus trap, Close re-entrancy, Results after SetCommands. The known items (direct Commands mutation, disabled rows reachable) are not repeated here.

## Not done

- Nothing was run on macOS or Windows. B6's macOS effect is reasoned from APFS behaviour. UIA is a stub (#51).
- No live compositor. B9 was shown with a Decoder unit probe only.

## Probes (in ~/work/wt/bh2-radui, not committed)

a11y/zz_bh2_probe_linux_test.go (B1, B2), widget/zz_bh2_probe_test.go (B4, B5, B8, B10, B11, editor raw bytes), widget/zz_bh2_spinfuzz_test.go, text/zz_bh2_probe_test.go (FuzzBH2Rich), platform/wayland/zz_bh2_probe_test.go (B9), apps/notes/zz_bh2_probe_test.go (B6), zz_probes/pngbomb.go.txt (B3; runnable copy in /tmp/bh2png).
