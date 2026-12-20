# Bug hunt 4 - TGA (text, gfx, a11y, apps/notes, desktop-smoke)

Model: Claude Sonnet 5.5. Base main 812973c. No new findings.

## Hunt-3 verification
Ran the hunt-3 repros (apps/notes/zz_hunt_test.go, a11y/zz_hunt_linux_test.go) against main:
- #166 TGA-1 (Rename overwrites case-variant): HOLDS. Rename a.md -> "A" with A.md present returns "A.md already exists"; A.md still "BIG". store.go:295 now requires os.SameFile for case-only changes.
- #167 TGA-2 (Rename drops after last dot): HOLDS. "Meeting 2024.05.md" kept whole (store.go:278, only a trailing .md is stripped).
- #169 TGA-4 (Move into same folder): HOLDS. Move x.md -> "" returns "x.md" (store.go:315).
- #170 TGA-5 (save replaces symlink): HOLDS by code read (store.go:158 EvalSymlinks when Lstat is a link; dangling link falls back to old behaviour, acceptable).
- #168 TGA-3 open, not re-filed.

## Hunt
Changed since hunt 3 (a11y XStart/eventText/textChange block compare, notes store) read line by line.
- textChange: 20000 random pairs (invalid UTF-8, multibyte, 3000-byte texts crossing the 4096 block path): at/del/ins always rebuild the new text. Repro: a11y TestB4TextChangeFuzz.
- Partial X (XStart/X length/Start combos, incl. XStart<0, > End, empty X, b out of range) through charBox/offsetAt: no panic. TestB4PartialXPanics.
- eventText cuts at a rune boundary (index n < len guaranteed).
- notes store: abs() rejects traversal; Create/Move/Rename/Restore all go through unique()/abs(); Move into own subfolder blocked; no issue found.
- text/, gfx/, pdfcanvas, desktop-smoke: unchanged since hunt 3 (git diff --stat empty), hunt-3 fuzzing stands; not re-audited.
- Not findings: AT-SPI still offers Text/EditableText for RolePassword (a11y.go:123 documents "never exposed"; widget supplies bullets); Index.Set/Remove ordering is only used from the UI goroutine.

Repro tests: /mnt/project-files/reviews/bughunt4-radui/repro-tests/a11y/zz_b4_tga_test.go (both pass).
