package epub

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// newDecoder returns a decoder of one of a book's XML or XHTML files. It
// refuses a tag with more attributes than any document has (see
// opc.GuardXML).
func newDecoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(opc.GuardXML(bytes.NewReader(data)))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader
	return d
}

// xmlCount counts what XML holds against a budget of nodes (see
// opc.NodeBudget): a few bytes of the file can stand for gigabytes of it.
type xmlCount struct{ limit, elements, tokens, attrs int }

// add counts a token and reports whether the budget still holds: as many
// elements as the budget, with a few runs of text and attributes for each.
func (c *xmlCount) add(tok xml.Token) bool {
	c.tokens++
	if t, ok := tok.(xml.StartElement); ok {
		c.elements++
		c.attrs += len(t.Attr)
	}
	return c.elements <= c.limit && c.tokens/4 <= c.limit && c.attrs/3 <= c.limit
}

var errTooManyNodes = fmt.Errorf("%w: XML has more nodes than a file of this size may", ErrTooLarge)

// check returns an error matching ErrTooLarge for XML that costs far more
// to read than the file's size accounts for. Other faults are left to
// whatever parses it.
func (b *Book) check(data []byte) error {
	d, c := newDecoder(data), xmlCount{limit: b.nodes}
	for {
		// RawToken: nothing here needs matching tags or namespaces.
		tok, err := d.RawToken()
		if errors.Is(err, opc.ErrTooLarge) {
			return fmt.Errorf("%w: %w", ErrTooLarge, err)
		}
		if err != nil {
			return nil
		}
		if b.nodes != math.MaxInt && !c.add(tok) {
			return errTooManyNodes
		}
	}
}

// textError is the error of reading a content document's text: only XML
// past a limit is one, as text is taken from broken documents as far as
// they go.
func textError(err error) error {
	if err == io.EOF || !errors.Is(err, opc.ErrTooLarge) {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrTooLarge, err)
}
