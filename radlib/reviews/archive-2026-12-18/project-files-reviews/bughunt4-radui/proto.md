# Bug hunt 4: radui-go PROTO area (wire protocols and IPC parsing)

Base: main 812973c, worktree /root/w/wt-proto (local only). Env as in BRIEF. Model: Claude Opus 5.5 (claude-opus-5-5).

Scope covered: the changes since hunt 3 (`git diff 6da7588..812973c`: platform/wayland conn.go, data.go, input.go, xkb/xkb.go; nothing changed in internal/x11, internal/ibus, internal/peercred, internal/wltest or staging), the hunt-3 fixes, xkb Parse global state, and the text-input-v3 path from the wire to the widgets (hunt 3 left the 32-bit IME counts as an unconfirmed note).

## Hunt-3 fix verification

I ran the hunt-3 repros, copied unchanged into the worktree.

| Issue | Result | Evidence |
|---|---|---|
| #153 PROTO-1 DispatchTimeout(0) | HOLDS | `TestProtoDispatchTimeoutZeroReadsPending`: `DispatchTimeout(0) #0 = true, <nil>; callbacks=1`, PASS. The fix (5d87a3b) uses `recvmsg(MSG_DONTWAIT)` through `SyscallConn().Control`. |
| #154 PROTO-2 ReadKeymap SIGBUS | HOLDS | `TestProtoReadKeymapSizeBeyondFile`: `len=14 err=<nil>`, PASS, no SIGBUS. It now does fstat plus pread into `min(size, st.Size)`. |
| #155 PROTO-3 group index alloc | HOLDS | `TestProtoParseHugeGroupIndex`: `TotalAlloc grew by 0 MiB`, PASS. Groups >= 4 are skipped (xkb.go:679). |
| #156 PROTO-4 Lookup on 386 | HOLDS | `GOARCH=386 go test -run TestProtoLookupHugeGroup`: `sym=0x63`, PASS. |
| #157 PROTO-5 (open) | CHANGED, half fixed | Commit ac80b23 is on main but the issue is still open. `registerServer` now refuses ids below serverIDBase or already in use (conn.go:246-257). The hunt-3 repro now ends with `server new_id 1 is not in the server's range; object 1 is now *wayland.Display`. It still "FAILs" only because it expected the later ProtocolError, and the connection is now failed first, which is correct. `forget` ignores id <= 1 and server ids (conn.go:271-278). **Remaining:** a delete_id for a live client object (for example a live wl_surface) still deletes it and returns its id to freeIDs (conn.go:275-278), so the delete_id half is only partly fixed. Freeing only zombies needs a special case for wl_callback, which the server destroys itself (core.go:48). I did not re-file this; it belongs on #157. |

## Findings

| ID | Sev | Labels | Title |
|---|---|---|---|
| PROTO-6 | Medium | bug, security | platform/wayland/xkb: vmodOrder is package-global, so one keymap with 24 virtual modifiers corrupts every later keymap, and concurrent Parse races |
| PROTO-7 | Low | bug, security | window/widget: on 32-bit a compositor's delete_surrounding_text length overflows and panics TextField/TextArea/CodeEditor |

---

## PROTO-6 (Medium, bug + security): platform/wayland/xkb: vmodOrder is package-global, so one keymap with 24 virtual modifiers corrupts every later keymap, and concurrent Parse races

**Where:** platform/wayland/xkb/xkb.go:342-365 (`var vmodOrder`, `vmodBit`, `resolveMask`). It is called from `virtualMods` (:603) and `modExpr` (:633), and reached from window/wayland_linux.go:766 on every wl_keyboard.keymap.

**What is wrong:** The table that maps virtual modifier names to placeholder bits is a package variable. It is never reset between `Parse` calls and has no lock. It holds at most 24 names; after that `vmodBit` returns 0 for any new name.
1. **Persistent poisoning:** a keymap that names 24 virtual modifiers (or uses 24 unknown tokens in modifier expressions) fills the table for the life of the process. In every later keymap, a virtual modifier that was not already in the table (for example `LevelThree`) resolves to mask 0. A type entry such as `map[LevelThree] = 3` then has mods 0 and matches when **no** modifier is held (`keyType.level`, xkb.go:74-81). Plain keys then type their AltGr symbol.
2. **Data race:** `Parse` looks pure (its doc says the Keymap is not modified after Parse), but two concurrent Parse calls race on vmodOrder. Examples are two Apps or keyboards in one process, or any library user calling Parse. A race can also give two names the same bit or mismatched bits.

**How to trigger:** A compositor sends one keymap with `virtual_modifiers Junk0,...,Junk23;`. All later keymaps (layout switch, new seat, reconnect) are wrong until the process restarts. Real keymaps use about 8 names (I measured 8 after parsing all 5 testdata keymaps in turn), so benign compositors do not hit the limit.

**Impact:** Wrong characters are typed for the rest of the process (for example `@` for `q` on German), and the cause is invisible. There is also a data race in a public API.

