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
// # Converting from HTML
//
// FromHTML turns HTML, such as the text/html of a clipboard or a saved
// page, into Markdown; FromHTMLNode does the same for a tree parsed with
// web/html:
//
//	md, err := markdown.FromHTML(clip, nil) // nil means GFM output
//
// Headings become ATX headings; paragraphs and block wrappers (div,
// section and the like) paragraphs; <br> a hard line break (a backslash
// at the end of the line); <em>/<i>, <strong>/<b> and, for GFM,
// <del>/<s> emphasis and strikethrough; <code>, <kbd> and <samp> code
// spans; <pre> a fenced code block, its language taken from a
// "language-x" or "lang-x" class, in which a <br> and a block inside
// start new lines; <a href> and <img src> links and
// images with their titles and alt text; <ul> and <ol> (with start)
// lists, loose when an item holds a <p>, with a leading checkbox as a
// GFM task; <blockquote>, <hr>, and <table> a GFM table whose first row
// is the header and whose alignment comes from the header cells' align
// attribute or text-align style. White space outside <pre> collapses as
// browsers show it. An inline element around blocks (as Google Docs
// writes, <b><p>...</p></b>) is dropped; a link around blocks keeps
// them as lines of its text. Elements with no Markdown form keep their
// content and lose their tags, or keep them as raw HTML with
// FromHTMLOptions.KeepUnknown; scripts, styles, forms and media are
// dropped.
//
// The output never changes the meaning of the text: characters that
// Markdown would read as markup are backslash-escaped where they would
// be read so (a "1." starting a line, a "*" anywhere, a "_" not inside
// a word), and parsing the output with the same Options gives the
// document FromHTML built. Tests check this on the HTML of every
// CommonMark and GFM spec example, which also converts back to the same
// HTML unless the example holds raw HTML, and on random documents. One
// exception: with Options.Autolinks, text that looks like a URL or
// e-mail address becomes a link when the output is parsed, as its text
// cannot be escaped. Emphasis that Markdown cannot delimit (as in
// "a<em>.b</em>") is written as raw <em>, <strong> or <del> tags.
//
// Lost on the way: attributes (classes, styles, ids), colspan and
// rowspan (spanned cells become empty cells), line breaks and blocks in
// headings and table cells (spaces), the difference between header and
// body rows past the first, line breaks in link titles, comments, and
// GFM footnotes (they come back as links and an ordered list). Input
// and output are bounded by FromHTMLOptions.MaxBytes, element depth by
// MaxDepth (deeper content is kept as text), and the empty cells added
// to tables by Options.MaxPaddedCells (past it a table becomes one
// paragraph per row).
//
// # Converting to Markdown
//
// RenderMarkdown writes any tree Parse makes, changed or built in code,
// back as Markdown for the given Options. Parsing its output gives the
// same tree in kinds, text and the fields that carry meaning; source
// positions, setext headings on one line, indented code and link
// reference definitions are not kept (RenderMarkdown lists the details).
// A tree Parse could not have made, such as a link inside a link,
// returns an error wrapping ErrInvalidTree.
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
// InsertBefore, InsertAfter and Unlink, then rendered with RenderHTML or
// RenderMarkdown, or by a custom renderer that walks it (a terminal view,
// a GUI text layout).
//
// # Safety
//
// Raw HTML passes through by default, as the specs require. For untrusted
// input set Options.SafeHTML, which drops raw HTML and links to
// javascript:, vbscript:, file: and non-image data: URLs. Parsing is linear
// in practice: cmark's pathological inputs (deep nesting, unclosed
// brackets, long backtick runs, many references) each parse in well under
// a second. The nodes of one document are bounded (Options.MaxNodes,
// DefaultMaxNodes, 524,288): hostile input can make about one node per
// byte at roughly 350-450 bytes each, so past the bound Parse keeps the
// rest of the source as plain text instead of parsing it, which bounds
// nesting depth too. Other parsing costs grow linearly with the input in
// every pathological case tested, including runs of blank lines in deeply
// nested lists and footnote definitions (as in cmark, a blank line after
// another skips the open containers; 64 KB took about 24 s before
// radlib-go #210 and now takes about 10 ms), but they still grow with the
// input, so a caller should cap the size of untrusted input. The empty
// cells added to pad short table rows are bounded per document as well
// (Options.MaxPaddedCells, DefaultMaxPaddedCells); past that bound a short
// row ends its table and starts a paragraph instead. ParseErr returns
// the same tree as Parse plus an error wrapping ErrTooLarge when either
// bound was reached, so a viewer can say the document is shown in part
// and a converter can refuse it.
//
// RenderMarkdown can write far more than the source of the tree held, as it
// repeats container markers on every line and link destinations at every
// reference; its output is bounded by Options.MaxMarkdownBytes
// (DefaultMaxMarkdownBytes, 32 MiB). RenderHTML repeats destinations too
// and has no bound of its own.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package markdown
