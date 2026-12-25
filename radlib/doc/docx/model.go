package docx

import "time"

// Document is a Word document's content: a list of blocks (paragraphs
// and tables), footnotes and properties. Read returns one; build one by
// hand or with the helper functions (Heading, Para, Text, ...) and Write
// it.
type Document struct {
	// Blocks is the body: *Paragraph and *Table values in order.
	Blocks []Block
	// Footnotes and Endnotes by ID, referred to by Runs with a Footnote
	// or Endnote ID.
	Footnotes, Endnotes map[int][]Block

	// Title, Author, Subject, Created and Modified are the document
	// properties (File > Info in Word); zero values are left out.
	Title, Author, Subject string
	Created, Modified      time.Time

	// PageSize and margins for writing; zero means US Letter with 1 inch
	// margins. Read fills them from the last section.
	PageSize PageSize
	Margins  float64 // points on every side

	// Section is the last section's page setup, headers and footers (all
	// of a one-section document); earlier sections end at paragraphs with
	// a SectionEnd. Read always fills it, with PageSize and Margins (the
	// left margin) equal to its page; odf.ReadText fills it only for some
	// files. When writing, nil writes PageSize and Margins, with no headers
	// or footers; otherwise the page is Section's, except that a PageSize
	// or Margins which was set by hand, or changed since the document was
	// read, wins. So change the page in Section.Page, and in a new
	// Document that takes over a Section leave PageSize and Margins zero.
	Section *Section

	// Comments are the reviewer comments by ID. Runs with CommentStart
	// and CommentEnd mark the text each covers. Read numbers them from 1
	// in the order the document first refers to them (comments it never
	// refers to follow) and keeps the first 65,536; the markers and
	// comments past them are left out. Write writes them with the IDs
	// given (use IDs from 1, as 0 in a Run or in Comment.Parent means
	// none); comment markers and note references inside a comment, which
	// Word does not have, are left out.
	Comments map[int]*Comment

	// readSize and readMargins are PageSize and Margins as a reader set
	// them: only once changed do they win over Section's page.
	readSize    PageSize
	readMargins float64
}

// PageSize is a page size in points.
type PageSize struct {
	Width, Height float64 // in points (1/72 inch)
}

// Common page sizes.
var (
	Letter = PageSize{612, 792}
	A4     = PageSize{595.3, 841.9}
)

// Block is a Paragraph or a Table.
type Block interface{ isBlock() }

// Paragraph is a paragraph: a heading, a list item, a quote or plain
// text, made of runs.
type Paragraph struct {
	// Style is the paragraph style's ID, such as "Heading1", "Quote" or
	// "Title"; "" for the default (Normal).
	Style string
	// StyleName is the style's name ("heading 1"); filled by Read.
	StyleName string
	// Heading is the outline level, 1 to 9, for headings; 0 otherwise.
	// When writing, a Heading without a Style uses "Heading<N>".
	Heading int
	// List makes the paragraph a list item.
	List *List
	// Align is "", "left", "center", "right" or "both" (justified).
	Align string
	// Runs is the paragraph's content.
	Runs []Run

	// SectionEnd, when not nil, ends a section with this paragraph:
	// the section's page setup, headers and footers (Word keeps them in
	// the paragraph's properties). Only paragraphs directly in the body
	// can end a section.
	SectionEnd *Section
}

// List places a paragraph in a list.
type List struct {
	Level   int  // nesting, from 0
	Ordered bool // numbered rather than bulleted
	// ID tells lists apart: consecutive items with the same ID continue
	// one numbering, a new ID restarts it. Read sets it from the
	// document's numbering; when writing, 0 is one list.
	ID int
	// Start is the number an ordered list counts from at this level; 0
	// means 1. When writing, the first item of a list at each level
	// decides it.
	Start int
}

