package xlsx

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// CellImage is a picture that is a cell's value, as Excel 365's "Place in
// Cell" makes: it moves, sorts and filters with the cell and is scaled to
// fit it. (A picture placed over the cells is an Image.)
//
// Give a CellImage or *CellImage to WriteRow as a value, alone or in a
// Styled. Only Excel 365 shows it: older Excel, LibreOffice and most other
// programs show #VALUE! in the cell. Reading the cells of such a sheet
// gives an Error cell with the value "#VALUE!"; Sheet.CellImages gives the
// pictures.
//
// WriteRow refuses a picture that is not a PNG or JPEG or whose AltText is
// over 32,767 characters, and a workbook holds at most 65,536 different
// pictures (by data and AltText; past that WriteRow returns an error
// wrapping ErrTooLarge). Any number of cells may show one of them.
type CellImage struct {
	// Col and Row are the cell, filled by Sheet.CellImages; WriteRow
	// places the picture by its position among the values and ignores
	// them.
	Col, Row int
	// Data is a PNG or JPEG file. It is nil when read with
	// Options.NoImages.
	Data []byte
	// ContentType is the MIME type; WriteRow takes it from the data.
	ContentType string
	// AltText describes the picture for screen readers.
	AltText string
}

const (
	nsRichData    = "http://schemas.microsoft.com/office/spreadsheetml/2017/richdata"
	relMetadata   = relBase + "sheetMetadata"
	relValueRel   = "http://schemas.microsoft.com/office/2022/10/relationships/richValueRel"
	relRichValue  = "http://schemas.microsoft.com/office/2017/06/relationships/rdRichValue"
	relStructure  = "http://schemas.microsoft.com/office/2017/06/relationships/rdRichValueStructure"
	relValueTypes = "http://schemas.microsoft.com/office/2017/06/relationships/rdRichValueTypes"
	xmlDecl       = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	// maxAltText is the longest description of a picture written, in
	// UTF-16 units.
	maxAltText = 32767
)

// cellPicture is one rich value: a picture and its description.
type cellPicture struct {
	media *mediaPart
	ext   string
	alt   string
}

