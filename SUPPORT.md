# Support policy

This is the support policy for radgo 0.x (the old radlib-go and radui-go 2.x lines). It was decided on 2026-12-16
(Josh).

## Go versions

The Go version in `go.mod` and newer. `go.mod` says `go 1.24` with
`toolchain go1.26.12`: the module builds with Go 1.24 or newer, and CI and
releases use Go 1.26.12. When the `go` line is raised, it is a minor
release with a changelog entry.

## Platforms

| Platform | Support |
| --- | --- |
| macOS | Apple silicon only (arm64). No Intel Macs. |
| Windows | Windows 11, x86_64 and arm64 |
| Linux | x86_64 and arm64, on Wayland. Tested on Fedora 45 (KDE Plasma) and on Raspberry Pi OS on a Raspberry Pi 5. |
| X11 (Linux) | The native X11 backend exists and is best effort. It is tested under XWayland and under headless Xvfb in CI, not on a native X11 desktop. |
| 32-bit | Built and tested in CI (`radlib/sys/ffi` needs them), and on a real machine only `radui/window`'s short tests, once, as 386 on Windows 11. |

"Supported" means CI builds it and the maintainers fix bugs reported on it.
Anything not listed may build, but no fixes are promised.

## Versions

| Version | Support |
| --- | --- |
| radgo 0.x (latest minor) | bug fixes and security fixes |
| legacy radlib-go and radui-go 2.x and 1.x | none: everything that uses radlib and radui moves to radgo (Josh, 2026-12-17 for 1.x) |

Vulnerabilities: see [SECURITY.md](SECURITY.md).

## Getting help

Open an issue on this repository on git.radon.win. For anything that is
a security problem, use the private route in SECURITY.md instead.
