// Package rtf reads Rich Text Format documents (.rtf), as written by
// Word, WordPad, LibreOffice, TextEdit and many other programs, into
// the doc/docx document model. That gives plain text, Markdown and DOCX
// output for free:
//
//	d, err := rtf.ReadFile("letter.rtf", nil)
//	if err != nil { ... }
//	fmt.Print(d.Markdown(nil)) // or d.Text(), or d.Write(f) for .docx
//
// It reads paragraphs with bold, italic, underline, strikethrough,
// superscript, subscript, colour and code fonts; headings (from heading
// styles and outline levels) and alignment; bulleted and numbered lists
// (Word 97+ list tables and Word 95/WordPad \pn lists); tables with
// merged cells, header rows, and nested tables flattened into their
// cell; hyperlinks; PNG, JPEG, EMF and WMF pictures, including picture
// shapes; footnotes and endnotes; the title, author, subject and dates
// from the info group; and the page size.
//
// Text is decoded from \u escapes and from the code page of the
// document (\ansicpg, \mac, \pc, \pca) or of the font (\fcharset,
// \cpg): the Windows code pages, Shift_JIS, GBK, Big5, EUC-KR, Mac Roman
// and DOS 437, 850 and 866. Tracked deletions and hidden text are left
// out, as Word shows a document with changes accepted.
//
// Not read: headers and footers, comments, text boxes and other drawing
// objects, fields other than hyperlinks (their last shown result is
// kept), the Symbol font's private characters, and DIB/bitmap pictures.
// WMF pictures are standard metafiles without the placeable header.
// Writing RTF is not supported: write DOCX with doc/docx instead.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package rtf
