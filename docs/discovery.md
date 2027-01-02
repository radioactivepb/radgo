# Finding a symbol: what a reader has to open

Twenty fixed tasks ("show a toast", "parse a DXF", …), from `README.md` to the
package and name that do them. Reproduce with
`go test -run Discovery -v ./internal/docscheck`; `DOCS_TREE=<checkout>`
measures another tree. The run prints the current figures; these are means from
January 2027, which move with every edit of the two pages.

| | before (43fb87a2a) | with the cookbook |
| --- | --- | --- |
| Files opened | 2.2 | 2 |
| Bytes, whole files | 318,474 | 14,445 |
| Bytes, read top-down until the name | 67,011 | 10,265 |
| Tasks that reach the name | 20 of 20 | 20 of 20 |

Limits: this follows a fixed route mechanically, not a person or a model, and
counts bytes, not tokens (about four bytes each). The cookbook was written
with these tasks in view. Searching the source was not measured.
