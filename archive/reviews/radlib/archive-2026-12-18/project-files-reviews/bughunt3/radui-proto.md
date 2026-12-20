# Bug hunt 3: radui-go PROTO area (wire protocols and IPC parsing)

Base: radui-go main 6da7588 (reference clone ~/work/radui-go, untouched). Repro tests are in ~/work/w-proto:
`platform/wayland/zz_proto_test.go`, `platform/wayland/xkb/zz_proto_test.go`, `platform/wayland/xkb/zz_mem_test.go`.
Env for every command: `GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod`, toolchain go1.26.12.

What I covered: internal/x11 (conn, wire, proto, selection, xinput, randr, xdnd, auth, display, fd_unix), internal/ibus (client, address, text), internal/peercred, platform/wayland (wire, conn, core, input, data, xdg, textinput, output, shmimage) and platform/wayland/xkb (Parse, Lookup). I checked each against the existing-issues list. I ran the fuzzer: `go test -run '^$' -fuzz '^FuzzParse$' -fuzztime=60s -fuzzminimizetime=1x ./platform/wayland/xkb`. It made 1.06M execs with no crash. The fuzzer cannot see PROTO-3 (memory) or PROTO-4 (32-bit only).

Summary

| ID | Sev | Labels | Title |
|---|---|---|---|
| PROTO-1 | Medium | bug | platform/wayland: DispatchTimeout(0) never reads the socket, so PollTimeout(0) gets no Wayland events |
| PROTO-2 | Medium | bug, security | platform/wayland: ReadKeymap maps the compositor's claimed size; a size past the end of the file kills the process with SIGBUS |
| PROTO-3 | Medium | bug, security | platform/wayland/xkb: a group index in the keymap text sizes slices; a 150-byte keymap costs 4 GiB RSS, and a larger index means OOM |
| PROTO-4 | Low | bug | platform/wayland/xkb: Lookup panics on 32-bit when the compositor's group is 2^31 or more |
| PROTO-5 | Low | bug, security | platform/wayland: server-supplied object ids are trusted (new_id overwrites live client objects; delete_id frees live ids) |

---

## PROTO-1 (Medium, bug): platform/wayland: DispatchTimeout(0) never reads the socket, so PollTimeout(0) gets no Wayland events

**Where:** platform/wayland/conn.go:529-547 (`DispatchTimeout`). It is reached from window/wayland_linux.go:203-221 (`wlBackend.wait`) and window/window.go:146-158 (`App.PollTimeout`).

**What is wrong:** For `timeout == 0`, DispatchTimeout sets the read deadline to `time.Unix(1, 0)`, a time already in the past, and then calls `ReadMsgUnix`. Go's poller checks the deadline before it tries the syscall (`internal/poll` `prepareRead` returns `ErrDeadlineExceeded` at once). So the read never happens, even when bytes are waiting. DispatchTimeout returns `(false, nil)` and nothing is dispatched. Its doc says "A zero timeout only handles what is already readable", but in practice it handles nothing.

**How to trigger:**
- On the Wayland backend, call `app.PollTimeout(0)`, as a game loop or any non-blocking pump would.
- `PollTimeout` also uses `wait(0)` whenever events are already queued or a frame is due (window.go:155-158).
- `widget.Run` passes 0 whenever `Root.Deadline()` returns 0: the root is dirty and no frame is pending, popup work is waiting, or a timer is due (widget/root.go:1196).

**Impact:** An app that polls with timeout 0 on Wayland gets no input, configure, close or frame events at all. It spins at 100% CPU and looks frozen. The X11 backend handles `Wait(0)` correctly (it drains the packet channel), so the two backends behave differently. In widget.Run each such poll that should pick up ready events is lost; the next blocking poll catches up.

**Evidence** (test `TestProtoDispatchTimeoutZeroReadsPending`: an event is written to the socket and allowed to arrive, then DispatchTimeout(0) is called 5 times):
```
$ go test -count=1 -run TestProtoDispatchTimeoutZero -v ./platform/wayland/
=== RUN   TestProtoDispatchTimeoutZeroReadsPending
    zz_proto_test.go:29: DispatchTimeout(0) #0 = false, <nil>; callbacks=0
    ... (#1..#4 identical)
    zz_proto_test.go:32: event already readable was never dispatched by DispatchTimeout(0)
--- FAIL: TestProtoDispatchTimeoutZeroReadsPending (0.06s)
```

**Suggested fix:** For a zero timeout, do a real non-blocking read. One way is `uc.SyscallConn().Read` with a callback that calls `recvmsg(MSG_DONTWAIT)` and returns true, treating EAGAIN as "nothing". The other is a `poll(fd, 0)` check before the read. Do not use a past deadline.

---

## PROTO-2 (Medium, bug + security): platform/wayland: ReadKeymap maps the compositor's claimed size; a size past the end of the file kills the process with SIGBUS

