# Checkpoint

2027-01-01 8:30 PM CT · lead of the sprint · branches `v1.4`, `v1.5`

**Where.** The lead alone pushes `main`, `v1.4`, `v1.5`, tags and the
changelog. Everything named here is pushed.

**What changed.** `v1.4` holds all of 1.4.0, every area reviewed, and the
release review found nothing that blocks. `v1.5` collects what is ready for
1.5.0; `v1.4` is merged into it. All pull requests are closed.

**What was checked.** On real Macs: AirPlay by ear, the graphics helper in
Apple's sandbox, capture of one program's sound, several cursors, effects,
the player. On a real Linux PC: 1.3.4's resize tests, the player's processor
use, the PipeWire tests. Both full CI runs on the last commit are pending.

**What comes next.**

1. Forgejo `ci.yml` (dispatched, so that the race jobs run) and GitHub
   `ci-desktop` green on one commit of `v1.4`; then merge into main, tag
   v1.4.0, release page, delete `bench-data` together with its entry in
   `mirror.yml`'s MIRROR_SKIP.
2. 1.5.0: the threads of the sprint hand over branches `v1.5-*`. Each
   decoder that reads strangers' files gets a security review first.
3. Issues that need real machines: #76, #77, #508, #709, #721, #735, #737.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished (#463, #510, #689, #719, #727).
