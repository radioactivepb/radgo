# notes v2-49 / v2-52 (engineer-senior Opus 5.5, 2026-12-17)
Plan: prior work exists on origin/desk/win-popups-2 (71bf642, #49, reviewed approve-with-nits) and desk/win-dnd (dad7525: #49+#50 IME+#52).
- v2-49: worktree /root/work/wt-v2-49-windows-popups off origin/v2, merge origin/desk/win-popups-2, rewrite imports /v2, fix conflicts.
- v2-52: off origin/v2, cherry-pick dnd commits 711a00f 391457a d0e1779 7312b88 (skip IME #50).
- v2-49 pushed 04d0c53 (merge popups-2 + WM_ACTIVATE dismissal). gates ok. next: v2-52
- v2-52 pushed 5158a17. combined merge with v2-49 vets/tests ok (conflicts: docs + winWindow fields + winapp wrappers). next: issue comments, cleanup
- issue comments posted on #49 #52; worktrees removed. DONE