**Where:** platform/wayland/input.go:371-388 (`ReadKeymap`). It is called from window/wayland_linux.go:750 on every wl_keyboard.keymap event.

**What is wrong:** `size` comes from the wl_keyboard.keymap event. It is checked only against `0 < size <= 64 MiB` and then passed to `syscall.Mmap`. The function never runs `fstat` on the fd to check that the file is at least `size` bytes long. mmap of a range past the end of a file succeeds, but touching those pages raises SIGBUS. The trailing-NUL scan `b[n-1]` reads the last page first. In Go, a SIGBUS in ordinary code is a fatal `unexpected fault address` that cannot be recovered.

**How to trigger:** A compositor, or anything that can truncate the shared memfd, sends a keymap fd whose file is shorter than `size`. This can be a buggy compositor or a hostile one (nested or test compositor). It also happens if the memfd is shrunk after sending (it is not sealed).

**Impact:** The whole app process crashes the moment a keyboard is announced or the layout changes. There is no error path.

**Evidence** (test `TestProtoReadKeymapSizeBeyondFile`: a 14-byte file with size claimed as 1 MiB):
```
$ go test -count=1 -run TestProtoReadKeymapSizeBeyondFile -v ./platform/wayland/
=== RUN   TestProtoReadKeymapSizeBeyondFile
unexpected fault address 0x7f2ca449afff
fatal error: fault
[signal SIGBUS: bus error code=0x2 addr=0x7f2ca449afff pc=0x551115]
git.radon.win/radon/radui-go/platform/wayland.ReadKeymap(...)
	/root/work/w-proto/platform/wayland/input.go:382 +0x235
```

**Suggested fix:** `syscall.Fstat(fd)` and refuse (or clamp to `st.Size`) when `st.Size < size`. Reading with `pread` into a heap buffer of `min(size, st.Size)` bytes would also avoid SIGBUS from a later truncation.

---

## PROTO-3 (Medium, bug + security): platform/wayland/xkb: a group index in the keymap text sizes slices; a 150-byte keymap costs 4 GiB RSS, and a larger index means OOM

**Where:** platform/wayland/xkb/xkb.go:641-653 (`keyBody`: `setGroup`/`setType` grow `k.groups`/`k.typeNames` up to the index) and xkb.go:706-713 (`parseGroup` accepts any `strconv.Atoi` value). xkb.go:319 then runs `make([]*keyType, len(k.groups))`.

**What is wrong:** `symbols[GroupN]` and `type[GroupN]` accept any N. Each one appends N empty entries, one at a time, to the key's slices, so allocation and CPU grow linearly with N. Real XKB allows at most 4 groups (libxkbcommon refuses a group index above 4).

**How to trigger:** A compositor sends a keymap containing `key <A> { symbols[Group2000000000] = [ a ] };`. The keymap is passed straight from `ReadKeymap` to `xkb.Parse` (window/wayland_linux.go:754).

**Impact:** Memory and CPU exhaustion in the client. N=2e7 costs 16 s and 4 GiB peak RSS, and N=2e9 (about 48 GiB of slices) means OOM-kill.

**Evidence** (test `TestProtoParseHugeGroupIndex`, keymap `xkb_keymap { xkb_keycodes { <A> = 38; }; xkb_symbols { key <A> { symbols[Group20000000] = [ a ], type[Group20000001] = "X" }; }; };`):
```
$ go test -c -o /tmp/xkbproto.test ./platform/wayland/xkb && /tmp/xkbproto.test -test.run TestProtoParseHugeGroupIndex -test.v
    zz_proto_test.go:21: err=<nil> km=true, TotalAlloc grew by 15174 MiB
--- PASS: TestProtoParseHugeGroupIndex (16.64s)
peak RSS (getrusage ru_maxrss of the child): 4081 MiB
```

**Suggested fix:** In `parseGroup`, refuse or ignore indexes above 4, which is XKB's maximum (XkbNumKbdGroups). For safety, bound `parseLevel` the same way (to 8 or 64).

---

## PROTO-4 (Low, bug): platform/wayland/xkb: Lookup panics on 32-bit when the compositor's group is 2^31 or more

**Where:** platform/wayland/xkb/xkb.go:111: `g := int(group) % len(kk.groups)`. The group comes unchanged from wl_keyboard.modifiers (window/wayland_linux.go:781, then Lookup at :842/:849/:897).

