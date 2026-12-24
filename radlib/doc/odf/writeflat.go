package odf

import (
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// WriteFlatText writes d as a flat XML text document (.fodt): what
// WriteText writes, as one XML file with the pictures inside it. Such
// files suit version control and XML tools. A picture used several times
// is held that many times, and at most 512 MiB of pictures are written:
// past that WriteFlatText returns an error wrapping ErrTooLarge. A flat
// file is one part to a reader, so ReadText refuses one over
// Options.MaxPartSize (256 MiB by default, which about 190 MiB of pictures
// reach, as base64 makes them a third larger) unless given a larger one.
// WriteText holds each picture once and apart from the text.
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

// maxInline is the most picture bytes written into a flat file, which is
// built in memory with a copy for each use of a picture.
var maxInline = 1 << 29

// writeFlat writes an office:document holding the given elements.
func writeFlat(w io.Writer, mimetype string, elements ...string) error {
	all := append([]string{xmlHeader + `<office:document ` + xmlns + ` office:version="1.3" office:mimetype="` + mimetype + `">`}, elements...)
	all = append(all, `</office:document>`)
	for _, s := range all {
		if _, err := io.WriteString(w, s); err != nil {
			return err
		}
	}
	return nil
}
