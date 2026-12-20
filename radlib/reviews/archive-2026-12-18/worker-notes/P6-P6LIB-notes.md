# P6LIB notes (Opus 5.5) worktree /root/work/wt-p6lib cf20455d
- font/shape: maxLen/maxOps factors match upstream HB (hb-limits.hh 512/65536) -> not a finding.
- CANDIDATE: font/shape gpos.go resolveCrossOffset (363) + propagateAttachmentOffsets (553) not charged to maxOps (upstream HB 9e53d0b charges both: GPOS.hh:119, MarkArray.hh:12-45). Probes (zz_p6probe_test.go): cursive(IgnoreMarks)+markbase "bm"x64000 = 9.8s quadratic; b+32000 marks x4 = 7.9s.
- ZWJ x64000 with ContextSubst fmt3 covering ZWJ = 33s quadratic; HB charges skipped/32 only (also quadratic) -> mention only.
- CONFIRMED: text/spell phonet R^2 per position, no budget: 44KB aff (2000 AB + 2000 AA + AAA) + 10 words len32 -> Suggest 11s; 40 words 40s. ngram.go:335,389; phonet.go:74.
- media/mp4 parseStbl/parseMoof/readStream/Seek/applyEdits read: clean. matroska encoding.go, NewReaderOptions, parseTracks, ebml Next/Skip read: clean.
- intl/datetime: 30000-case random differential vs Node 22 (ICU 78.3) Format + FormatRange incl. extreme years, 11 zones, hc/hour12, fractional: 0 diffs (formatToParts-joined, calendar gregory).
- DONE: P6LIB-1, P6LIB-2 written to mount; worktree removed. probes saved in /root/work/p6lib-out/*.txt
