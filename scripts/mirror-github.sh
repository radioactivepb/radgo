#!/usr/bin/env bash
# Pushes a cleaned copy of this repository to GitHub: every branch and tag,
# with the text rules and the author mapping applied to the whole history.
# The same input always gives the same hashes, so later runs are ordinary
# pushes (hashes named in messages stay as written for that reason). Each cleaned commit ends with "Mirrored-from: <Forgejo commit>".
#
# Usage: scripts/mirror-github.sh <source-url> [target-url]
# Without a target it cleans, reports what it would push, and pushes nothing.
# Environment: MIRROR_RULES (git filter-repo --replace-text lines) and
# MIRROR_MAILMAP. Both name what must stay private, so they live in
# Forgejo's Actions secrets and never in the repository.
# MIRROR_SKIP: optional branch name patterns, space separated, to leave out.
# Security fix branches (fix/sec-*, sec-test/*, sec/*, v<n>-sec-*) are always
# left out.
#
# Before anything is pushed, the cleaned copy is searched for what the rules
# and the mailmap name: in every file, message and author line, in file
# names, and in branch and tag names (the rewrite covers only the first
# three, so a private name in a path or a branch name stops the push here).
# A match prints the number of the rule's line and nothing of its text.
# Needs: git, git-filter-repo. Credentials come from git's own helpers.
set -euo pipefail
: "${MIRROR_RULES:?}" "${MIRROR_MAILMAP:?}"
src=$1 dst=${2:-}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$MIRROR_RULES" >"$tmp/rules"
printf '%s\n' "$MIRROR_MAILMAP" >"$tmp/mailmap"
git clone -q --mirror "$src" "$tmp/repo"
cd "$tmp/repo"
# Branches that hold fixes for faults in released versions stay on Forgejo
# until a release has them: they are merged with that release, not before.
held="fix/sec-* sec-test/* sec/* v[0-9]*-sec-*"
set -f
for pat in $held ${MIRROR_SKIP:-}; do
	git for-each-ref --format='delete %(refname)' "refs/heads/$pat" | git update-ref --stdin
done
set +f
# A run that finds all branches and tags on GitHub as they are here ends at
# once: many pushes in a row leave a queue of runs, and the first one that
# starts takes all of them along. It tells by the "Mirrored-from" lines. New
# rules change every commit without changing a branch, so a run started by
# hand (workflow_dispatch) always does everything.
if [ -n "$dst" ] && [ "${GITHUB_EVENT_NAME:-}" != workflow_dispatch ]; then
	git init -q --bare "$tmp/there"
	if git -C "$tmp/there" fetch -q --depth 1 --filter=tree:0 "$dst" '+refs/heads/*:refs/heads/*' '+refs/tags/*:refs/tags/*'; then
		git for-each-ref --format='%(refname) %(if)%(*objectname)%(then)%(*objectname)%(else)%(objectname)%(end)' refs/heads refs/tags >"$tmp/want"
		git -C "$tmp/there" for-each-ref --format='%(refname)' refs/heads refs/tags | while read -r ref; do
			echo "$ref $(git -C "$tmp/there" log -1 --format=%B "$ref" | sed -n 's/^Mirrored-from: //p' | tail -n 1)"
		done >"$tmp/have"
		if cmp -s "$tmp/want" "$tmp/have"; then
			echo "GitHub has all $(wc -l <"$tmp/want") branches and tags already: nothing to do"
			exit 0
		fi
	fi
fi
git filter-repo --force --quiet --preserve-commit-hashes --mailmap "$tmp/mailmap" \
	--replace-text "$tmp/rules" --replace-message "$tmp/rules" \
	--commit-callback 'commit.message = commit.message.rstrip() + b"\n\nMirrored-from: " + commit.original_id + b"\n"'
echo "cleaned $(git for-each-ref refs/heads | wc -l) branches and $(git for-each-ref refs/tags | wc -l) tags"
python3 - "$tmp/rules" "$tmp/mailmap" <<'PY'
# Stops with status 1 if the cleaned copy still holds what a rule names.
import fnmatch, multiprocessing, os, re, subprocess, sys, threading
from concurrent.futures import ProcessPoolExecutor

