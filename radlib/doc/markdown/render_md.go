package markdown

import (
	"errors"
	"fmt"
	"io"
)

// ErrInvalidTree is wrapped by the error RenderMarkdown returns for a
// tree that has no Markdown form, such as a Link inside a Link.
var ErrInvalidTree = errors.New("markdown: tree has no Markdown form")

// RenderMarkdown writes doc, a Document node, as Markdown for the syntax
// opt enables; nil means GFM, as for Parse. Pass the options the tree is
// meant for. It writes every kind Parse makes, and doc is not changed.
//
// Parsing the output with the same opt gives a tree equal to doc in node
// kinds, text, heading levels, link and image destinations and titles,
// code block info strings, list kind, start and tightness, task marks,
// table alignment and footnote labels. Not kept: source positions, list
// markers that would join two lists or form a thematic break (another
// bullet or delimiter is used), setext headings on one line (written as
// ATX headings; a level 1 or 2 heading with a line break stays setext),
// indented code (written fenced) and link reference definitions (links
// are written inline). A soft or hard line break in a heading of level 3
// to 6 or in a table cell is written as a space, as is a line ending in
// raw HTML there. Characters Markdown would read as markup are
// backslash-escaped, and a space or tab that a line's start would drop is
// written as a character reference, as is a letter or digit that would
// otherwise keep emphasis beside it from opening or closing. White space
// at the end of a line or block is left out.
//
// Some lines would be read as something else, and are written another
// way: the later lines of raw HTML that goes over a line break are
// indented by four, so none starts a block; a "|" ending a setext heading
// is escaped, so "---" under it makes no table; and a link starting a
// paragraph that would read as a link reference definition has its
// destination on the next line, or failing that is written as a raw <a>
// tag. In a tight list item, two blocks that would be read as one (Parse
// makes them when it drops a definition between them) are kept apart,
// with opt.Footnotes, by an unreferenced footnote definition, which is
// dropped in turn.
//
// Exceptions, as for FromHTML: with opt.Autolinks, text that looks like
// a web or e-mail address becomes a link when parsed, as its text cannot
// be escaped; emphasis that Markdown cannot delimit is written as raw
// <em>, <strong> or <del> tags. Nodes the syntax cannot express are
// written as raw HTML: strikethrough without opt.Strikethrough, tables
// without opt.Tables, task marks without opt.TaskLists, and footnote
// references without opt.Footnotes, whose definitions are then written
// at the end, after a thematic break, as an ordered list. A footnote definition no reference points to
// is dropped when the output is parsed.
//
// Some trees have no Markdown form, so they come back different. Parse
// itself makes these:
//   - white space at the end of a line or block, except before a hard
//     break, and a soft break at the start of a paragraph or right after
//     another break (both are left out);
//   - an empty paragraph, and a paragraph starting with raw HTML that,
//     written alone, starts an HTML block;
//   - an HTML block that starts with white space right after a list
//     (it joins the list), or one of types 1 to 5 without its end
//     ("<!--" with no "-->"), which runs on into what follows;
//   - a second footnote definition with the same label;
//   - after Parse drops a definition (an unreferenced footnote or a
//     link reference) from a list item: a loose list of one item holding
//     one block (written tight) and, without opt.Footnotes, two block
//     quotes in a row in a tight item (written as one), or a list whose
//     first item is empty right after a paragraph in a tight item.
//
// A tree Parse could not have made returns an error wrapping
// ErrInvalidTree and writes nothing: doc not a Document, a block inside
// an inline or an inline directly inside a container block, a Link
// inside a Link, an Item outside a List, a Heading level outside 1 to 6,
// an empty Code span or emphasis, a List without ListData, or an ordered
// list start outside 0 to 999999999. Output over opt.MaxMarkdownBytes
// (32 MiB by default) returns an error wrapping ErrTooLarge and writes
// nothing. An error from w is returned as is.
func RenderMarkdown(w io.Writer, doc *Node, opt *Options) error {
	o := GFM
	if opt != nil {
		o = *opt
	}
	if err := validTree(doc); err != nil {
		return err
	}
	limit := o.MaxMarkdownBytes
	if limit == 0 {
		limit = DefaultMaxMarkdownBytes
	}
	b, err := writeAll(doc, &o, limit)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// validTree reports why doc has no Markdown form, or nil.
func validTree(doc *Node) error {
	if doc == nil || doc.Kind != Document {
		return fmt.Errorf("%w: the root is not a Document", ErrInvalidTree)
	}
	var err error
	doc.Walk(func(n *Node, entering bool) bool {
		if err != nil || !entering {
			return err == nil
		}
		if n != doc {
			if e := checkChild(n.Parent, n); e != "" {
				err = fmt.Errorf("%w: %s", ErrInvalidTree, e)
				return false
			}
		}
		switch n.Kind {
		case Link:
			// An image's text may hold a link, even inside a link, and
			// a link's text an autolink.
			if autolinkForm(n) != "" {
				break
			}
			for p := n.Parent; p != nil; p = p.Parent {
				if p.Kind == Image {
					break
				}
				if p.Kind == Link {
					err = fmt.Errorf("%w: a link inside a link", ErrInvalidTree)
					return false
				}
			}
		case Heading:
			if n.Level < 1 || n.Level > 6 {
				err = fmt.Errorf("%w: heading level %d", ErrInvalidTree, n.Level)
			}
		case Code:
			if n.Literal == "" {
				err = fmt.Errorf("%w: an empty code span", ErrInvalidTree)
			}
		case Emph, Strong, Strikethrough:
			if firstReal(n) == nil {
				err = fmt.Errorf("%w: empty %s", ErrInvalidTree, n.Kind)
			}
		case List:
			if n.List == nil {
				err = fmt.Errorf("%w: a list without ListData", ErrInvalidTree)
			} else if n.List.Ordered && (n.List.Start < 0 || n.List.Start > 999999999) {
				err = fmt.Errorf("%w: list start %d", ErrInvalidTree, n.List.Start)
			}
		}
		if !n.canHaveChildren() && n.FirstChild != nil {
			err = fmt.Errorf("%w: %s with children", ErrInvalidTree, n.Kind)
		}
		if n.Kind > FootnoteReference {
			err = fmt.Errorf("%w: unknown kind %d", ErrInvalidTree, n.Kind)
		}
		return err == nil
	})
	return err
}

// checkChild says why c cannot be a child of p, or "".
func checkChild(p, c *Node) string {
	bad := func() string { return fmt.Sprintf("%s inside %s", c.Kind, p.Kind) }
	switch p.Kind {
	case Document, BlockQuote, Item, FootnoteDefinition:
		switch c.Kind {
		case Item, TableRow, TableCell, Document:
			return bad()
		}
		if !c.Kind.IsBlock() {
			return bad()
		}
	case List:
		if c.Kind != Item {
			return bad()
		}
	case Table:
		if c.Kind != TableRow {
			return bad()
		}
	case TableRow:
		if c.Kind != TableCell {
			return bad()
		}
	default:
		// Paragraph, Heading, TableCell and the inline containers hold
		// inlines.
		if c.Kind.IsBlock() {
			return bad()
		}
	}
	return ""
}
