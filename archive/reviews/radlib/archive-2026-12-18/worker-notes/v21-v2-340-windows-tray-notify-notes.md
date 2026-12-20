# notes v2-340-windows-tray-notify (#340)
worktree /root/work/wt-v2-340-windows-tray-notify, off origin/v2 08698be
Plan: win32 additions (NotifyIconData, menus, icons) -> internal/winshell (thread+hidden window, icon pixels) -> sys/tray windows backend (core logic platform-neutral w/ fake api) -> sys/notify balloon backend -> docs/DECISIONS -> issue comment (W6 + real-machine list).
Decisions: hWnd+uID not GUID; hidden top-level window (message-only windows miss TaskbarCreated broadcast); TPM_RETURNCMD menus built at popup time from copies, ids monotonic (#339); balloon only, WinRT toast left for later.
- tray slice committed
- notify slice committed; next: gates, push, issue comment
- pushed c593b4c, issue comment 10640, worktree removed. DONE except WinRT toasts.
