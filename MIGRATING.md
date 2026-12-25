# Migrating from radlib-go and radui-go v2 to radgo

RadLib and RadUI moved into one repo and one Go module on Dec 20, 2026:

| Before | After |
|---|---|
| `git.radon.win/radon/radlib-go/v2/...` | `git.radon.win/radon/radgo/radlib/...` |
| `git.radon.win/radon/radui-go/v2/...` | `git.radon.win/radon/radgo/radui/...` |

The API is unchanged apart from the import paths. Every package keeps its name, its identifiers and its behaviour; only the module path in front of it changes. The old repos stay readable, but new releases come only from radgo.

Apps still on v0.5.x (import paths without `/v2`) have their own guide: [docs/upgrading-from-0.5.md](docs/upgrading-from-0.5.md). Moving on to 0.5, 0.6 and 0.7: [docs/upgrading-from-0.2.1.md](docs/upgrading-from-0.2.1.md), and from 0.6 to 1.0: [docs/upgrading-from-0.6.md](docs/upgrading-from-0.6.md).

## Versions

radgo restarted its version numbers in v0. The old minor lines carry on:

| radgo | RadLib and RadUI |
|---|---|
| 0.2.0 (no tag) | 2.0.0 |
| v0.2.1 (first radgo tag) | 2.0.1 |
| 0.3.x | 2.1.x |
| 0.4.x | 2.2.x |
| 0.5.x and later | none |

So an app on radlib-go v2.0.0 and radui-go v2.0.0 moves to radgo v0.2.1, which is 2.0.0 plus the 2.0.1 bug fixes. One version now covers both libraries; there is no separate RadUI pin to keep in step with RadLib.

## Steps

Run these from your app's module root.

1. Drop the old modules from go.mod first:

   ```
   go mod edit -droprequire=git.radon.win/radon/radlib-go/v2 -droprequire=git.radon.win/radon/radui-go/v2
   ```

   If go.mod also has `replace` lines for them, drop those too (`go mod edit -dropreplace=<path>`). Do this before step 2: the rewrite would otherwise turn the old require lines into `git.radon.win/radon/radgo/radlib v2.0.0`, which the go command refuses ("should be v0 or v1, not v2").

2. Rewrite the import paths. Either run the script from a radgo checkout:

   ```
   /path/to/radgo/scripts/radgo-rewrite.sh
   ```

   or run the same rewrite by hand (GNU sed; on macOS use `sed -i ''`):

   ```
   grep -rlI -E 'git\.radon\.win/radon/(radlib|radui)-go/v2' . --exclude-dir=.git | while IFS= read -r f; do
   	sed -i -E \
   		-e 's#git\.radon\.win/radon/radlib-go/v2#git.radon.win/radon/radgo/radlib#g' \
   		-e 's#git\.radon\.win/radon/radui-go/v2#git.radon.win/radon/radgo/radui#g' "$f"
   done
   gofmt -l -w .
   ```

   This rewrites Go files and anything else that names the old paths. `gofmt` re-sorts the import blocks that changed. In a git repository the script looks only at tracked files and skips history-style files (reviews, release notes, CHANGELOG, DECISIONS, PLAN); review the diff and revert any change you want to keep as history.

3. Fetch radgo and tidy:

   ```
   go get git.radon.win/radon/radgo@v0.2.1 && go mod tidy
   ```

   `go mod tidy` also removes the stale go.sum lines.

4. Build and test as usual (`CGO_ENABLED=0 go build ./...`, `go test ./...`).

`GOPRIVATE=git.radon.win` and your git credentials for git.radon.win still apply; see [README.md](README.md).

## Notes

- Tags of the old repos are kept in radgo as `legacy/radlib-go/vX` and `legacy/radui-go/vX`. They are not module versions of radgo; use them only to look at old code.
- Old issue references ("radlib #570", "radui #334") mean the radlib-go and radui-go trackers. [docs/issue-map.md](docs/issue-map.md) gives the radgo issue for each issue that was still open at the cutover; closed issues stay in the old trackers.
- Release notes for 2.0.0 and earlier are in `release/archive/radlib/` and `release/archive/radui/`; [CHANGELOG.md](CHANGELOG.md) covers every version.
