# Bug hunt findings: sys/ and app/ (worktree ~/work/wt-2, main @ 25ea1cab)

Tests are in `zz_bughunt_test.go` in each package directory of ~/work/wt-2.

### sys/keyring accepts method replies from any bus peer (reply spoofing)
- Package/file:line: sys/keyring/keyring.go:331-338 (read(), MethodReturn/Error case)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: Keyring runs its own reader on a raw dbus.Conn and hands a MethodReturn/Error to the pending call purely by ReplySerial, never checking m.Sender. Serials are sequential, and the stock session-bus policy (the same `<allow send_destination="*">` the test bus uses) delivers unrequested replies, so any other client on the session bus can answer the keyring's calls first: forge SearchItems/GetSecret results (attacker-chosen passwords in a plain session), or forge the OpenSession reply with its own DH public key and session path, making secrets sent by Set encrypted under a key the attacker knows. The package already defends prompt Completed signals by checking k.owner, and sys/dbus.Client checks reply senders (Client.from) for exactly this reason; keyring does neither for replies.
- Repro (sys/keyring/zz_bughunt_test.go, TestBughuntUnrequestedReply): fake service set silent for `ifCollection+".SearchItems"`; kr.Search runs; a second connection `evil` sends `evil.ReplyValues(&dbus.Message{Serial: s, Sender: kr.bus.Name}, "ao", []string{"/forged"})` for the pending serial.
  `go test -count=1 -run TestBughuntUnrequestedReply -v ./sys/keyring`
  ```
  zz_bughunt_test.go:86: pending serials [6]
  zz_bughunt_test.go:89: send forged reply: <nil>
  zz_bughunt_test.go:93: Search returned <nil>
  zz_bughunt_test.go:95: forged reply from another peer accepted
  --- FAIL: TestBughuntUnrequestedReply
  ```
  (The service never answered SearchItems; the only reply Search saw was the forged one.)
- Suggested fix: resolve the service's unique name (GetNameOwner) before OpenSession and accept a reply only when m.Sender is that owner (or org.freedesktop.DBus for calls to the bus / bus errors), as dbus.Client.from does; or build Keyring on dbus.Client.

### sys/keyring leaks every file descriptor another bus peer sends it
- Package/file:line: sys/keyring/keyring.go:320-358 (read())
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: read() drops method calls, unmatched signals, unrequested replies and (when no channel waits) replies without closing m.Files. Conn.Read turns every SCM_RIGHTS descriptor into an *os.File, so any peer on the session bus can send unicast messages carrying up to 253 descriptors each to the keyring's unique name and exhaust the process's descriptor table (they are only reclaimed if the GC finalizes the *os.File, which needs GC pressure). dbus.Client closes the files of every message it hands to no one; Keyring does not.
- Repro (TestBughuntFDLeak): a second connection sends 50 no-reply method calls with signature "h" carrying /dev/null to kr.bus.Name.
  `go test -count=1 -run TestBughuntFDLeak -v ./sys/keyring`
  ```
  zz_bughunt_test.go:58: keyring leaked 50 descriptors sent by another peer (before 12, after 62)
  --- FAIL: TestBughuntFDLeak
  ```
- Suggested fix: in read(), close m.Files for every message not handed to a waiter (default case, method calls, non-Completed signals, Completed from the wrong sender, replies with no waiter), and close Files of replies in call() after Values (keyring never uses h values).

### sys/fswatch (inotify): a second path to a watched inode hijacks the first path's watch
- Package/file:line: sys/fswatch/inotify_linux.go:40-70 (add, remove)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: inotify_add_watch returns the existing watch descriptor when the inode is already watched. add() then overwrites in.wd[wd] with the new path while in.path keeps both paths mapped to the same wd. Events are reported only under the last path added, and Remove of either path deletes the kernel watch for both, so the other path, still "added", silently stops reporting (its own later Remove gets EINVAL, which is ignored). Happens with a symlink to a watched folder, a bind mount, or the same folder added once relative and once absolute.
- Repro (sys/fswatch/zz_bughunt_test.go, TestBughuntSameInodeTwoPaths): Add(dir); Add(symlink to dir); Remove(symlink); write dir/f; no event arrives.
  `go test -count=1 -run TestBughuntSameInodeTwoPaths -v ./sys/fswatch`
  ```
  zz_bughunt_test.go:43: /tmp/.../001/d is still added but no longer reports anything after Remove(/tmp/.../001/link)
  --- FAIL: TestBughuntSameInodeTwoPaths (2.01s)
  ```
- Suggested fix: keep a set of paths (and a reference count) per wd; report events under each path, and call inotify_rm_watch only when the last path for the wd is removed.