def pattern(line):
    """The bytes pattern of one --replace-text line, and its replacement."""
    left, sep, right = line.partition("==>")
    if not sep:
        right = "***REMOVED***"
    for kind in ("literal", "regex", "glob"):
        if left.startswith(kind + ":"):
            left = left[len(kind) + 1:]
            break
    else:
        kind = "literal"
    if kind == "regex":
        return re.compile(left.encode()), right
    if kind == "glob":
        return re.compile(fnmatch.translate(left)[4:-3].encode(), re.S), right
    return re.compile(re.escape(left.encode())), right

checks = []  # (what to print, pattern)
with open(sys.argv[1], encoding="utf-8") as f:
    for n, line in enumerate(f.read().splitlines(), 1):
        if not line.strip() or line.startswith("#"):
            continue
        try:
            pat, repl = pattern(line)
        except re.error:
            sys.exit(f"mirror check: rule line {n} is not a valid pattern")
        if pat.search(b"") or pat.search(repl.encode()):
            # Its own replacement would match: nothing to learn from it.
            print(f"mirror check: rule line {n} cannot be checked (it matches its replacement)")
            continue
        checks.append((f"rule line {n}", pat))
if not checks:
    sys.exit("mirror check: MIRROR_RULES holds no rule that can be checked")
with open(sys.argv[2], encoding="utf-8") as f:
    for n, line in enumerate(f.read().splitlines(), 1):
        addrs = re.findall(r"<([^<>]+)>", line)
        if len(addrs) > 1 and addrs[-1].lower() != addrs[0].lower():
            checks.append((f"mailmap line {n}", re.compile(re.escape(addrs[-1].encode()), re.I)))

def git(*args):
    return subprocess.run(("git",) + args, check=True, stdout=subprocess.PIPE).stdout

found = set()
def look(where, data):
    for what, pat in checks:
        if pat.search(data):
            found.add(f"{what}: still in {where}")

for ref in git("for-each-ref", "--format=%(refname)").splitlines():
    look("a branch or tag name", ref)
ids = set(git("for-each-ref", "--format=%(objectname)").split())
for line in git("rev-list", "--objects", "--all").splitlines():
    oid, _, path = line.partition(b" ")
    ids.add(oid)
    if path:
        look("a file name", path)
ids = sorted(ids)

def read(part):
    """Looks through the objects of part; returns how many and what matched."""
    found.clear()
    cat = subprocess.Popen(("git", "cat-file", "--batch"), stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    feed = b"\n".join(part) + b"\n"
    threading.Thread(target=lambda: (cat.stdin.write(feed), cat.stdin.close()), daemon=True).start()
    seen = 0
    while True:
        head = cat.stdout.readline().split()
        if not head:
            break
        if len(head) != 3:
            return -1, set()  # an object is missing
        data = cat.stdout.read(int(head[2]) + 1)[:-1]
        seen += 1
        look({b"commit": "a commit's message or author", b"tag": "a tag's message or tagger",
              b"tree": "a file name"}.get(head[1], "a file's contents"), data)
    return (seen if cat.wait() == 0 else -1), set(found)

# The objects are read in parts, one process for each CPU (one core took
# two minutes). A process that dies ends the check with an error.
workers = min(os.cpu_count() or 1, 8)
parts = [ids[i::workers * 8] for i in range(min(workers * 8, len(ids)))]
seen = 0
names = set(found)
with ProcessPoolExecutor(workers, mp_context=multiprocessing.get_context("fork")) as pool:
    for count, matched in pool.map(read, parts):
        if count < 0:
            sys.exit("mirror check: an object could not be read")
        seen += count
        names |= matched
found = names
if seen != len(ids):
    sys.exit("mirror check: not every object could be read")
for line in sorted(found):
    print("mirror check:", line)
if found:
    sys.exit("mirror check: the cleaned copy still holds private text; nothing pushed")
print(f"mirror check: {len(checks)} rules, {seen} objects, no match")
PY
if [ -z "$dst" ]; then echo "no target: nothing pushed"; exit 0; fi
git -c push.negotiate=false push -q --prune --force "$dst" 'refs/heads/*:refs/heads/*' 'refs/tags/*:refs/tags/*'
