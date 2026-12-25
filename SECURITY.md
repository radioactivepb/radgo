# Security policy

## Reporting a vulnerability

Report it privately. Please do not open a public issue or pull request for a
vulnerability.

- Open a **private issue** on this repository on git.radon.win (tick the
  confidential option), or
- contact radon on git.radon.win (through the contact details on the
  profile) and ask for a private channel.

Include the version or commit, what you did, what you expected, what
happened, and, if you can, a small program or input that shows it.

## Scope

In scope: the packages in this module (radlib/ and radui/) and their documented behaviour.

Typical RadLib examples: memory-safety or resource-exhaustion problems in decoders and parsers (compress, archive, image, font, doc, media, video, net, web and similar) reached with untrusted input, flaws in crypto, auth and net packages, path traversal in archive extraction, and unsafe use of `sys/ffi`.

Typical RadUI examples: memory-safety or resource-exhaustion problems when a widget or platform backend handles untrusted input (text, markdown, images, syntax highlighting, clipboard, drag and drop, IME, accessibility trees), flaws in the Wayland, X11, Windows and macOS platform code, and unsafe use of system calls and FFI.

Out of scope: bugs that are not security problems (open a normal issue),
vulnerabilities in the Go toolchain or the standard library (report them to
the Go project), vulnerabilities in third-party modules this module does not
use, and problems that need an attacker who already controls the machine or
the application's own code.

## What to expect

- An acknowledgement within 7 days.
- A first assessment (accepted, need more information, or not a security
  issue) within 14 days.
- A fix or a mitigation plan for confirmed issues, usually within 90 days,
  sooner for severe ones. We will tell you when a fix is released and credit
  you in the changelog unless you prefer not to be named.

This is a small project run by one owner, so these are goals, not guarantees.

## Supported versions

| Version | Security fixes |
| --- | --- |
| radgo 1.x, the newest release | yes |
| radgo 1.x, older releases | no: update to the newest |
| radgo 0.x | no, since 1.0: move to 1.x ([upgrade guide](docs/upgrading-from-0.6.md)) |
| radlib-go and radui-go (the old repos) | no: they are archived. Move to radgo ([MIGRATING.md](MIGRATING.md)). |

See [SUPPORT.md](SUPPORT.md) for Go versions and platforms.

## How we find problems

- `govulncheck` runs in CI on every push to main and on every pull request,
  and weekly on its own, so new advisories show up between pushes (see
  `.forgejo/workflows/ci.yml`).
- Parsers and decoders are fuzzed; a long-running fuzz job runs nightly (see
  `.forgejo/workflows/fuzz.yml`).
