# Checkpoint

2027-01-02, morning CT · lead · branch `main`

**Where.** The lead alone pushes `main`, release branches, tags and the
changelog. Everything named here is pushed. `v1.6` is merged and deleted.

**What changed.** 1.6.0 is released; see the changelog.

**What was checked.** GitHub run 53283748168 with race tests on all
platforms, on 3fb30037e. Forgejo run 6939 on 93e82fb51, which adds a fix in
`encoding/yaml`, its tests and a few more. After that only text changed.
Two GitHub jobs were repeated: one Mac job, for which no Mac was free, and
Windows, where the comparison program of
`TestWindowsSetupAllUsersPlantedDLLs` wasn't redirected once (#843).

**What comes next.**

1. 1.7.0: HDR once Josh has seen HDR films on a real screen. `net/mdns`
   becomes Stable once programs have used 1.5's signatures for a while.
2. Owed by real machines: double-size and right-to-left terminal lines on
   real graphics cards and system fonts, VA-API on an Intel or older AMD
   card, effects' timing on the Linux machine, and #76, #77, #508, #721,
   #735, #737.
3. Not fuzzed yet: about 200 targets that read no files, mostly in `net`,
   `radui`, `sys` and `auth`.

Not to be done without Josh: deleting the protected `v0.*` branches and
closing issues that aren't finished (#463, #510, #689, #719, #727).