### sys/dbus: Client.RequestName and Client.NameHasOwner panic on an empty reply
- Package/file:line: sys/dbus/client.go:738 (RequestName `vs[0]`), 754 (NameHasOwner `vs[0]`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: both index vs[0] without checking len(vs). A method return with an empty body (signature "") from the bus panics the caller with index out of range. Only the bus itself can answer these calls (Client.from), so this needs a broken or hostile bus (or a peer-to-peer Conn), but every other helper (GetProperty, GetAllProperties, idle, power after M1) checks the length.
- Repro (sys/dbus/zz_bughunt_test.go, TestBughuntRequestNameEmptyReply, uses the package's pipeClient): the peer answers the call with an empty MethodReturn carrying sender org.freedesktop.DBus.
  `go test -count=1 -run TestBughuntRequestNameEmptyReply -v ./sys/dbus`
  ```
  zz_bughunt_test.go:29: RequestName panicked on an empty reply: runtime error: index out of range [0] with length 0
  zz_bughunt_test.go:29: NameHasOwner panicked on an empty reply: runtime error: index out of range [0] with length 0
  ```
- Suggested fix: `if len(vs) != 1 { return 0, errors.New("dbus: bad RequestName reply") }` (and the same for NameHasOwner).

### sys/autostart: App.ID is not checked, so ".." in it writes (and Disable removes) files outside the autostart folder
- Package/file:line: sys/autostart/xdg.go:23-25 (userPath), 28-56 (Enable), 95-111 (Disable); launchd_darwin.go:21-28 (agentPath)
- Severity: low
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: the ID is joined straight into `~/.config/autostart/<id>.desktop` (and `~/Library/LaunchAgents/<id>.plist`), so an ID with separators or ".." writes a desktop entry (or launchd plist) anywhere the user can write, and Disable(id) deletes `<anything>.desktop`. sys/assoc rejects the same kind of ID (assoc.checkID) and app/pack rejects it (validID, "a separator in either would put files outside the package"); autostart has no such check. It matters when the ID comes from configuration or another program rather than a constant.
- Repro (sys/autostart/zz_bughunt_test.go, TestBughuntIDTraversal): XDG_CONFIG_HOME=$tmp/config; `Enable(ctx, App{ID: "../../escaped", Exec: []string{"/bin/true"}})`.
  `go test -count=1 -run TestBughuntIDTraversal -v ./sys/autostart`
  ```
  zz_bughunt_test.go:25: Enable wrote /tmp/TestBughuntIDTraversal3133193322/001/escaped.desktop, outside the autostart folder
  --- FAIL: TestBughuntIDTraversal (0.00s)
  ```
- Suggested fix: validate the ID in Enable, Disable and Enabled as assoc.checkID does (a desktop-file ID: no separators, not "." or "..").

## Notes (checked, not filed)
- sys/fswatch inotify: `in.f.Fd()` does not switch the descriptor to blocking mode (os.NewFile of an already non-blocking fd leaves f.nonblock false), so Close does not hang; verified with a test, then removed.
- sys/dbus Conn.readFields: a header with field 9 (UNIX_FDS) twice, or a malformed field after field 9, takes descriptors off the queue and drops them without closing (only the *os.File finalizer reclaims them). The connection is torn down on the malformed case anyway; low value, not filed.
- sys/dbus Client.Subscribe: if two Subscribes for the same well-known Sender race and the first one's AddMatch fails, the second keeps a follow count of 1 with no NameOwnerChanged match and no owner, so it never delivers. Needs a cancelled ctx at the exact moment; not filed.
- app/instance serve: the connection deadline (30 s) is set at accept, the reply wait is 25 s after the message is taken; a message the app takes late and answers in time can still be lost to the deadline. Marginal; not filed.
- app/build glob (Windows only): a pattern directly at a drive root ("C:\*.go") walks "C:" (the drive's current directory), not "C:\". Build-time, developer input; not filed.

## Coverage
- Read closely: sys/dbus (dbus.go, value.go, client.go, fd_unix.go), sys/keyring (keyring.go, items.go, crypto.go), sys/fswatch (fswatch.go, inotify_linux.go, poll.go, kqueue_bsd.go), app/update (update.go, install.go, version.go, target.go), sys/serial (serial.go, serial_unix.go, termios_linux.go, serial_windows.go), sys/autostart (xdg.go, launchd_darwin.go), app/instance, sys/ffi (ffi_linux.go, ffi_linux_amd64.go, ffi_linux_386.go, trampoline_linux_amd64.s).
- Skimmed: sys/fileop (run, one, copyFile, measure, uniqueName, helpers; the conflict/merge/aside machinery was not re-audited, it has had two bug hunts and several review rounds), app/pack (bundle.go, linux.go, universal.go), sys/portal (portal.go request/response, filechooser.go, globalshortcuts.go, settings.go, inhibit.go), sys/mpris/player.go, sys/tray/sni.go (menu interface), sys/notify (notify.go, freedesktop.go), sys/power/linux.go, sys/netmon/linux.go, sys/memfd, sys/dirs (EnsurePrivate, private_unix.go), sys/hotkey (hotkey.go, portal_unix.go), sys/assoc/xdg.go, app/build/glob.go.
- Not reached: sys/win32, sys/objc, sys/tray/status_darwin.go, sys/notify/darwin.go, sys/hotkey/carbon_darwin.go, sys/keyring/keychain_darwin.go, sys/ffi darwin backend and dynlink, sys/idle, sys/assoc darwin, sys/fswatch Windows file-id code, app/build (other than glob.go), app/pack runtime/squashfs path (fuzzed already).
