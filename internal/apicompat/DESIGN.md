# internal/apicompat: pick-up notes (paused 2026-12-09 5:45 AM CST)

Josh asked to save tokens until 8 AM CST; the builder was stopped mid-way.
State: first cut of the source files (main.go, tree.go, load.go, api.go,
diff.go, allow.go); builds and vets on linux/amd64. Not reviewed, no tests,
no fixtures, never run against radlib or radui.

Spec (from the Library Manager, 2026-12-09):
- package main under internal/apicompat; stdlib only (go/parser, go/types,
  go/importer, go/build; no go/packages, no x/exp/apidiff).
- Old tree = last tag via git archive into a temp dir; new tree = working
  tree; -dir to point at another module (radui-go), so one binary serves both.
- Platforms linux/amd64, linux/386, darwin/arm64, windows/amd64, CGO_ENABLED=0.
- Incompatible: removed package/identifier/method/field, changed signature,
  field or var type, type kind change, interface gained a method (unless it
  has an unexported method), interface lost a method, constant value/type
  change, generic type-parameter or constraint tightening. Compatible
  additions reported.
- Experimental packages (package doc line starting "Experimental:", the
  API.md "Stability and experimental packages" convention, a # Status
  section) are reported but do not fail.
- Allowlist api-breaks.txt: "<pkg> <ident> <kind> | <reason> | <release>",
  unused lines warned. Exit 0/1/2.

Next: finish loader (module-local importer, radui's radlib dependency via
module cache), fixtures under testdata for every break kind, -race tests,
package doc for the documentation gate, then run v0.4.0..main and a radui
tag..main, then a fresh-context review.
