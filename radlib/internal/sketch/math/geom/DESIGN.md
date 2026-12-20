# math/geom: design (stub)

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** The builder had written stub files only (doc.go, errors.go, point.go, affine.go, rect.go, line.go, poly.go, path.go, bezier.go, arc.go, hull.go, predicate.go) when a usage limit stopped it; committed as is. They build and vet. DESIGN.md (this file) was not written yet.

**Next.** Write DESIGN.md per the brief: boundary with image/gfx (Point, Rect, Matrix) and doc/pdf/matrix.go conventions (no third incompatible matrix convention); private geometry helpers in cad/cleanup, cad/drawing, image/svg, font/outlinetext that geom would replace or serve; staging (1: primitives, robust predicates, Bezier, hull, simplify, point-in-polygon; 2: booleans and offset; 3: triangulation); tolerance model, limits, NaN/Inf rejection; conformance (Shewchuk predicates vs math/big, Clipper2 recorded outputs); documentation gate. Do not open feat/scan. Then review.
