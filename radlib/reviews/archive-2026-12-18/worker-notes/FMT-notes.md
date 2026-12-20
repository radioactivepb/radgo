# FMT notes (pass 3). worktree /root/work/fmt/radlib @7d956050
env: export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/fmt/gotmp
## log
- setup done
- fixes recheck: sqlite F-5/F-6 pass; sixel #332 pass; ics #331 now refuses on write (ok).
- harness: /root/work/fmt/radlib/internal/zzfmt (comp_test.go, shape_test.go); corp in /root/work/fmt/corp; py libs /root/work/fmt/py/site; HB main built at /root/work/fmt/hb/drv (radlib shape tracks HB main, NOT uharfbuzz 15.0.0)
- fuzz sweep running: /root/work/fmt/fuzz.log (fuzzall.sh)
## CONFIRMED
- FMT-1 font/shape: vowelConstraints["Taml"] is empty (syllabic_tables.go:1911); HB has 0B85+0BC2 -> dotted circle (hb-ot-shaper-vowel-constraints.cc:274-290). genmachines.go mis-parsed single-if form. HB main: FreeSans [0B85 0BC2] Taml gives 3 glyphs w/ 25CC.
- FMT-2 (low) font/shape: extents() for fonts with no glyf (CBDT/sbix bitmap fonts) returns ({} , true) -> vOrigin y = (asc-desc)/2 (1200) instead of HB 1895 (bitmap extents) / 1900 (ascender, no extents); also fallback mark pos differs. font.go:326-372, 312-317. NotoColorEmoji.ttf TTB.
## read, clean
- archive/extract (all), archive/zipx (all), sevenzip reader.go Open/outStream/newCoder, encoding/ics decode+time
- restart 2: fuzz resumed via /root/work/fmt/fuzzall2.sh (done list /root/work/fmt/done.txt)
- FMT-3 (HIGH) compress/deflate64: Reader.fill loop (inflate.go ~883) calls step() again after huffman() returned with pendLen set (long match > room) when outPos==readPos and room>=516 -> pending match dropped/misplaced, silent data loss, nil error. Triggers: trickling source, or long match straddling the 64K input buffer edge with out buffer >2/3 full. Repro kept: /root/work/fmt/keep/compress/deflate64/zz_fable3_fmt_test.go (2 tests FAIL). Fix: stop loop when f.pendLen>0. Users: zipx (CRC catches), sevenzip reader.go:569.
- compdiff harness rerun: only other diffs = ppmd8 params outside documented limits (order>16, mem<4096) = not bugs. ppmd7/br/zst/lz4/sz/xz/lzma/bcj/bz2 all match refs in 3 read modes.
- repro tests to keep live in /root/work/fmt/keep/<pkg>/ (copy to mount at end)
- encoder cross-check (internal/zzfmt/enc_test.go + scripts/ver_enc.py): 900 cases br/zst/lz4/sz/xz/lzma/lzma2/lzmaraw/bz2/ppmd7/ppmd8 radlib-encode -> reference decode: 0 bad. MUT run log /root/work/fmt/mut.log
- FMT-4 (HIGH) video/av1: header.go:399 idLen = additionalFrameIDLen + deltaFrameIDLen + 1 is one bit too long (fields already hold minus_1+1 and minus_2+2; spec idLen = a_minus_1 + d_minus_2 + 3). Every stream with frame_id_numbers_present_flag (libaom error-resilient=1) fails ("tile group out of order"/truncated) though dav1d+libaom decode. Repro kept /root/work/fmt/keep/video/av1/zz_fable3_fmt_test.go. Verified fix = drop "+ 1" -> bit-exact.
  !! worktree header.go:399 currently has the LOCAL FIX applied for the av1 differential campaign; `git checkout video/av1/header.go` before final repro runs.
