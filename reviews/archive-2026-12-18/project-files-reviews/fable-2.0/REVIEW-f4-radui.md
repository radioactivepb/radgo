# Review: radui-go fix/f4-radui (#205-#210)

- **Reviewer:** engineer-reviewer, Fable 5.2 (author: engineer-senior, Opus 5.5). 2026-12-17.
- **Reviewed:** origin/fix/f4-radui 94434f3 against origin/v2 a5f43427 (one commit, 13 files, +347/-16), full diff read from the repo in a detached worktree (removed afterwards).

## Verdict: Changes required (one small item)

All six fixes close their bugs and nothing regressed. One gate fails: the API check reports two breaks that are not in the allowlist.

## Blocker

**B1. `api-breaks.txt` (no line for it); cause `platform/wayland/textinput.go:14-15`.** The #208 swap is correct, but apicompat counts a changed constant value as a break:

```
$ go run ./internal/apicompat -dir <worktree> -old origin/v2 -new HEAD     (from /root/work/radlib-go)
git.radon.win/radon/radui-go/v2/platform/wayland
  BREAK  ContentHintHidden    const-value: constant value changed: 128 -> 64
  BREAK  ContentHintSensitive const-value: constant value changed: 64 -> 128
summary: 2 failing, 0 allowed
```

Issue #208 called the swap "no API change"; the tool disagrees, and `api-breaks.txt` says it "must report 0 failing before a release is tagged". Fix: add two lines to `api-breaks.txt` (`platform/wayland: ContentHintHidden: ...` and `ContentHintSensitive: ...`, v2.0.0, reason #208, values now match text-input-unstable-v3), and re-run the command above to confirm the wording is accepted. No code change needed. The lead may instead waive this, since the old values were simply wrong.

## Should fix (not blocking, both older than this branch)

- **S1. `platform/wayland/xkb/xkb.go:189` and `:263`: the #207 defect has two siblings.** `type.field = value;` in `xkb_types` and `key.field = value;` in `xkb_symbols` are still read as blocks. Probe (scratch test, deleted): `type.modifiers = None;` before the first type makes `Parse` fail with "keymap has no keycodes or symbols"; `key.type = "T3";` or `key.repeat = True;` drops the next key (Mod3+q gives 0 instead of '@'). `indicator.*` defaults are fine. libxkbcommon's serializer, which compositors use, writes only the `interpret.*` defaults, so this needs a hand-written keymap. Fix: the same `p.peekAt(1) != "."` guard in both places. File as a new issue.
- **S2. `platform/wayland/staging/staging.go:301,363,372`: a refused request that carries a new id leaks the id.** `NewChild` allocates the id before `Send`; when `send` refuses an over-long session id or toplevel name, the compositor never sees that id, and the next object created gets an id the server rejects (ids must have no gaps), which ends the connection. Before this branch the same call ended the connection at once, so it is no regression, and nothing in radui uses these bindings. Fix: forget the id when `Send` fails, or check the length before `NewChild`.

## What was checked

| Issue | Result |
|---|---|
| #205 | `Conn.send` refuses over 4096 bytes, so every request is covered, not only title, app id and mime. All string arguments listed (`data.go` Offer/Accept/Receive, `textinput.go` SetSurroundingText, `xdg.go`, `core.go` bind, `staging`); no request encodes an array. SetTitle/SetAppID cut to 4083 bytes on a UTF-8 boundary (4083 + 13 = 4096, as GTK). `window/clipboard_linux.go:86,111` and `dnd_linux.go:130` ignore Offer's error, so the type is skipped, as DECISIONS says. Surrounding text (4000-byte clamp) still fits. A refused request writes nothing (size checked before the write). |
| #206 | `timeBefore` used at all three compares named in the issue; no other server-time compare found in `internal/x11` or `window/x11*`. |
| #207 | Fixed for `interpret.*`. Siblings: S1. |
| #208 | Checked against `protocols/unstable/text-input/text-input-unstable-v3.xml` in the wayland-protocols crate 0.32.5 (crates.io): `hidden_text` 0x40, `sensitive_data` 0x80, `multiline` 0x200, purpose `normal` 0. Values in the branch match. |
| #209 | Every `flatten` caller sets the count afterwards (NewTree directly; Refresh and Attached through `List.SetCount`). |
| #210 | Nested move from focus-out wins and the outer move stops; nested move from focus-in skips the reveal. One widget focused in both cases. |

- **Tests:** `go build ./...`, `go vet ./...`, `go test -count=1 ./...` all pass on linux/amd64 (real container; widget 83 s as before, the rest under 20 s). The five new tests pass under `-race` and each takes 0.00 s. With the eight source files put back to origin/v2 they fail (four fail, the Wayland one does not build), so they do test the fixes.
- **Rules:** no new dependency, no cgo, `go.mod` untouched.
- **DECISIONS.md:** the five new lines match the code and what I verified.
- **Not verified:** no Wayland compositor or X server run (trace and unit tests only, as the engineer also states); Windows and macOS not run (no change touches them).

## Next

engineer-senior: add the two allowlist lines (B1), then back to the reviewer or straight to the lead. Lead: file S1 and S2 as issues.
