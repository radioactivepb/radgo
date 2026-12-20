# Bug hunt 4, 11: intlmedia (intl/, video/, media/) at 99260141

Model: Sonnet 5.5. No CONFIRMED findings.

## Hunt 3 fix check
Copied the 7 hunt 3 repro files (intl/datetime, duration, locale, message; media/matroska, mp4, ogg) into a worktree and ran them: all pass (#289-#296 and the others hold).

## What was tried (all clean)
- Byte-level mutation (7 extreme 4/8-byte values at every offset of the first 6 KB) of testdata mp4, webm, ogg through NewReader, 3000 ReadPacket, Seek: no panic, nothing over 500 ms or 200 MiB.
- 2112 random mutations of all video/av1 testdata clips (170 s): no panic or decode over 3 s.
- Writer to Reader round trips with random inputs: mp4 (progressive and fragmented, seekable and streaming, B-frame offsets, 2 tracks), ogg (Opus, 1-2 streams, packets of 255*k and 255*255 bytes, page size 1 to 70000), matroska (VP9, Opus, text with BlockDuration, cluster gaps). Data, PTS, Key, Duration all matched. mp4/mkv Seek returns the right key frame.
- intl/number: 6000 random option sets x NaN/Inf/huge/tiny floats, huge strings ("1e100000"), 10^20000 big ints, ranges: no panic, no slow case.
- intl/datetime: 20000 random option sets x year -44..275760, ranges, FormatMillis edge values, 8 zones, 16 locales incl. non-Gregorian calendars: no panic.
- intl/plural ParseOperands with huge exponents: rejected quickly. intl/message nesting capped at 64.

## Suspected (not confirmed, not filed)
- media/mp4 stream mode: packet() computes dtsShift (max of -cts) from the first fragment's samples only, since streamMoof clears ts.samples; the seekable path uses all fragments, so DTS can differ between the two modes when later fragments have more negative composition offsets. Not reproduced (writer output never does this).
- media/mp4 parseMoof: a second traf with no base_data_offset and no default-base-is-moof uses the moof start instead of the end of the previous traf's data (spec). Rare; the project's own writer sets default-base-is-moof.
