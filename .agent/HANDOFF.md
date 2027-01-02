# Checkpoint

2027-01-02 12:35 AM CT · lead · branches `main`, `v1.5`

**Where.** The lead alone pushes `main`, `v1.5`, tags and the changelog.
Everything named here is pushed. `v1.4` is merged and deleted.

**What changed.** 1.4.1 is released: files and network answers made to fill
the memory, old sound after quick seeks, a ghost of a pinned list title, a
retry in the Windows installer. `v1.5` collects 1.5.0; see "Unreleased" in
its changelog.

**What was checked.** 1.4.1: GitHub run 53252550284 with race tests on
ad5b83c11, all 20 jobs, the Mac job without cgo on a second attempt (its
virtual card hung). The player's fix came after it: GitHub run 53255642504
on all four platforms with race tests, and Forgejo run 6829 on 76744490e.

**What comes next.**

1. 1.5.0: take the last `v1.5-*` fixes, run GitHub's `ci-desktop` and
   Forgejo's `ci.yml` on `v1.5`, then merge into main, tag, release page,
   delete `v1.5`. The `v1.5-hdr-*` branches wait until Josh has seen HDR
   films on a real screen.
2. 1.6.0 starts with HDR, RadTerm's #832 and #834 (API agreed there), and
   `net/mdns` becoming Stable.
3. Issues that need real machines: #76, #77, #508, #721, #735, #737.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished (#463, #510, #689, #719, #727).
