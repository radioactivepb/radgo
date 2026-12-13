// Package markdown parses CommonMark and GitHub Flavored Markdown into a
// syntax tree and renders it as HTML.
//
// The parser follows CommonMark 0.31.2 and the GFM specification: it passes
// every example of both specs (except GFM's task-list HTML, which it
// renders as cmark-gfm does, and a few nested-emphasis examples where the
// GFM spec predates CommonMark 0.31 rules) and cmark-gfm's extension and
// regression tests. GFM adds pipe tables, strikethrough, extended autolinks,
// task lists, footnotes and the disallowed-raw-HTML tag filter. Smart
// punctuation and an HTML-stripping safe mode are available as options.
//
// # Converting to HTML
//
// ToHTML renders in one call:
//
//	html := markdown.ToHTML(src, nil) // nil means GFM
//
// # The syntax tree
//
// Parse returns the Document node of a tree of *Node values. Every node
// has a Kind, tree links (Parent, FirstChild, LastChild, Prev, Next) and
// the byte range of its source (Start, End) plus its starting Line, so an
// editor can map any node back to the text that produced it. Kind-specific
// fields, such as Level for headings and Destination for links, are
// documented on Node.
//
// Blocks hold blocks or inlines; inline content lives in Paragraph,
// Heading and TableCell nodes. The text of a link or image is its children
// (an image's alt text is Node.Text of the image). Link reference
// definitions are resolved during parsing and leave no nodes. A Table's
// first TableRow is its header; FootnoteDefinition nodes are moved to the
// end of the document in order of first reference.
//
// Walk visits a subtree depth first, calling the function on entering and
// leaving each container. A tree can be changed with AppendChild,
// InsertBefore, InsertAfter and Unlink, then rendered with RenderHTML, or
// by a custom renderer that walks it (a terminal view, a GUI text layout).
//
// # Safety
//
// Raw HTML passes through by default, as the specs require. For untrusted
// input set Options.SafeHTML, which drops raw HTML and links to
// javascript:, vbscript:, file: and non-image data: URLs. Parsing is linear
// in practice: cmark's pathological inputs (deep nesting, unclosed
// brackets, long backtick runs, many references) each parse in well under
// a second, and nesting depth is limited only by memory. The empty cells
// added to pad short table rows are bounded per document
// (Options.MaxPaddedCells, DefaultMaxPaddedCells); past the bound a short
// row ends its table and starts a paragraph instead.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package markdown
