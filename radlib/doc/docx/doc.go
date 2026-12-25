// Package docx reads and writes Word documents (.docx, Office Open XML
// WordprocessingML) and converts them to and from Markdown.
//
// The package works with a document's content, not its layout: a
// Document is a list of blocks (paragraphs and tables) made of runs of
// formatted text, plus footnotes, endnotes and properties. That is what
// text extraction, search indexing, previews, import and export need,
// and it keeps building a document short:
//
//	d := &docx.Document{Title: "Report"}
//	d.Add(
//		docx.Heading(1, "Summary"),
//		docx.Para(docx.Text("Sales rose "), docx.Bold("12%"), docx.Text(".")),
//		docx.ListItem(0, false, docx.Text("North")),
//		docx.SimpleTable([][]string{{"Region", "Sales"}, {"North", "40"}}, true),
//	)
//	err := d.Write(file)
//
// # Reading
//
// Read and ReadFile resolve each run's formatting through the document's
// styles (document defaults, paragraph and character style chains,
// direct formatting), so Bold or Italic mean what Word shows. Headings
// come from heading styles or outline levels; list items from the
// numbering definitions, with their level, kind and start number.
// Hyperlinks (including HYPERLINK fields), images (DrawingML and VML),
// tables with merged cells, footnotes, endnotes, drop caps, symbol
// fonts, tracked changes (insertions kept, deletions dropped) and field
// results are handled. Document.Text gives plain text and
// Document.Markdown gives GitHub Flavored Markdown.
//
// # Writing
//
// Document.Write produces a file that follows the schema's element
// order, which Word insists on (LibreOffice, pandoc and python-docx read
// it back in the tests): headings with bookmarks (so "#slug" links work), bulleted
// and numbered lists, character formatting, colours and highlights,
// hyperlinks, inline images (sized from the image when no size is
// given), tables with header rows and merged cells, footnotes, endnotes,
// page breaks, page size and margins. The styles it defines (Title,
// Heading1-9, Quote, SourceCode, ListParagraph and the table and link
// styles) can be restyled in Word like any other.
//
// # Markdown
//
// FromMarkdown builds a Document from Markdown with the doc/markdown
// parser, so Markdown can be exported to Word; Document.Markdown goes the
// other way. Converting Markdown to a document and back gives the same
// Markdown for the constructs both sides share.
//
// # Sections, headers and footers
//
// A document is divided into sections, each with its own page setup
// (size, orientation, margins) and headers and footers (default, first
// page and even pages). Read fills Document.Section with the last one and
// Paragraph.SectionEnd with each earlier one, resolving Word's
// inheritance so each section carries the headers it shows; page-number
// and date fields in them are runs with Run.Field set. Write writes them
// back. Text and Markdown leave headers and footers out. (Experimental:
// new in 0.3.)
//
// # Comments and text boxes
//
// Reviewer comments are Document.Comments, with the text each covers
// marked by runs with CommentStart and CommentEnd; Read and Write handle
// them, with replies (Comment.Parent) and the resolved state
// (Comment.Done). (Experimental: new in 0.3; replies and Done in 0.6.)
//
// The text of text boxes and shapes is in runs with a TextBox. Write
// writes a rectangular text box, in the line or floating at a position,
// with a fill and an outline (TextBox.Width, Height, Float, Fill and
// Outline; Read fills them for a single box). Text and Markdown leave
// comments and text boxes out (Markdown keeps the pictures in boxes);
// TextWith and MarkdownWith with TextOptions.TextBoxes include text boxes. (Experimental: new in 0.3;
// writing boxes and their geometry in 0.6.)
//
// # Columns and page borders
//
// Section.Columns lays a section out in equal or unequal columns, and
// Section.Borders draws lines around its pages. (Experimental: new in
// 0.6.)
//
// Not supported: writing shapes other than text boxes, linked or grouped
// text boxes, column breaks, picture page borders, line numbers, charts,
// equations (their text is skipped), embedded objects, the binary .doc
// format and encrypted files.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package docx