// Run is a stretch of inline content with one formatting: text, an
// image, a break or a footnote reference.
type Run struct {
	// Text is the run's text; "\t" is a tab and "\n" a line break.
	Text string

	// Bold, Italic, Underline, Strike (single or double),
	// Superscript and Subscript are the run's resolved formatting.
	Bold, Italic, Underline, Strike bool
	Superscript, Subscript          bool
	// Code marks a monospaced font (Read recognises the common code
	// fonts; Write uses Consolas).
	Code bool
	// Font is the run's font name when set directly ("" for the style's).
	Font string
	// Color is the text colour as RRGGBB hex, "" for automatic.
	Color string
	// Highlight is a highlight colour name ("yellow"), "" for none.
	Highlight string

	// Link is the target of a hyperlink: a URL, or "#name" for a bookmark
	// in the document.
	Link string

	// Image is an inline picture; Text is empty.
	Image *Image
	// PageBreak is a page break; Text is empty.
	PageBreak bool
	// Footnote and Endnote are the ID of the note this run refers to,
	// 0 for none; such a run has no text.
	Footnote, Endnote int

	// Field is the instruction of a field whose result Text is: "PAGE"
	// (the page number), "NUMPAGES", `DATE \@ "yyyy-MM-dd"` and so on;
	// FieldKeyword gives its keyword. Read sets it, trimmed, for the
	// fields whose keyword is in FieldNames, joining the runs of a result
	// that share their formatting, so a footer's "Page 3 of 9" reads as
	// text with two field runs; other fields (TOC, REF, ...) show their
	// results as plain text. Write writes Field as the
	// instruction with Text as the cached result; neighbouring runs with
	// the same Field are one field's result. A field run is never merged
	// with runs outside its field; Text and Markdown show its Text as
	// plain text.
	Field string

	// CommentStart and CommentEnd are the ID of a comment (see
	// Document.Comments) whose range starts or ends at this run, 0 for
	// none; such a marker run has no text. A comment anchored at a point
	// has a start and an end next to each other.
	CommentStart, CommentEnd int

	// TextBox is the content of a text box or shape anchored at this run
	// (Text is empty). Read keeps text boxes in DrawingML and VML (one of
	// the two Word writes for each box) and nests them at most 8 deep;
	// Write writes a text box (see TextBox). Text and Markdown
	// leave text boxes out, except that Markdown keeps their pictures;
	// TextWith and MarkdownWith include them.
	TextBox *TextBox
}

// TextBox is the content of a text box or shape.
//
// Write writes a rectangular text box in the body, headers and footers.
// Word has no text boxes inside text boxes, footnotes, endnotes or
// comments: there the content is written as ordinary paragraphs after the
// run's paragraph. Comment markers and note references inside a box, which
// Word does not have either, are left out. A picture inside a box is a
// run in the box's Blocks. Markdown without TextOptions.TextBoxes shows it
// in the paragraph the box is anchored in.
//
// Not kept: the outline's width and dashes (Write draws 0.5 points), the
// text's vertical alignment, and wrapping on one side only (it becomes
// both sides). Write takes a Fill that is not a colour as none, an Outline
// that is not one as black, and an unknown value in Float as its default.
// Read sets NoOutline for a box with no border, and then leaves Outline "".
//
// Read takes a box's size, place and look from its DrawingML drawing, and
// from the VML copy only the colours the drawing leaves to the theme. It
// also keeps the file's margins around the text, which Write writes back; a
// box made by hand has Word's default ones (7.2 points left and right, 3.6
// top and bottom).
type TextBox struct {
	Blocks []Block
	// Width and Height are the box's size in points. A zero Width means
	// the width of the text (the column, table or page); a zero Height
	// makes a floating box grow to fit its text, and gives a box in the
	// line a height estimated from its text.
	Width, Height float64
	// Float places the box at a position on the page, with the text
	// wrapping around it; nil puts it in the line, as a large character.
	Float *FloatPosition
	// Fill is the background colour as RRGGBB hex, "" for none.
	Fill string
	// Outline is the border's colour as RRGGBB hex, "" for black.
	Outline string
	// NoOutline draws no border; Outline is then not used.
	NoOutline bool
	// insets are the file's left, top, right and bottom text margins in
	// EMU; nil means Word's defaults.
	insets *[4]int64
}

// FloatPosition places a floating object, today a text box, on the page.
type FloatPosition struct {
	// X and Y are the box's top-left corner, in points from the origin
	// that HFrom and VFrom name.
	X, Y float64
	// HFrom is what X is measured from: OriginDefault is the column.
	// VFrom is what Y is measured from: OriginDefault is the anchoring
	// paragraph.
	HFrom, VFrom Origin
	// HAlign and VAlign align the box within HFrom and VFrom; when set,
	// X or Y is not used. Word aligns vertically only within the margin
	// or page, so VAlign with VFrom OriginDefault means OriginMargin.
	HAlign HAlign
	VAlign VAlign
	// Wrap is how text goes around the box.
	Wrap Wrap
	// Behind puts the box behind the text rather than in front of it.
	Behind bool
}

// Origin is what a floating object's position is measured from: "" (the
// column or the anchoring paragraph), "margin" or "page".
//
// Word has more origins (a side margin, the character, the line). Read
// gives OriginDefault for them, and keeps X or Y as it is in the file,
// except that a position in the left or top margin is one from the page.
// More constants may be added, and Read may then return them.
type Origin string

// Origins of a position.
const (
	OriginDefault Origin = ""       // the column for X, the anchoring paragraph for Y
	OriginMargin  Origin = "margin" // the page's margin
	OriginPage    Origin = "page"   // the page's edge
)

// HAlign is the horizontal alignment of a floating object: "" (placed by
// X), "left", "center" or "right". The text of a paragraph has Align.
//
// Word's "inside" and "outside" (for facing pages) read as "", placed by
// X. More constants may be added, and Read may then return them.
type HAlign string

// Horizontal alignments.
const (
	HAlignNone   HAlign = ""       // placed by X
	HAlignLeft   HAlign = "left"   // at the left
	HAlignCenter HAlign = "center" // in the middle
	HAlignRight  HAlign = "right"  // at the right
)

