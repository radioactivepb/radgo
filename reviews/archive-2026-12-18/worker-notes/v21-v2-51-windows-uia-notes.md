# v2-51-windows-uia notes (engineer-senior Opus 5.5, 2026-12-17)
- worktree /root/work/wt-v2-51-windows-uia, branch v2-51-windows-uia off origin/v2 811d39c
- design: a11y/UIA_DESIGN.md (slices 1-10). v2 has slice 2 (COM core). Slices 1,3 on desk/uia-1-hook, desk/uia-3-win (not merged, sit on top of win-dnd/popups #49/#52 -> do NOT merge those; cherry-pick UIA commits only)
- UIA commits to cherry-pick: c5814af 8fe1c22 01ac506 2ab09b9 397d150 1080ddd 299ae2d b2c89fc
- gate A0 never run by Josh.
- pushed 44d2980-ish: cherry-picks + adapter (slices 4-8) commit; next: docs, review pass, issue comment
- DONE: head c41c665 pushed; issue comment 10674 with real-machine checks; worktree removed
