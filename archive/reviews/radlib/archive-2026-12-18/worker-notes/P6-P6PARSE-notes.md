notes start Thu Dec 17 11:32:34 UTC 2026
worktree /root/work/wt-p6parse (cf20455d). 
DONE read: webp vp8.go all (clean), avif color.go transform.go (clean), docscan all (clean), vectorize all.
CAND-1 (medium): vectorize thin() O(N^1.5) on solid ink: 500=0.24s 1000=1.65s 2000=12.6s (Trace(all-zero gray, nil)). not documented/filed.
TODO: markdown blocks/inlines; encoding parsers; archive/compress; sibling triggers of p4/p5 fixes; write outputs.
DONE read: markdown blocks.go + inlines.go.
CAND-2 (medium): markdown inlines.go:1063 parseCloseBracket deactivates ALL earlier brackets on every link match w/o break: "["*N + "[a](b)"*N quadratic: N=8000 141ms, N=32000 2.54s (224 KB), GFM defaults. also with "[a]" refs, "![" openers.
~45 other md shapes linear.
CAND-3 (HIGH, confirmed, test saved /root/work/p6parse-out/tests/encoding/cbor): cbor decode.go value(): UTE returned w/o advancing d.off (decodeTime tag!=0/1 :~line 720, simpleType, undefinedType, rawTagType, non-empty iface nil); structMap/array/mapInto continue -> panic index out of range on {_ "T": 2(h''), break} (bf 61 54 c2 40 ff) into struct{T time.Time}; wrong values otherwise.
CAND-4 (medium, confirmed, test saved): plist binary.go object() array `make([]any,0,n)` before decode; overlapping arrays nested 500 deep: 268KB file -> 1017 MiB allocated/HeapSys (RSS 8.7MB, untouched). dict branch caps at 1024. 386 check pending result.
DONE read: cbor decode/stream, plist binary+xml, sqlite btree/record/db/wal/sqlparse(most).
CAND-5 (medium, confirmed, test saved): sqlite sqlparse.go parseCreateTable PK parts x cols loop: 168KB db Open 6.2s (n=40000), 4x->16x.
TODO: yaml toml ini vcard ics desktopentry terminfo urilist; squashfs sevenzip header; compress; sibling triggers; outputs.
CAND-6 (HIGH, confirmed, test saved): yaml decode.go pairs() recursive merge-chain cubic; budget charged treeSize (not following alias). 16KB -> 2.9s/2.95GiB (n=500, no error); 49KB -> ~42s/68GiB then budget error.
~100 text-parser shapes probed (zzp6probe/probe_test.go in worktree): others linear except to recheck: desktop keys/locales, ini blank cont, yaml tabs.
tests final saved; next write report+json
outputs written to mount; worktree removed