// VAlign is the vertical alignment of a floating object: "" (placed by
// Y), "top", "center" (the middle, VAlignMiddle) or "bottom".
//
// Word's "inside" and "outside" (for facing pages) read as "", placed by
// Y. More constants may be added, and Read may then return them.
type VAlign string

// Vertical alignments.
const (
	VAlignNone   VAlign = ""       // placed by Y
	VAlignTop    VAlign = "top"    // at the top
	VAlignMiddle VAlign = "center" // in the middle
	VAlignBottom VAlign = "bottom" // at the bottom
)

// Wrap is how text goes around a floating object: "" on both sides,
// "topAndBottom" or "none".
//
// Read gives "" for Word's tight, through and one-sided wrapping. More
// constants may be added, and Read may then return them.
type Wrap string

// Ways text goes around an object.
const (
	WrapBothSides    Wrap = ""             // on both sides of the box
	WrapTopAndBottom Wrap = "topAndBottom" // above and below only
	WrapNone         Wrap = "none"         // the box lies in front of the text, or behind it with Behind
)

// Comment is a reviewer comment.
type Comment struct {
	Author, Initials string
	// Date is when the comment was made; zero when not recorded. Write
	// stores it in UTC to the second. Read takes a time without a zone as
	// UTC.
	Date time.Time
	// Blocks is the comment's text.
	Blocks []Block
	// Parent is the ID in Document.Comments of the comment this one
	// replies to, 0 for a comment of its own. Word threads are one level
	// deep, so Write files a reply to a reply under the first comment. A
	// reply whose ID no run marks is anchored over the same text as the
	// comment it answers, so adding a reply needs no new markers. A Parent
	// that names no comment is ignored.
	Parent int
	// Done marks a comment (and its thread) as resolved.
	Done bool
}

// Image is a picture in the document.
type Image struct {
	// Data is the image file (PNG, JPEG, GIF, ...), nil when read with
	// Options.NoImages. Images that refer to the same part share one
	// backing array; do not modify it.
	Data        []byte
	ContentType string // "image/png", "image/jpeg", ...
	// Width and Height are the displayed size in points.
	Width, Height float64
	// AltText is the description for accessibility.
	AltText string
	// Name is the picture's name in the document ("Picture 1").
	Name string
}

// Table is a table of cells, each holding blocks.
type Table struct {
	// Rows are the table's rows, top to bottom.
	Rows []TableRow
	// Style is the table style's ID ("TableGrid"); filled by Read, used
	// by Write (default: a grid with borders).
	Style string
}

// TableRow is a row of a table.
type TableRow struct {
	// Cells are the row's cells, left to right.
	Cells []TableCell
	// Header repeats the row at the top of each page.
	Header bool
}

// TableCell is a table cell.
type TableCell struct {
	// Blocks is the cell's content: paragraphs and nested tables.
	Blocks []Block
	// Span is the number of grid columns the cell covers (0 or 1 for
	// one).
	Span int
	// Merged marks a cell that continues the cell above it (vertical
	// merge); its Blocks are empty.
	Merged bool
}

func (*Paragraph) isBlock() {}
func (*Table) isBlock()     {}

// Heading returns a heading paragraph (level 1 to 9).
func Heading(level int, text string) *Paragraph {
	return &Paragraph{Heading: level, Runs: []Run{{Text: text}}}
}

// Para returns a paragraph of runs.
func Para(runs ...Run) *Paragraph { return &Paragraph{Runs: runs} }

// ListItem returns a list item paragraph.
func ListItem(level int, ordered bool, runs ...Run) *Paragraph {
	return &Paragraph{List: &List{Level: level, Ordered: ordered}, Runs: runs}
}

// Text returns a plain text run.
func Text(s string) Run { return Run{Text: s} }

// Bold returns a bold text run.
func Bold(s string) Run { return Run{Text: s, Bold: true} }

// Italic returns an italic text run.
func Italic(s string) Run { return Run{Text: s, Italic: true} }

// Code returns a monospaced text run.
func Code(s string) Run { return Run{Text: s, Code: true} }

// Link returns a hyperlink run.
func Link(text, url string) Run { return Run{Text: text, Link: url} }

// Picture returns an image run; width and height are in points (see
// image.DecodeConfig for the pixel size; 72 points is an inch).
func Picture(data []byte, contentType string, width, height float64, alt string) Run {
	return Run{Image: &Image{Data: data, ContentType: contentType, Width: width, Height: height, AltText: alt}}
}

// SimpleTable returns a table of text cells; with header set, the first
// row is a header row.
func SimpleTable(rows [][]string, header bool) *Table {
	t := &Table{}
	for i, r := range rows {
		row := TableRow{Header: header && i == 0}
		for _, c := range r {
			run := Run{Text: c, Bold: header && i == 0}
			row.Cells = append(row.Cells, TableCell{Blocks: []Block{Para(run)}})
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// Add appends blocks to the document.
func (d *Document) Add(blocks ...Block) { d.Blocks = append(d.Blocks, blocks...) }
