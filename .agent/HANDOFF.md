# Checkpoint

2027-01-01 11:00 PM CT · lead of the sprint · branches `v1.4`, `v1.5`

**Where.** The lead alone pushes `main`, `v1.4`, `v1.5`, tags and the
changelog. Everything named here is pushed.

**What changed.** 1.4.0 is released (`main` 8d30af01a, tested as ab6ad55a9).
`v1.4` now collects 1.4.1: files and network answers made to fill the memory,
a ghost of a pinned list title, a retry in the Windows installer. `v1.5`
collects 1.5.0; see "Unreleased" in its changelog.

**What was checked.** 1.4.0: Forgejo run 6695 (all but its race jobs, which
ran out of memory) and GitHub run 53236147368 with race tests, all 20 jobs,
two of them on a second attempt. 1.4.1: local tests of the changed packages
only.

**What comes next.**

1. 1.4.1: take `v1.4.1-list-titles` and the installer's retry, run GitHub's
   `ci-desktop` and Forgejo's `ci.yml` on `v1.4`, then merge into main, tag,
   release page, merge `v1.4` into `v1.5`, delete `v1.4`.
2. 1.5.0: threads hand over `v1.5-*` branches. Each reader of strangers'
   files gets a security review first. The three `v1.5-hdr-*` branches wait
   until Josh has seen HDR films on a real screen.
3. Issues that need real machines: #76, #77, #508, #721, #735, #737.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished (#463, #510, #689, #719, #727).
