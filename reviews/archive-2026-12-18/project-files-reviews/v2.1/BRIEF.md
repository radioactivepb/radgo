# 2.1 feature brief (shared by all 2.1 workers), 2026-12-17

- Repos: Forgejo git.radon.win/radon/radlib-go and radui-go; clones /root/work/radlib-go, /root/work/radui-go. Other workers use the same clones: ALWAYS make your own `git worktree add /root/work/wt-<branch> origin/v2 -b <branch>` (or off the named existing branch); remove it at the end. Never git stash, never force push, never rebase pushed branches (merge origin/v2 in instead).
- Git auth is a credential helper. Never put RADON_GIT_TOKEN in URLs, files, commits or logs. Forgejo API: header "Authorization: token $RADON_GIT_TOKEN"; issues at https://git.radon.win/api/v1/repos/radon/<repo>/issues/N. Fetch may reset when many workers fetch at once: retry.
- 2.0 is in smoke testing on branch v2 (frozen). 2.1 work is on feature branches off origin/v2, pushed, NOT merged (merge happens after the v2.0.0 tag).
- Read first: HANDOFF.md, DECISIONS.md, API.md (stability tiers, "Limits and budgets"), the issue and its comments.
- Rules: stdlib (+ radlib for radui) only; never duplicate Go stdlib; depth over breadth; new packages start Experimental unless the issue says otherwise; runnable examples for new API; untrusted input bounded per API.md; additive API only (apicompat vs origin/v2 shows additions, 0 failing); on backends that cannot do a feature return a documented "not supported" error, never a silent no-op. X11 is best effort (no X11-only features). Platforms: macOS arm64, Windows x86_64/arm64, Linux x86_64/arm64 Wayland.
- Env: GOTOOLCHAIN=go1.26.12 GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTMPDIR=$(mktemp -d). 8 workers share 4 cores: run tests only for packages you touch (go test -short ./pkg/...), -race and GOARCH=386 only on touched packages, vet for linux/amd64, linux/386, darwin/arm64, windows/amd64 on touched packages; full ./... build once before the final push.
- Commits: small, "Fixes #N" only when the issue is fully done, else "Part of #N". Trailer:
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_0128EypaMEJq7zPLyW9Qz1tt
- DECISIONS.md: one dated line per non-obvious choice ("2026-12-17, engineer-senior (Opus 5.5) on <branch>, #N: ...").
- Windows/macOS code can only be built and vetted here; write a short "real-machine check" list in a comment on the issue (it feeds a 2.1 smoke kit that covers only what changed).
- Running notes on local disk /root/work/v21-<branch>-notes.md (resume from them). If budget runs out, stop after a pushed commit.
- Final reply under 150 words: branch, head sha, done, left, real-machine checks, gates.