**What is wrong:** On 32-bit platforms, `int(uint32)` above MaxInt32 is negative, so `%` gives a negative index. linux/386 and linux/arm are cross-built targets (#53).

**How to trigger:** A compositor sends `group = 0x80000000`, and a key with 3 groups is pressed.

**Impact:** An index-out-of-range panic on the dispatch goroutine crashes the app.

**Evidence:**
```
$ GOARCH=386 go test -count=1 -run TestProtoLookupHugeGroup -v ./platform/wayland/xkb
--- FAIL: TestProtoLookupHugeGroup (0.00s)
panic: runtime error: index out of range [-2] [recovered, repanicked]
git.radon.win/radon/radui-go/platform/wayland/xkb.(*Keymap).Lookup(0xc08a240, 0x1e, 0x80000000, 0x0)
$ go test -count=1 -run TestProtoLookupHugeGroup -v ./platform/wayland/xkb   # amd64
    zz_proto_test.go:12: sym=0x63
--- PASS
```

**Suggested fix:** `g := int(group % uint32(len(kk.groups)))`.

---

## PROTO-5 (Low, bug + security): platform/wayland: server-supplied object ids are trusted (new_id overwrites live client objects; delete_id frees live ids)

**Where:**
- platform/wayland/data.go:147 and :391 call `registerServer(m.Uint(), ...)`. conn.go:401-405 then stores the object with no checks: the id is not checked to be in the server range (`>= serverIDBase`), not checked to be free, and not checked to be non-zero after a short read.
- conn.go:416-421 (`forget`, from wl_display.delete_id at core.go:35-36) deletes and recycles any id, including that of a live object that was never destroyed.

**What is wrong:** libwayland refuses a server new_id outside the server range or already in use, and ignores delete_id for a live proxy. Here:
- A data_offer event naming id 1 replaces wl_display in the object map. After that, wl_display.error and delete_id events go to a DataOffer: protocol errors are no longer reported and ids are never freed.
- A delete_id for a live object returns its id to the free list, so the next Register gives the same id to a second object. Requests on the old object then act on the new one.

**How to trigger:** A buggy or hostile compositor. This needs no race.

**Impact:** Confused object routing and silently swallowed protocol errors. No memory unsafety.

**Evidence** (test `TestProtoServerNewIDClobbersDisplay`: data_offer with new_id 1, then a wl_display.error):
```
$ go test -count=1 -run TestProtoServerNewID -v ./platform/wayland/
    zz_proto_test.go:74: dispatched=true err=wayland: event 0 on object 1: wayland: string not NUL-terminated; object 1 is now *wayland.DataOffer
    zz_proto_test.go:77: server new_id 1 replaced wl_display; its error event was not reported as a ProtocolError
--- FAIL: TestProtoServerNewIDClobbersDisplay (0.05s)
```

**Suggested fix:**
- In `registerServer`, fail the connection when `id < serverIDBase` or `c.objects[id] != nil`.
- In `forget`, free the id only when the entry is a `zombie`.

---

## Checked and found sound (not findings)

- **x11 packet framing** (`packetLen` caps packets at 64 MiB). GetProperty, GetKeyboardMapping, GetModifierMapping, QueryDevice/parseClasses, DecodeDeviceEvent (valuator mask capped), RandR parsers, parseAtomName and parseSetup are all bounds-checked, with uint64 arithmetic where 32-bit overflow could happen.
- **x11 selections:** INCR in both directions is bounded by MaxSelection, Limit and maxOutgoing. Requestors that are our own windows or a root window are refused (the #69 fix also covers the app's own toplevels). `take` stops at MaxSelection.
- **x11 sendFD:** handles partial writes and fails the connection. widenSeq and the syncMark ordering are correct.
- **ibus:** the inbox, pending and queue limits, MaxMessage, MaxText, the reply/serial matching race (match waits for the writer), sender checks on the session bus, peer uid check, address-file reading (O_NONBLOCK, regular files only, 16 KiB cap) and object-path validation are all correct. Files attached to messages are closed. I found no reader/writer deadlock that outlives the call timeout, because fail() closes the connection and unblocks the writer.
- **peercred:** fails closed on error.
- **wayland Decoder.Array/String:** bounds are checked before rounding, so there is no 32-bit overflow.
- **Zombies:** they take fds for client-created objects.

## Notes, not counted

- **Partial writes:** wayland `Conn.send` (conn.go:443-449) returns "short write" on a partial `WriteMsgUnix` but neither finishes the message nor marks the Conn broken. Under default socket buffers, Linux unix stream sockets send a message of 64 KiB or less in one skb (all or nothing), so I could not trigger it. It is worth matching x11's sendFD if it is ever touched.
- **fd leaks on dead connections:** in wayland `Conn.read`, fds that arrived in a message with MSG_CTRUNC, or one whose control message fails to parse, are not closed. Keyboard.Dispatch also leaks the keymap fd when `size` is missing from a short event. In both cases the connection is already dead.
- **IME counts on 32-bit:** text-input-v3 `DeleteBefore`/`DeleteAfter` are uint32 and are converted with `int()` in window/ime_linux.go:37, so on 32-bit a hostile value becomes negative. Whether that misbehaves depends on the widget consumer (WIDGET/TEXT area).

Model: Claude Opus 5.5 (claude-opus-5-5).
