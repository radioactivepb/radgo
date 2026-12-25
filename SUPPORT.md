# Support policy

This is the support policy for radgo 1.x. What a release may change is in
[API.md](API.md), "Stability and experimental packages" and "Compatibility and
deprecation". The rules for Go versions and platforms date from 2026-12-16
(Josh).

## Go versions

The Go version in `go.mod` and newer. `go.mod` says `go 1.24` with
`toolchain go1.26.12`: the module builds with Go 1.24 or newer, and CI and
releases use Go 1.26.12. When the `go` line is raised, it is a minor
release with a changelog entry.

## Platforms

| Platform | Support |
| --- | --- |
| macOS | Apple silicon (arm64), supported like Linux. Tested on macOS 27 and on GitHub's Macs. Intel Macs (amd64): the code is compiled and vetted, never tested. |
| Windows | Windows 11, x86_64 and arm64 |
| Linux | x86_64 and arm64, on Wayland. Tested on Fedora 45 (KDE Plasma) and on Raspberry Pi OS on a Raspberry Pi 5. |
| X11 (Linux) | The native X11 backend exists and is best effort. It is tested under XWayland and under headless Xvfb in CI, not on a native X11 desktop. |
| 32-bit | Built and tested in CI (`radlib/sys/ffi` needs them). On real machines only in part: the short tests and a demo app on Fedora (1.0), and the short tests of `radui/window`, `sys/win32` and `sys/serial` on Windows 11. |

"Supported" means CI builds it and the maintainers fix bugs reported on it.
Anything not listed may build, but no fixes are promised.

## Versions

| Version | Support |
| --- | --- |
| radgo 1.x, the newest release | bug fixes and security fixes, each in a new release |
| radgo 1.x, older releases | none: update to the newest, which keeps the compatibility promise |
| radgo 0.x | none since 1.0: move to 1.x ([upgrade guide](docs/upgrading-from-0.6.md)) |
| radlib-go and radui-go (the old repos) | none: everything that uses radlib and radui moves to radgo |

Vulnerabilities: see [SECURITY.md](SECURITY.md).

## Getting help

Open an issue on this repository on git.radon.win. For anything that is
a security problem, use the private route in SECURITY.md instead.
