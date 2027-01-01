# Roadmap

[Forgejo milestones](https://git.radon.win/radon/radgo/milestones) are the
scope and take precedence over any file. On 2026-12-31 the open ones were
v1.3.2, v1.3.3, v1.4.0 and backlog. An open milestone can outlast its
release. No new release date is recorded.

## Backlog outside the milestones

- Ideas (label `idea`): Option and Result types, an ocsp
  `Response.CheckFresh` helper, multiple cursors in CodeEditor.
- Browser readiness (own JS and web engine): huge browser features are paused
  (Josh, 2026-12-09).
- Toolkit candidates not built: net/imap, net/mqtt, net/ntp, math/spatial,
  math/decimal, math/stats, sys/usb, sys/hid and others.
- app/build, only if wanted: watch mode, a CI workflow generator, zipping a
  `.app` for upload.
- RadUI later: locale sign placement in right-to-left layouts, other platforms.

Detail is in the [old plan's backlog](history/PLAN.md#backlog-no-milestone)
and the files under `archive/` that it names.

## Large features

A designer writes a short design note that the lead approves and posts on the
issue. Builders take one slice each, each slice is reviewed and merged on its
own, then the whole feature gets a high-effort review, plus security review
where it applies. Real-machine needs go on the release's smoke list.
