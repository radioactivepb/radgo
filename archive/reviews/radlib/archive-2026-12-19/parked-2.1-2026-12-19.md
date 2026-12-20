# Parked 2.1 branches (Dec 19 2026, Josh: "take the foot off the gas on 2.1"; nothing merged after this point)
Review rule (Josh Dec 18, standing): S = Opus medium review, M = Fable medium, L = Fable high. Feature review pass of all 70 merged M/L 2.1 features DONE Dec 19 (Fable); reports /mnt/project-files/reviews/feature-review-2.1-2026-12-19/ (frev-A..L); bug hunt reports .../bughunt-2.1-2026-12-19/. Each branch is based on origin/v2.1 of its day, one fix per issue, gates green when pushed. Merge order notes: DECISIONS/CHANGELOG/README conflicts keep both + regenerate.
## radlib-go (all S unless noted)
- v2.1-546-tags-read-limits ecbbd587 (#546 HIGH, #547 HIGH, #540 FLAC trailer LOW) — APPROVED with nits
- v2.1-548-proc-group-pid 642df89b (#548, #549) — CHANGES REQUESTED: PID-reuse kill remains when the group leader exited but members linger; fix = record member idents (pid+start time) while alive, after done only kill recorded idents; add leader-exited root test (needs PR_SET_CHILD_SUBREAPER); test sleep leak nit
- v2.1-550-rtree-overflow f26e831b (#550 HIGH) — APPROVED with nits
- v2.1-551-mimeinfo-text 1bfc03c1 (#551) — APPROVED with nits (doc.go:51 wrap, test comment comma)
- v2.1-557-image-limits d976df80 (#557 HIGH, #558 HIGH, #559 MaxPixels->int neg=no limit, #560 tests) — NOT REVIEWED (needs Fable high: L feature #342)
- v2.1-346-ffi-docs 0257019e (#346 doc LOWs) — NOT REVIEWED
- v2.1-552-feed-dedup 73c58e00 (#552; adds Options.MaxPerItem, over limit = ErrTooLarge) — NOT REVIEWED
- v2.1-553-winres-version 0614093f (#553; parts >65535 -> 0 in numeric version) — NOT REVIEWED
- v2.1-554-sysproxy-strip-url 91215a08 (#554 security) — NOT REVIEWED
- v2.1-555-mdns-unicast-source bd5514b7 (#555 + mdns LOWs, larger) — NOT REVIEWED
- v2.1-556-autolink-rune 6a184ae3 (#556) — NOT REVIEWED
- v2.1-509-update-docs acb1fd71 (app/update example saves) — NOT REVIEWED
- Open follow-up: #561 media/tags Ogg + MP4 writing (M).
## radui-go
- v2.1-308-list-row-ops edb9864 (#308 HIGH, #309, #310) — APPROVED with nits (SetCount cell-clear test, slow-click/EditCell tests, doc wrap)
- v2.1-311-bind-onchange-order b16d8b7 (#311, #294; core #251 binding: On... once after subscribers, skipped if refused) — APPROVED with nits (VolumeControl doc, textinput.go:186 doc)
- v2.1-295-suggest-timepicker 62e7ab4 (#295, #296) — APPROVED
- v2.1-297-table-tree-breadcrumb 0b40f89 (#297, #298 Tree Drag.Items = nodes, #300 + Strings.Location) — APPROVED with nits
- v2.1-299-platform-fixes ce59017 (#299 UIA Announce/Invalid/Busy, #305, #301, #304, #303) — APPROVED (Windows untested: Narrator/NVDA)
- v2.1-302-touch-state da6baf1 (#302, #306) — APPROVED with LOWs (touchPrune untested; non-*window.Window host guard)
- v2.1-307-docs-status fa13bff (#307; ~70 per-symbol Experimental markers removed, binding markers kept; untested list in HANDOFF s5) — APPROVED with LOW (restore 3 behaviour sentences in avatar/document/findbar docs)
- v2.1-312-titlebar-drag e9c4f2b, v2.1-313-mac-quit-order 5a083bb, v2.1-314-doc-close-reentry 994e8b4, v2.1-315-treetable-hit 383ac30, v2.1-316-completion-range a0355a5 — NOT REVIEWED
- v2.1-317-diffview-alloc d6edf13 (#317 HIGH, M), v2.1-319-textfield-cancel 23d4c9b — NOT REVIEWED
- v2.1-318-touch-zoom b939060 (#318) — NOT REVIEWED; based on v2.1-302-touch-state, merge after it
- Still open partial: #243 (badges, progress, attention), #248 (Windows/macOS print, window portal handle).
## Lead decisions recorded Dec 19
#298 Tree Drag.Items = nodes; #311 On... once after subscribers, skipped when refused; #294 report from inside On... during apply is an edit, display sanitization is not; #559 MaxPixels int, negative = no limit; #554 https PAC URL stripped to scheme://host:port/; #555 unicast only on-link else multicast; #553 never fail a build over version info; #540 empty Date + Year means that year, partly parsed tags -> ErrFormat, SkipPictures keeps pictures; no per-symbol status markers except Josh's binding ones.
