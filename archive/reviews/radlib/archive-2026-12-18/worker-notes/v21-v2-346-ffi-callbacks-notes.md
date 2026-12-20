# v2-346-ffi-callbacks notes
- worktree /root/work/wt-v2-346-ffi-callbacks, branch v2-346-ffi-callbacks off origin/v2 08698be
- Issue decision: option (a) hand-off (no runtime internals). Josh 2026-12-16.
- Plan: CALLBACKS.md design; slots table (CALL trick amd64, MOVD R30,R12;BL arm64), C-stack request, Treiber queue,
  futex (linux) / __ulock (darwin); dispatcher goroutine; goroutine per call; panics recovered -> Callback.Err.
- 386: unsupported error (no live 386 loader here, cdecl st0/callee-pop wrinkles). arm64: no qemu here -> vet only.
- Windows: no ffi backend; doc syscall.NewCallback limits.
- DONE: pushed 0d19448, issue comment posted, worktree removed
