package odf

import (
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// WriteFlatText writes d as a flat XML text document (.fodt): what
// WriteText writes, as one XML file with the pictures inside it. Such
// files suit version control and XML tools. A picture used several times
// is held that many times; past 512 MiB of pictures WriteFlatText returns
// an error wrapping ErrTooLarge.
//
// Experimental: new in 0.5.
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

// writeFlat writes an office:document holding the given elements.
func writeFlat(w io.Writer, mimetype string, elements ...string) error {
	all := append([]string{xmlHeader + `<office:document ` + xmlns + ` office:version="1.3" office:mimetype="` + mimetype + `">`}, elements...)
	for _, s := range append(all, `</office:document>`) {
		if _, err := io.WriteString(w, s); err != nil {
			return err
		}
	}
	return nil
}
