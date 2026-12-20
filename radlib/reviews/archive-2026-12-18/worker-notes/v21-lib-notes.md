# radlib 2.1 notes (engineer-senior, Opus 5.5)
Order: #341 -> #343 -> #342. Worktrees /root/work/wt-<n>.
## #341
- started: worktree wt-341 on v2-341-argon2-bcrypt
- merged origin/v2 (44d5046; NOTICE: crypto section renumbered 13, package map line added)
- added Example_passwordDatabase (kv), # Limits in both doc.go, DECISIONS line
- pushed 77b813d; gates pass (fmt, build, vet x4, test crypto+apicompat, 386, race, apicompat 0 failing)
## #343
- merged origin/v2 + docs (glob DESIGN follow-git, DESIGN statuses, PACKAGES.md, DECISIONS lead line) -> 952c92a, pushed; gates pass
- not done: gomarkdoc READMEs (tool not installed; precedent)
## #342
- bmp + icc.NewRGB committed da44b84, pushed, gates pass. ico moved in worktree (uncommitted) next; then tiff
- ico committed+pushed 25ec148; gates pass. next: tiff (DESIGN.md first), then README/PACKAGES rows for bmp/ico/tiff
- tiff + README/PACKAGES committed+pushed 069f57d; gates pass. TODO: #343 README sketch list still names storage/lru text/glob text/semver
## Final (2026-12-17)
- heads: 341 77b813d, 343 952c92a, 342 069f57d; all pushed, worktrees removed.
- risk: #342 and #343 both edit README "API sketches" list -> textual conflict when merging both into v2 (drop bmp/ico and lru/glob/semver).
- left: bmpsuite + browser oracle (bmp/ico), libtiff pics-3.8.0 (hosts blocked); gomarkdoc READMEs for new pkgs; review passes.
