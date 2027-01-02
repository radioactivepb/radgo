# Checkpoint

2027-01-02 2:15 AM CT · lead · branch `main`

**Where.** The lead alone pushes `main`, release branches, tags and the
changelog. Everything named here is pushed. `v1.5` is merged and deleted.

**What changed.** 1.5.0 is released; see the changelog.

**What was checked.** GitHub run 53261158060 with race tests on all
platforms, and Forgejo run 6888, both on e7e854d04. After that only text
and tests changed. What was repeated: the Mac job without cgo, for which no
Mac was free, and Windows on 386, where a slow machine exceeded the time
limit of `TestPTPFollow`; its limit is wider now.

**What comes next.**

1. 1.6.0: HDR once Josh has seen HDR films on a real screen, RadTerm's #832
   and #834 (API agreed there), `net/mdns` becoming Stable.
2. Owed by real machines: VA-API on an Intel or older AMD card, effects'
   timing on the Linux machine, and #76, #77, #508, #721, #735, #737.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished (#463, #510, #689, #719, #727).
