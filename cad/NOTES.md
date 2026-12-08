# cad/ work in progress (parked 2026-12-08)

Branch feat/cad moves Print2CAD's general code into radlib-go. Parked so
Print2CAD can reach its MVP first.

Done:
- cad/drawing: model, ACI palette (AutoCAD rounding), lineweights, tests, examples.
- cad/dxf: writer ported (Options, ParseVersion, ErrUnsupported/ErrInvalid,
  non-finite check); reader written (limits, SyntaxError, code pages via
  text/textenc). Not yet tested: needs round-trip tests, FuzzRead, Examples,
  ezdxf interop test gated by DXF_EZDXF=1.

To do:
- cad/dwg (R2000 writer + Experimental reader from Print2CAD's reader_test.go).
- cad/cleanup (Print2CAD internal/geom + convert/union.go + conics fitting).
- font/outlinetext (Print2CAD internal/vtext) on font/sfnt + font/sysfont,
  bundling Liberation Sans (OFL; Josh approved).
- README rows (experimental), PLAN.md entries, 386/darwin/arm64 builds.
- Then switch Print2CAD to these packages and from pdfcpu to doc/pdf (Josh approved).

Delete this file before merging.
