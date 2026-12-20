# P5PARSE notes (worktree /root/work/wt-p5parse @6a2be7a2; tests zz_p5_p5parse_test.go in doc/pdf, doc/docx)
CONFIRMED (tests fail):
1 high pdf ActualText uncapped (sibling #387): 160KB pdf -> 200MB text, 3.8GiB alloc. interp.go:627, 
2 high pdf show() scans in.actual stack per string: interp.go:704; 200k BMC+200k Tj (1.8MB content) 43s
3 med pdf blockText hyphen join copies builder: textlayout.go ~500; 80k lines 6.4GiB alloc 2.7s
4 high pdf stripLangEscapes quadratic text.go:40; 800KB string 17.5s; re-run per BDC
5 med pdf gs /D dash and cs DeviceN redo per operator: 3000 ops 16s 24GiB (gs), 2.4s 4.6GiB (cs). interp.go extGState "D", initialColor DeviceN
6 high docx parseTree xmltree.go:64-70 text recopied after each child element: 2.9KB docx 9s 19.8GiB
READ clean: pdf security.go, bidi.go, annot.go, object.go, text.go(except 4), opc.go, docx text.go/xmltree/symbol
TODO: image/apng gifanim anim webp avif colorspace qr sixel; markdown inlines/blocks/table; xlsx rest; pdf glyphs/matrix/page bits
7 med apng: frames x shared chunk bytes (frameImage): 1.1MB 3.2s quadratic. test image/apng
8 med avif parseIref dimg dup check n^2: 1MB file 7s in Parse. test image/avif
9 high avif itemData multi-extent copy per grid tile: 208KB file -> 814MiB in Parse
READ clean: apng rest, gifanim, anim, sixel, webp.go, vp8l.go (vp8.go header only), avif parse.go+avif.go
TODO: colorspace css, qr decode/detect, markdown, avif color.go/transform.go, xlsx rest, docscan/vectorize (not parsers)
DONE: outputs written, worktree removed
