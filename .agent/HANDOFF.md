# Checkpoint

2027-01-01 12:30 AM CT · lead of the sprint · branch `v1.4`

**Where.** The lead alone pushes `main`, `v1.4`, tags and the changelog.
Everything named here is pushed.

**What changed.** All 20 pull requests were merged or closed, about 210
finished branches deleted, and all pieces for 1.4.0 merged into `v1.4`.

**What was checked.** On Linux: build, vet, apicompat, docs checks, and the
tests of each merged area. Earlier GitHub runs of the pieces passed on
Windows and Mac. A full run of the merged `v1.4` is still pending.

**What comes next.**

1. 1.3.4: take the bash 5.3 fix, test it on a real Fedora 45, run both CIs,
   merge into main, tag, release, close #784, merge main into v1.4.
2. 1.4.0: merge the reviews, get Forgejo `ci.yml` (dispatched, so that the
   race jobs run) and GitHub `ci-desktop` green on one commit, hear AirPlay,
   release, close its issues with commit and version.
3. Then the issues that need real machines.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished.