**Evidence** (platform/wayland/xkb/zz_b4_proto_test.go):
```
$ go test -count=1 -run TestB4ProtoVmod -v ./platform/wayland/xkb
=== RUN   TestB4ProtoVmodOrderPoisoned
    zz_b4_proto_test.go:34: after a keymap with 24 virtual modifiers, us-de group 2 Q with mods 0x0 = '@', want 'q'
--- FAIL: TestB4ProtoVmodOrderPoisoned (0.00s)
$ CGO_ENABLED=1 go test -race -count=1 -run TestB4ProtoParseConcurrent ./platform/wayland/xkb
WARNING: DATA RACE
Read at 0x00000093b0a0 by goroutine 8:
  ...xkb.vmodBit()            xkb.go:345
  ...xkb.(*parser).virtualMods() xkb.go:603
  ...xkb.Parse()              xkb.go:188
(write at xkb.go:353 by another goroutine)
```
(In isolation, us-de passes TestUSAndGerman.)

**Suggested fix:** Move vmodOrder into the `parser` (one table per Parse) and make vmodBit and resolveMask methods. When a keymap has more than 24 names, give unknown names a bit that resolves to "never matches" rather than 0, or ignore the entries that use them.

**Duplicate check:** #155/#156 (other xkb parse issues) and #38/#59 (keysym tables). None covers this.

---

## PROTO-7 (Low, bug + security): window/widget: on 32-bit a compositor's delete_surrounding_text length overflows and panics TextField/TextArea/CodeEditor

**Where:** platform/wayland/textinput.go:70 reads `before_length`/`after_length` as uint32. window/ime_linux.go:37 converts them with `int(...)`. widget/editor.go:908 computes `min(len(ed.text), b+e.DeleteAfter)`, and widget/codeeditor.go:1906 computes `c.clampOff(b+e.DeleteAfter)`.

**What is wrong:** On GOARCH=386/arm, `b + DeleteAfter` overflows when DeleteAfter is near MaxInt32 and the caret is past 0. The result is negative. The editor then indexes `ed.text[to]` with a negative `to` (editor.go:911-912). In CodeEditor, `clampOff` makes `to` = 0 < `from`, and `buffer.Delete(from, to)` panics. A value of 0x80000000 or more converts to a negative int. This is the 32-bit form of the input that #142 fixed; #142 handled only the caret at the end.

**How to trigger:** A compositor or input method sends zwp_text_input_v3.delete_surrounding_text(0, 0x7fffffff) followed by done while a text field has focus with the caret after the first byte. linux/386 and linux/arm are cross-built targets (#53).

**Impact:** The process crashes from an unrecovered panic in event handling. amd64 is unaffected (checked: same tests pass).

**Evidence** (widget/zz_b4_proto_test.go):
```
$ go test -count=1 -run TestB4Proto ./widget
ok  	git.radon.win/radon/radui-go/widget	0.008s
$ GOARCH=386 go test -count=1 -run TestB4Proto -v ./widget
=== RUN   TestB4ProtoIMEDeleteAfterHuge
--- FAIL: TestB4ProtoIMEDeleteAfterHuge (0.01s)
panic: runtime error: index out of range [-2147483646]
	/root/w/wt-proto/widget/editor.go:912
	/root/w/wt-proto/widget/textinput.go:759
$ GOARCH=386 go test -count=1 -run TestB4ProtoCodeEditor -v ./widget
panic: buffer: edit out of range
radlib-go/text/buffer.(*Buffer).edit(0xb91c8c0, 0x1, 0xffffffff, ...)
	/root/w/wt-proto/widget/codeeditor.go:743
```

**Suggested fix:** Clamp at the source: in window/ime_linux.go use `int(min(st.DeleteBefore, 1<<30))` (or clamp to the surrounding-text length the window sent). In the widgets, compute `to` as `b + min(e.DeleteAfter, len-b)` so the sum cannot overflow.

**Duplicate check:** #142 (closed, same code, different input: caret at the end, no overflow). Hunt-3 PROTO listed this only as an unconfirmed note.

---

## Checked, not findings

- **New readNow / DispatchTimeout(0) (conn.go:321-351, 426-438):** EINTR is retried, EAGAIN maps to errNothing, and EOF is still reported. Wake interaction is correct: the flag is cleared before the read, so a Wake that comes later stays pending. A past deadline left by Wake is reset by the next Dispatch or DispatchTimeout(>0).
- **registerServer callers (data.go:147-153, 397-403):** a short event no longer registers id 0, and a refused id fails the connection.
- **ReadKeymap (input.go:374-400):** pread loop handles EINTR, shrink and a negative st.Size. The fd is closed on every path.
- **Unchanged since hunt 3:** internal/x11, internal/ibus, internal/peercred, internal/wltest, staging. I spot-checked the staging/ext/textinput/output/xdg decoders; all use the bounds-checked Decoder. xkb/compose holds only a README.
- **Minor, already noted in hunt 3 and still present:** fds are leaked only on already-fatal paths (MSG_CTRUNC; keymap/send events that are short after the fd was taken, data.go:72-75, input.go:310-312). Not counted.
- The FuzzParse run (30 s) made almost no progress on the loaded machine (10 execs), so this hunt has no fuzz evidence.