// rowPictures registers the pictures among a row's values and returns the
// number of each, in column order. On an error it registers none.
func (s *SheetWriter) rowPictures(values []any) ([]int, error) {
	var out []int
	before := len(s.w.pictures)
	for _, v := range values {
		if sv, ok := v.(Styled); ok {
			v = sv.Value
		}
		var img CellImage
		switch x := v.(type) {
		case CellImage:
			img = x
		case *CellImage:
			if x == nil {
				continue
			}
			img = *x
		default:
			continue
		}
		var n int
		var err error
		n, err = s.w.addPicture(img)
		if err != nil {
			for _, p := range s.w.pictures[before:] {
				delete(s.w.pictureIdx, p)
			}
			s.w.pictures = s.w.pictures[:before]
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// addPicture returns the number, from 1, of the workbook's rich value for
// the picture, adding one when it is new.
func (w *Writer) addPicture(img CellImage) (int, error) {
	_, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil {
		return 0, fmt.Errorf("xlsx: cell image: %w", err)
	}
	if format != "png" && format != "jpeg" {
		return 0, fmt.Errorf("xlsx: image format %s is not PNG or JPEG", format)
	}
	if utf16Len(img.AltText) > maxAltText {
		return 0, errors.New("xlsx: image description too long")
	}
	h := sha256.Sum256(img.Data)
	mp := w.mediaParts[h]
	if mp == nil {
		mp = &mediaPart{data: bytes.Clone(img.Data)}
		if w.mediaParts == nil {
			w.mediaParts = map[[sha256.Size]byte]*mediaPart{}
		}
		w.mediaParts[h] = mp
	}
	key := cellPicture{media: mp, ext: format, alt: img.AltText}
	n, ok := w.pictureIdx[key]
	if !ok {
		if len(w.pictures) >= maxImages {
			return 0, fmt.Errorf("%w: too many images", ErrTooLarge)
		}
		w.pictures = append(w.pictures, key)
		n = len(w.pictures)
		if w.pictureIdx == nil {
			w.pictureIdx = map[cellPicture]int{}
		}
		w.pictureIdx[key] = n
	}
	return n, nil
}

// pictureCell writes a cell whose value is the workbook's picture n.
func (s *SheetWriter) pictureCell(col, row, n int, st *Style) {
	s.maxCol = max(s.maxCol, col)
	// vm counts the value metadata blocks from 1.
	s.buf.WriteString(`<c r="` + CellName(col, row) + `"` + s.styleAttr(st, false, false) + ` t="e" vm="` + strconv.Itoa(n) + `"><v>#VALUE!</v></c>`)
}

// writeCellImages writes the parts that hold the pictures in cells:
// metadata that points each cell at a rich value, the rich values, and
// the images they name.
func (w *Writer) writeCellImages(p *opc.Writer) error {
	n := len(w.pictures)
	p.AddRel("xl/workbook.xml", relMetadata, "xl/metadata.xml", false)
	p.AddRel("xl/workbook.xml", relValueRel, "xl/richData/richValueRel.xml", false)
	p.AddRel("xl/workbook.xml", relRichValue, "xl/richData/rdrichvalue.xml", false)
	p.AddRel("xl/workbook.xml", relStructure, "xl/richData/rdrichvaluestructure.xml", false)
	p.AddRel("xl/workbook.xml", relValueTypes, "xl/richData/rdRichValueTypes.xml", false)

	var meta, values, rels bytes.Buffer
	meta.WriteString(xmlDecl + `<metadata xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:xlrd="` + nsRichData + `">` +
		`<metadataTypes count="1"><metadataType name="XLRICHVALUE" minSupportedVersion="120000" copy="1" pasteAll="1" pasteValues="1" merge="1" splitFirst="1" rowColShift="1" clearFormats="1" clearComments="1" assign="1" coerce="1"/></metadataTypes>`)
	fmt.Fprintf(&meta, `<futureMetadata name="XLRICHVALUE" count="%d">`, n)
	for i := range n {
		fmt.Fprintf(&meta, `<bk><extLst><ext uri="{3e2802c4-a4d2-4d8b-9148-e3be6c30e623}"><xlrd:rvb i="%d"/></ext></extLst></bk>`, i)
	}
	fmt.Fprintf(&meta, `</futureMetadata><valueMetadata count="%d">`, n)
	for i := range n {
		fmt.Fprintf(&meta, `<bk><rc t="1" v="%d"/></bk>`, i)
	}
	meta.WriteString(`</valueMetadata></metadata>`)

	fmt.Fprintf(&values, `%s<rvData xmlns="%s" count="%d">`, xmlDecl, nsRichData, n)
	rels.WriteString(xmlDecl + `<richValueRels xmlns="http://schemas.microsoft.com/office/spreadsheetml/2022/richvaluerel" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	// Each image part is listed once in richValueRel.
	index := map[*mediaPart]int{}
	var parts []*mediaPart
	for _, pic := range w.pictures {
		i, ok := index[pic.media]
		if !ok {
			i = len(index)
			index[pic.media] = i
			if pic.media.name == "" {
				w.media++
				pic.media.name = fmt.Sprintf("xl/media/image%d.%s", w.media, pic.ext)
				parts = append(parts, pic.media)
			}
			id := p.AddRel("xl/richData/richValueRel.xml", opc.RelImage, pic.media.name, false)
			fmt.Fprintf(&rels, `<rel r:id="%s"/>`, id)
		}
		// 5 is Excel's CalcOrigin for a picture placed by hand.
		if pic.alt == "" {
			fmt.Fprintf(&values, `<rv s="0"><v>%d</v><v>5</v></rv>`, i)
		} else {
			fmt.Fprintf(&values, `<rv s="1"><v>%d</v><v>5</v><v>%s</v></rv>`, i, escapeCellText(pic.alt))
		}
	}
	values.WriteString("</rvData>")
	rels.WriteString("</richValueRels>")

	const keys = `<k n="_rvRel:LocalImageIdentifier" t="i"/><k n="CalcOrigin" t="i"/>`
	structure := xmlDecl + `<rvStructures xmlns="` + nsRichData + `" count="2"><s t="_localImage">` + keys + `</s><s t="_localImage">` + keys + `<k n="Text" t="s"/></s></rvStructures>`
	var types strings.Builder
	types.WriteString(xmlDecl + `<rvTypesInfo xmlns="http://schemas.microsoft.com/office/spreadsheetml/2017/richdata2" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="x" xmlns:x="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><global><keyFlags>` +
		`<key name="_Self"><flag name="ExcludeFromFile" value="1"/><flag name="ExcludeFromCalcComparison" value="1"/></key>`)
	for _, k := range []string{"_DisplayString", "_Flags", "_Format", "_SubLabel", "_Attribution", "_Icon", "_Display", "_CanonicalPropertyNames", "_ClassificationId"} {
		types.WriteString(`<key name="` + k + `"><flag name="ExcludeFromCalcComparison" value="1"/></key>`)
	}
	types.WriteString(`</keyFlags></global></rvTypesInfo>`)

	for _, part := range []struct {
		name, ct string
		data     []byte
	}{
		{"xl/metadata.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheetMetadata+xml", meta.Bytes()},
		{"xl/richData/richValueRel.xml", "application/vnd.ms-excel.richvaluerel+xml", rels.Bytes()},
		{"xl/richData/rdrichvalue.xml", "application/vnd.ms-excel.rdrichvalue+xml", values.Bytes()},
		{"xl/richData/rdrichvaluestructure.xml", "application/vnd.ms-excel.rdrichvaluestructure+xml", []byte(structure)},
		{"xl/richData/rdRichValueTypes.xml", "application/vnd.ms-excel.rdrichvaluetypes+xml", []byte(types.String())},
	} {
		if err := create(p, part.name, part.ct, part.data); err != nil {
			return err
		}
	}
	for _, m := range parts {
		ct := "image/png"
		if strings.HasSuffix(m.name, ".jpeg") {
			ct = "image/jpeg"
		}
		if err := create(p, m.name, ct, m.data); err != nil {
			return err
		}
	}
	return nil
}

// Reading.

// CellImages returns the pictures that are values of the sheet's cells
// (not those placed over them, which Images returns), in file order. The
// sheet and the parts describing the pictures are read on each call, with
// the limits of Images, except that it reads up to 1,048,576 pictured cells
// (MaxRows). Cells that hold the same picture share its Data: copy it before
// changing it.
func (s *Sheet) CellImages() ([]CellImage, error) {
	rich, err := s.wb.richImages()
	if err != nil || len(rich) == 0 {
		return nil, err
	}
	pkg := s.wb.pkg
	rc, err := pkg.OpenXML(s.part)
	if err != nil {
		return nil, partErr("part", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	rd := &drawingReader{data: map[string][]byte{}, budget: s.wb.maxPart}
	var out []CellImage
	// The pictures and files this call has met.
	seen := map[*richImage]bool{}
	files := map[*richFile]cellFile{}
	row, col := -1, -1
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, partErr("sheet", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "row":
			if n, err := strconv.Atoi(attr(se, "r")); err == nil {
				row = n - 1
			} else {
				row++
			}
			col = -1
		case "c":
			// Cells without a reference follow the one before.
			col++
			if c, r, err := ParseCell(attr(se, "r")); err == nil {
				col, row = c, r
			}
			vm, err := strconv.Atoi(attr(se, "vm"))
			if err != nil || vm < 1 || vm > len(rich) || rich[vm-1] == nil || row < 0 || row >= MaxRows || col >= MaxCols {
				continue
			}
			// Not the limit of Images: one icon down a long sheet is
			// ordinary, and cells share what costs memory.
			if len(out) >= MaxRows {
				return out, fmt.Errorf("%w: more than %d images", ErrTooLarge, MaxRows)
			}
			// What the cells share counts, and is read, once.
			pic := rich[vm-1]
			if !seen[pic] {
				seen[pic] = true
				if rd.budget -= int64(len(pic.alt)); rd.budget < 0 {
					return out, fmt.Errorf("%w: image data past %d bytes", ErrTooLarge, s.wb.maxPart)
				}
			}
			file, ok := files[pic.file]
			if !ok {
				file.contentType = pkg.ContentType(pic.file.part)
				if !s.wb.noImages {
					b, ok := rd.data[partKey(pic.file.part)]
					if !ok {
						if b, err = rd.read(pkg, pic.file.part); err != nil {
							if errors.Is(err, ErrTooLarge) {
								err = fmt.Errorf("%w: image data past %d bytes", ErrTooLarge, s.wb.maxPart)
							}
							return out, err
						}
						rd.data[partKey(pic.file.part)] = b
					}
					file.data = b
				}
				files[pic.file] = file
			}
			out = append(out, CellImage{Col: col, Row: row, AltText: pic.alt, ContentType: file.contentType, Data: file.data})
		}
	}
}

// richImage is the picture of one rich value.
type richImage struct {
	file *richFile
	alt  string
}

// richFile is the image part of one relationship, which many rich values
// can share. Its name may be long: it is looked up once.
type richFile struct {
	part string
}

// cellFile is what one CellImages call has of a richFile.
type cellFile struct {
	contentType string
	data        []byte
}

// readRichImages returns the pictures of the workbook's value metadata blocks:
// the one at vm-1, or nil, for a cell's vm attribute; none when the
// workbook has no pictures in cells. Blocks naming the same rich value
// share its richImage.
func (wb *Workbook) readRichImages() ([]*richImage, error) {
	if wb.metadataPart == "" || wb.valueRelPart == "" || wb.richValuePart == "" || wb.structurePart == "" {
		return nil, nil
	}
	read := func(part string, v any) error {
		b, err := wb.pkg.ReadXML(part)
		if err != nil {
			return partErr("part", err)
		}
		if err := xml.Unmarshal(b, v); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrFormat, part, err)
		}
		return nil
	}
	var meta struct {
		Types []struct {
			Name string `xml:"name,attr"`
		} `xml:"metadataTypes>metadataType"`
		Future []struct {
			Name   string `xml:"name,attr"`
			Blocks []struct {
				Rvb *struct {
					I int `xml:"i,attr"`
				} `xml:"extLst>ext>rvb"`
			} `xml:"bk"`
		} `xml:"futureMetadata"`
		Values []struct {
			Rc []struct {
				T int `xml:"t,attr"`
				V int `xml:"v,attr"`
			} `xml:"rc"`
		} `xml:"valueMetadata>bk"`
	}
	var values struct {
		Rv []struct {
			S int      `xml:"s,attr"`
			V []string `xml:"v"`
		} `xml:"rv"`
	}
	var structures struct {
		S []struct {
			T string `xml:"t,attr"`
			K []struct {
				N string `xml:"n,attr"`
			} `xml:"k"`
		} `xml:"s"`
	}
	var rels struct {
		Rel []struct {
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"rel"`
	}
	for _, p := range []struct {
		part string
		v    any
	}{{wb.metadataPart, &meta}, {wb.richValuePart, &values}, {wb.structurePart, &structures}, {wb.valueRelPart, &rels}} {
		if err := read(p.part, p.v); err != nil {
			return nil, err
		}
	}
	files := map[string]*richFile{}
	list, err := wb.pkg.Rels(wb.valueRelPart)
	if err != nil {
		return nil, partErr("part", err)
	}
	for _, r := range list {
		if !r.External && r.HasType("/image") && wb.pkg.Has(r.Target) {
			files[r.ID] = &richFile{part: r.Target}
		}
	}
	// The places of each structure's keys that matter.
	type shape struct{ image, alt int }
	shapes := make([]shape, len(structures.S))
	for i, s := range structures.S {
		shapes[i] = shape{-1, -1}
		if s.T != "_localImage" {
			continue
		}
		for j, k := range s.K {
			switch k.N {
			case "_rvRel:LocalImageIdentifier":
				shapes[i].image = j
			case "Text":
				shapes[i].alt = j
			}
		}
	}
	// Each relationship and rich value is resolved once: any number of
	// blocks and cells can name one.
	relFiles := make([]*richFile, len(rels.Rel))
	for i, r := range rels.Rel {
		for _, a := range r.Attrs {
			if a.Name.Local == "id" {
				relFiles[i] = files[a.Value]
			}
		}
	}
	resolve := func(n int) *richImage {
		rv := values.Rv[n]
		if rv.S < 0 || rv.S >= len(shapes) {
			return nil
		}
		sh := shapes[rv.S]
		if sh.image < 0 || sh.image >= len(rv.V) {
			return nil
		}
		j, err := strconv.Atoi(strings.TrimSpace(rv.V[sh.image]))
		if err != nil || j < 0 || j >= len(relFiles) || relFiles[j] == nil {
			return nil
		}
		pic := &richImage{file: relFiles[j]}
		// An escaped character takes up to 7 bytes.
		if sh.alt >= 0 && sh.alt < len(rv.V) && len(rv.V[sh.alt]) <= 7*maxAltText {
			pic.alt = unescapeX(rv.V[sh.alt])
		}
		return pic
	}
	pics := make([]*richImage, len(values.Rv))
	resolved := make([]bool, len(values.Rv))
	richType := 0
	for i, t := range meta.Types {
		if t.Name == "XLRICHVALUE" {
			richType = i + 1
		}
	}
	for _, f := range meta.Future {
		if f.Name != "XLRICHVALUE" {
			continue
		}
		out := make([]*richImage, len(meta.Values))
		for i, bk := range meta.Values {
			for _, rc := range bk.Rc {
				if rc.T != richType || rc.V < 0 || rc.V >= len(f.Blocks) || f.Blocks[rc.V].Rvb == nil {
					continue
				}
				n := f.Blocks[rc.V].Rvb.I
				if n < 0 || n >= len(values.Rv) {
					continue
				}
				if !resolved[n] {
					pics[n], resolved[n] = resolve(n), true
				}
				if pics[n] != nil {
					out[i] = pics[n]
				}
			}
		}
		// A workbook has one such list; more would cost the blocks' count
		// times theirs.
		return out, nil
	}
	return nil, nil
}