- av1 differential: scripts/gen_av1.py <seed> <n> -> corp/av1/*.obu+.yuv (dav1d); run RADLIB_AV1_DIR=/root/work/fmt/corp/av1 go test -run TestReference ./video/av1. seed 11 (48 clips): only FMT-4 + 11_0017 (SVT superres stream that libaom ALSO rejects: not a bug).
- compress MUT (trunc/bitflip) run: clean (all remaining diffs are no-checksum frames / multi-frame boundaries).
- image diff (scripts/gen_img.py, ver_img.py, apng_ref.py; zzfmt img_test/gif_test): webp still 290 files bit-exact vs libwebp; webp anim max diff 1; avif within 3 (odd-width last column up to 17: chroma upsample edge, non-normative); apng 62 files = spec compositor (PIL/ffmpeg have own quirks); gif vs stdlib ok (stdlib keeps stale disposal w/o GCE). No finding.
- FMT-5 (MEDIUM) media/mp4: parseMoof reader.go:785 base := moofStart for EVERY traf; when tfhd has no base-data-offset and no default-base-is-moof (0x20000), ISO 14496-12 8.8.7 says 2nd+ traf's base = end of previous traf's data. ffmpeg -movflags omit_tfhd_offset (and old Smooth Streaming/ISML writers) rely on it. Result: later tracks' packets carry moof bytes (wrong data, no error); streaming path drops them silently. Repro kept keep/media/mp4/zz_fable3_fmt_test.go.
- media diff harness: scripts/gen_med.py, ver_med.py, zzfmt/med_test.go (corp/med). Still to triage: mov PCM per-sample packets (size 3 for 24-bit stereo?), fragmented durations, theora 128x80 vs 128x72, hevc frag dur.
- av1 campaign DONE: ~420 clips (aom/svt/rav1e; 8/10/12 bit; 420/422/444/mono; tiles, grain, resize (use -autoscale 0 for yuv), superres, intrabc/palette, lossless, qm, switch...) all bit-exact vs dav1d with FMT-4 fixed locally. Only rejects: 2 SVT superres streams libaom also rejects. header.go REVERTED to pristine.
- media triage: theora W/H = coded size, DisplayW/H = picture (design); mov PCM moov-part = 1 packet per frame (ok, bytes complete); durations vs ffprobe = ffprobe quirks. Possible low: mp4 Track.Duration = mdhd only for half-fragmented files (ffmpeg -frag_duration w/o empty_moov): 0.1s reported for 1s track (not yet written up).
- media writers: remux of 113 corpus files through mp4 (progressive/fragmented/streaming), mkv (seekable/stream) verified with ffprobe (zzfmt/remux_test.go, scripts/ver_remux.py): packets/keys/pts equal. mkv writer passes unknown codec strings through (design). No finding.
- FMT-6 (LOW) archive/sevenzip: reader.go:613 requires PPMd coder props to be exactly 5 bytes; py7zr writes 7 (order, mem, 0, 0) and 7-Zip accepts size>=5 -> every py7zr PPMd archive fails Open "not a valid 7z archive". Repro keep/archive/sevenzip/zz_fable3_fmt_test.go. Fix: len<5 check, pass props[:5].
- archive read diff (scripts/gen_arc.py, zzfmt/arc_test.go): 217 py7zr/zipfile/pyzipper archives: all methods/filters/AES/header-enc OK except FMT-6; zstd/brotli 7z methods = ErrUnsupported (fine).
- FMT-7 (MEDIUM) archive/zipx: CreateEncrypted (crypto.go:315) uses zip.Writer.CreateRaw, which skips CreateHeader's UTF-8 name flag (bit 11) and Modified->DOS date/extended timestamp. Non-ASCII names in encrypted entries read as CP437 mojibake in pyzipper/7-Zip/Go (NonUTF8=true); Modified lost (1979-11-30). Repro keep/archive/zipx (2 tests fail). Fix: set fh.Flags |= 0x800 when name/comment need+are valid UTF-8 and fill ModifiedDate/Time (+0x5455 extra) before CreateRaw.
- archive write diff (zzfmt/arcw_test.go ARCW=1, scripts/ver_arcw.py): 7z LZMA/LZMA2/PPMd/BZip2/Deflate/Copy +x86/ARM/PPC/SPARC filters+AES+hdr-enc read by py7zr OK (py7zr can't do IA64/Delta+non-LZMA, PPMd+BCJ: unverified); zips OK except FMT-7.
- woff/woff2 decode vs fontTools: 140 files (70 system fonts, glyf/loca/hmtx transforms on/off) all tables equal. No finding.
- parser diff python->radlib (scripts/gen_enc.py, zzfmt/enc2_test.go): cbor 1160 ok; plist xml/bin ok (diffs = python quirks: raw CR in XML, -0.0 dedup); yaml 2389: diffs all ruamel emitter quirks (NEL as break, lost fold spaces, '---' in quoted). No finding.
- doc diff via LibreOffice (corp/doc): 12 html -> docx/odt/rtf/pdf text complete (incl RTL, combining, tables, lists, links); 6 csv -> xlsx/ods cells = LO csv export exactly. No finding.
- FMT-1/FMT-2 repro tests written: keep/font/shape/zz_fable3_fmt_test.go (FMT-2 needs system NotoColorEmoji, skips otherwise; FMT-1 has self-contained + FreeSans variant). All keep/ tests fail on pristine tree.
- dxf: radlib-written (80 files, R2000..R2018) pass ezdxf audit + geometry equal; ezdxf-written read OK except old POLYLINE (documented unsupported). Suspected minor: writer does not escape "^" (caret codes) or "%%" in TEXT values. Not in JSON.
- av1 sequence/frame header re-read vs spec for rarely used fields (timing/decoder model/op points/frame ids): only FMT-4.
- NEXT: write REPORT-3-FMT.md + FABLE-3-FMT.json + copy keep/ to mount; remove worktree.
- qr: 400 python-qrcode symbols decode OK + own encode/image/decode. xz CLI: 50 files with every filter chain/check/multi-stream OK.

## avif2 (10/12-bit, 444/422/gray/gbrp, tv/pc): 60 files, all within 4.4/255 of PIL; 444 within 1 of ffmpeg. No bug.
## Outputs prepared locally in /root/work/fmt/out (build.py -> REPORT-3-FMT.md, FABLE-3-FMT.json). Waiting on fuzz sweep (55 targets left at 04:49), then: fill FUZZLINE/IMGFUZZ in tail.md, run build.py, copy to mount ONCE, re-read, remove worktree, SubagentHandback.

## DONE 05:2x: fuzz sweep finished (151 targets, all pass). Outputs written to mount and re-read: REPORT-3-FMT.md, findings/FABLE-3-FMT.json (FMT-1..7), repro-tests/radlib-go/{6 pkgs}, harness3-fmt/. Worktree removed. Only SubagentHandback left.
