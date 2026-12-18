# Bug hunt v2b: NEWPKG (radlib ics, trash, v2-only ffi/notify/tray/ClipBox/sixel; radui widget breaks, wayland #157)

Reviewer: engineer-reviewer, Opus 5.5, 2026-12-16. Trees: radlib-go origin/v2 4bf4b58, radui-go origin/v2 abe129b.
Count: 0 high, 1 medium, 1 low (both confirmed by failing repro tests).

## NEWPKG-1 (medium; bug, security) encoding/ics: a property named BEGIN or END survives Parse but WriteTo writes it as a component boundary
- File: encoding/ics/decode.go:233-247 (beginEnd compares only the text before the first ':' with BEGIN/END, so `BEGIN;:VEVENT` or `END;:VEVENT` is a property), encoding/ics/decode.go:301-308 (parseLine skips the empty parameter field, so Params is nil), encoding/ics/encode.go:77-120 (writeProp accepts property names BEGIN and END and writes `BEGIN:VEVENT`).
- Trigger: parse untrusted input containing `END;:VEVENT` / `BEGIN;:VEVENT` (or `BEGIN;:VALARM`, `END;:VCALENDAR`), then write it back with WriteTo/Bytes.
- Impact: parse -> write -> parse changes the tree. A server that sanitises, filters or re-serialises calendars (inspecting the parsed tree, then writing it) emits components it never saw: injected VEVENT/VALARM, or an early END:VCALENDAR. Also a hand-built Property{Name:"END"} gives broken output with no error.
- Fix (S): writeProp refuses property names BEGIN and END (any case) with an error; optionally the decoder treats such lines as a SyntaxError.
- Evidence: `go test -count=1 -run V2B ./encoding/ics` -> `VEVENTs: 1 after Parse, 2 after Bytes and Parse again` (FAIL). Test: repro-tests/radlib-go/encoding/ics/zz_v2b_newpkg_test.go.

## NEWPKG-2 (low; bug) image/sixel: large MaxSide overflows maxPixels: nil image, or panic in DecodeOptions
- File: image/sixel/sixel.go:83-85 (`maxPixels = int64(maxSide) * int64(maxSide)`, no overflow check; v2-only) and :140 (`advance`: `maxSide+1` overflows at MaxInt).
- Trigger: `Decode(data, 1<<32)` returns nil for a valid 4x12 image (main returns it: a v2 regression in Decode, since 2^64 wraps to 0). `DecodeOptions(data, &Options{MaxSide: math.MaxInt, MaxPixels: -1})` panics `slice bounds out of range [:4] with capacity 0` (MaxInt^2 wraps to 1, a zero-width canvas is allocated, x wraps to MinInt).
- Impact: caller-chosen limits ("no side limit"), not hostile data; wrong output / crash.
- Fix (S): clamp maxSide (e.g. to 1<<20 or math.MaxInt32) before use, and saturate maxSide*maxSide.
- Evidence: `go test -count=1 -run V2B ./image/sixel` -> `Decode(data, 1<<32): nil image`; `DecodeOptions(MaxSide: MaxInt, MaxPixels: -1): panic: runtime error: slice bounds out of range [:4] with capacity 0` (FAIL). Main check: Decode(data, 1<<32) -> (0,0)-(4,12).

## Earlier v2 fix check
- bughunt-v2-breaks V1 (notify New 25 s per attempt): fixed, holds (notify.go:183-195 attempt() 5 s per backend when no deadline and CallTimeout 0).
- V2 (Notes ctx deadline starves fallback): fixed, holds (radui apps/notes/main.go:145 uses Background, no deadline).
- V3 (dial ignores ctx; canceled ctx -> ErrUnavailable): fixed in notify (freedesktop.go:78, portal.go:26, notify.go:256-263) and tray (sni.go:79-86).
- V4 (tray doc 5 s vs 2 s): fixed (doc now says 5 s bound covers the dial).
- bigreview F2 (trash Move no ctx): fixed, Move(ctx, path); ctx checked before rename/shell, portal bounded by ctx.
- bigreview F4 (ics TimeProperty Local / unnamed zone): fixed, holds (time.go TimeProperty writes UTC Z).
- bigreview-radui: #97/#120/#121 checked again; AddButton/AddCancelButton/Alert/Confirm/Prompt close order and Default/OnCancel correct. No bug.

## Checked, no bug found
- ics decoder: unfolding linear, limits (line, size, props, params, comps, depth), sticky errors, BOM, caret decoding, DURATION overflow, leap second, TZID via LoadLocation (refuses ..). No RRULE expansion exists in the package, so no recurrence blowup.
- trash XDG: parent resolved, item not; home vs $topdir selection by st_dev; adminOwned/ownDir; O_EXCL info then renameat2 NOREPLACE; EXDEV -> ErrNoTrash; name cut; within() checks with resolved trash path. Portal: O_PATH|O_NOFOLLOW + /proc/self/fd reopen. Windows: IFileOperation vtable 5/18/21/22, sink slots 11/12 and callback arities, FOF/FOFX constants, COM init balance. macOS: Lstat-based isDirectory, UTF-8 refusal.
- ffi linux/arm64: Frame offsets (errnoFn 320, errno 328, x8 336) match trampoline_linux_arm64.s; stack area 16-byte aligned; x19-x21 saved, x18 untouched; keep has room for 8+16 Ptr plus IndirectResult.
- font/color ClipBox: thin wrapper on existing clipBox.
- sixel grow(): canvas stays <= maxPixels, copy of the w x h corner correct (only the overflow above).
- radui wayland #157: forget/destroyed handle live, zombie, server ids; Callback.done is the only destructor event among the covered protocols, so no other object leaks its id.

## Suspected (not confirmed)
- sys/trash rename_linux.go:60-66: under a seccomp profile that answers renameat2 with EPERM (old Docker/Flatpak-less sandboxes) Move fails with a permission error instead of falling back to rename(2). Needs such a box to check.
- sys/trash windows.go: a \\?\ long path or a path > MAX_PATH may be refused by SHCreateItemFromParsingName; and behaviour on junctions/symlinks (doc says the link is trashed) is unverified. Needs Windows.
