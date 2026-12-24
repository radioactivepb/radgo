package odf

import (
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// WriteFlatText writes d as a flat XML text document (.fodt): what
// WriteText writes, as one XML file with the pictures inside it. Such
// files suit version control and XML tools. A picture used several times
// is held that many times. A flat file is one part to a reader, so one of
// more than 256 MiB, which ReadText would refuse with the default
// Options, is not written: WriteFlatText returns an error wrapping
// ErrTooLarge. WriteText, which holds each picture once and apart from
// the text, takes such a document.
//
// Experimental: new in 0.6.
func WriteFlatText(w io.Writer, d *docx.Document) error {
	tw, body, err := writeTextParts(d, true)
	if err != nil {
		return err
	}
	master := tw.master()
	if tw.err != nil {
		return tw.err
	}
	var auto strings.Builder
	auto.WriteString(tw.auto.String())
	tw.listStyleXML(&auto)
	auto.WriteString(master.auto)
	return writeFlat(w, "application/vnd.oasis.opendocument.text",
		metaElement(tw.metaValues()), tw.fontDecls(), tw.commonStyles(),
		`<office:automatic-styles>`, auto.String(), `</office:automatic-styles>`, master.pages,
		`<office:body><office:text>`, body, `</office:text></office:body>`)
}

// maxFlat is the size of the largest flat file written: what a reader
// takes by default.
var maxFlat = defaultMaxPartSize

// writeFlat writes an office:document holding the given elements.
func writeFlat(w io.Writer, mimetype string, elements ...string) error {
	all := append([]string{xmlHeader + `<office:document ` + xmlns + ` office:version="1.3" office:mimetype="` + mimetype + `">`}, elements...)
	all = append(all, `</office:document>`)
	size := 0
	for _, s := range all {
		size += len(s)
	}
	if size > maxFlat {
		return fmt.Errorf("%w: a flat file of %d bytes, more than the %d a reader takes by default", ErrTooLarge, size, maxFlat)
	}
	for _, s := range all {
		if _, err := io.WriteString(w, s); err != nil {
			return err
		}
	}
	return nil
}
