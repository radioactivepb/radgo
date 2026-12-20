# v2-347-fontconfig-settings notes (engineer-senior Opus 5.5)
worktree /root/work/wt-v2-347-fontconfig-settings
- moved sketch to font/fontconfig (git mv), fontset sketch import updated
- plan: fontconfig parser (generic pattern map: family lang weight slant + rendering props), Load/includes/XDG, Rendering, Desktop (KDE kdeglobals file, GNOME via portal ReadOne over sys/dbus), sysfont Preferred + SansSerif/Monospace follow user, Dirs adds <dir>, Scan drops Rejected
- c1 committed fontconfig pkg; next sysfont
- c2 sysfont committed; next: apicompat, full build, push, issue comment
- pushed 16abdca668806f66be10a1cecb85d37f23a79360, issue comment posted; worktree removed
## review-2 fixes (2026-12-17), worktree /root/work/wt-v2-347-fontconfig-settings branch v2-347-fix -> push to v2-347-fontconfig-settings
- env: source /root/work/v21-347fix-env.sh
- plan: string cap 1KiB + byte work budget + foldKey dedupe; dir dedupe + file identity + total dir-entry budget; element cap + Skipped cap; glob caps; sysfont doc first-call cost
- code + tests done; next gates + commit
- pushed fa6241d (review-2 fixes), issue comment posted, worktree removed
