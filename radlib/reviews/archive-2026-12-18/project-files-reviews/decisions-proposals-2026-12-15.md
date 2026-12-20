# Proposed DECISIONS.md lines (need Josh's yes), Dec 15 2026

radui-go:
1. An empty non-nil MenuItem.Submenu means no submenu (#138).
2. Replace is a programmatic edit and applies to read-only editors; MarkdownBlocks nests at most 100 levels (#147, #143).
3. Backends empty a held Surface before freeing its memory (#158).
4. Additive a11y.TextLine.XStart; CodeEditor keeps a long line's whole Start/End and gives X only for the part in view (#115, 92e71a2).

radlib-go:
5. sys/keyring accepts replies only from the service's unique name or the bus daemon (#237).
6. doc: image parts and repeated ODF table cells are shared, not copied (outputs may alias); xlsx format codes over 1024 bytes are General.
7. CFF Private DICTs are read once; a total over 2x the CFF table is ErrMalformed (#275). WOFF 1.0: a declared size over 1032x the compressed size + 1 KiB is ErrCorrupt (#277).
8. mp4 Reader: fixed-size and trun-bare samples share one budget of one sample per file byte over all tracks (#289).
9. crypto/ocsp: ParseResponseForCert does not check freshness; callers check ThisUpdate/NextUpdate (#250). Helper idea: #297.
