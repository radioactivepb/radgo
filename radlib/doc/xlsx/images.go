package xlsx

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // image sizes for AddImage
	_ "image/png"
	"io"
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Image is a picture on a sheet.
type Image struct {
	Anchor Anchor
	// Data is the image file. It is nil with Options.NoImages. Images
	// that use the same part share one Data slice, on one sheet or on
	// several: copy it before changing it.
	Data []byte
	// ContentType is the MIME type, such as "image/png". AddImage takes ""
	// as "look at the data" and refuses a type that does not match it.
	ContentType string
	// Name is the picture's name in Excel's selection pane; AltText is
	// its description for screen readers.
	Name, AltText string
}

// Anchor places an image. From is its top-left corner. A two-cell
// anchor sets To (the bottom-right corner) and leaves Width and Height
// 0; a one-cell anchor leaves To nil and sets Width and Height, in
// points. An absolute anchor has Absolute set, its position in From.DX
// and From.DY (From.Col and From.Row are 0) and its size in Width and
// Height.
type Anchor struct {
	From          Marker
	To            *Marker
	Width, Height float64
	Absolute      bool
}

// Marker is a point on a sheet: a cell (0-based) and an offset inside it
// in points.
type Marker struct {
	Col, Row int
	DX, DY   float64
}

const (
	emuPerPoint = 12700
	// maxImages caps the images read from, or added to, one sheet.
	maxImages = 1 << 16
	// maxEMU is the largest offset or size read or written, in EMU
	// (about 2.7 km): larger values are not real drawings.
	maxEMU = 1 << 40
)

// Images returns the sheet's pictures, in drawing order. Only pictures
// placed directly in a drawing anchor are read: charts, shapes and
// pictures inside groups are left out. The drawing parts are read on each
// call; an image part that several sheets show is read at most twice, and
// the workbook then keeps it. One call returns at most 65,536 pictures and
// Options.MaxPartSize bytes of image data in all (512 MiB by default).
// The workbook's image parts together have the same limit, for which only
// what a part has beyond 32 times its compressed size counts, once for
// each part. Past a limit, Images returns the images read so far and an
// error wrapping ErrTooLarge. On any error, the images read before it are
// returned with it.
func (s *Sheet) Images() ([]Image, error) {
	pkg := s.wb.pkg
	rels, err := pkg.Rels(s.part)
	if err != nil {
		return nil, partErr("part", err)
	}
	// A sheet has one drawing part; others are read too, once each,
	// sharing the limits.
	rd := &drawingReader{sheet: s, data: map[string][]byte{}, budget: s.wb.maxPart}
	seen := map[string]bool{}
	var out []Image
	for _, rel := range rels {
		if rel.External || !rel.HasType("/drawing") || !pkg.Has(rel.Target) || seen[partKey(rel.Target)] {
			continue
		}
		seen[partKey(rel.Target)] = true
		if err := s.sharedPart(rel.Target); err != nil {
			return out, err
		}
		var err error
		if out, err = s.readDrawing(rel.Target, rd, out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// drawingReader holds the image data read by one Images or CellImages
// call, and the bytes it may still return.
type drawingReader struct {
	sheet  *Sheet
	data   map[string][]byte
	budget int64
}

type xMarker struct {
	Col    string `xml:"col"`
	ColOff string `xml:"colOff"`
	Row    string `xml:"row"`
	RowOff string `xml:"rowOff"`
}

type xPic struct {
	NvPicPr struct {
		CNvPr struct {
			Name  string `xml:"name,attr"`
			Descr string `xml:"descr,attr"`
		} `xml:"cNvPr"`
	} `xml:"nvPicPr"`
	Blip struct {
		Attrs []xml.Attr `xml:",any,attr"`
	} `xml:"blipFill>blip"`
}

type xAnchor struct {
	From *xMarker `xml:"from"`
	To   *xMarker `xml:"to"`
	Pos  *struct {
		X string `xml:"x,attr"`
		Y string `xml:"y,attr"`
	} `xml:"pos"`
	Ext *struct {
		Cx string `xml:"cx,attr"`
		Cy string `xml:"cy,attr"`
	} `xml:"ext"`
	Pic *xPic `xml:"pic"`
	// A picture can sit in markup compatibility content; the Fallback
	// is the plain picture.
	Alt *struct {
		Choice []struct {
			Pic *xPic `xml:"pic"`
		} `xml:"Choice"`
		Fallback struct {
			Pic *xPic `xml:"pic"`
		} `xml:"Fallback"`
	} `xml:"AlternateContent"`
}

// readDrawing appends the pictures of a drawing part to out.
func (s *Sheet) readDrawing(part string, rd *drawingReader, out []Image) ([]Image, error) {
	pkg := s.wb.pkg
	rels, err := pkg.Rels(part)
	if err != nil {
		return out, partErr("part", err)
	}
	targets := map[string]string{}
	for _, r := range rels {
		if !r.External && r.HasType("/image") {
			targets[r.ID] = r.Target
		}
	}
	rc, err := pkg.OpenXML(part)
	if err != nil {
		return out, partErr("part", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	depth := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, partErr("drawing", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			kind := t.Name.Local
			if depth != 2 || (kind != "twoCellAnchor" && kind != "oneCellAnchor" && kind != "absoluteAnchor") {
				continue
			}
			var a xAnchor
			if err := d.DecodeElement(&a, &t); err != nil {
				return out, partErr("drawing", err)
			}
			depth--
			img, ok := a.image(kind)
			if !ok {
				continue
			}
			pic := a.pic()
			img.Name, img.AltText = pic.NvPicPr.CNvPr.Name, pic.NvPicPr.CNvPr.Descr
			// Names count to the budget too: several drawing parts
			// could hold long ones.
			if rd.budget -= int64(len(img.Name) + len(img.AltText)); rd.budget < 0 {
				return out, fmt.Errorf("%w: image data past %d bytes", ErrTooLarge, s.wb.maxPart)
			}
			var id string
			for _, at := range pic.Blip.Attrs {
				if at.Name.Local == "embed" {
					id = at.Value
				}
			}
			target, ok := targets[id]
			if !ok || !pkg.Has(target) {
				continue
			}
			if len(out) >= maxImages {
				return out, fmt.Errorf("%w: more than %d images", ErrTooLarge, maxImages)
			}
			img.ContentType = pkg.ContentType(target)
			if !s.wb.noImages {
				b, ok := rd.data[partKey(target)]
				if !ok {
					if b, err = rd.read(pkg, target); err != nil {
						return out, err
					}
					rd.data[partKey(target)] = b
				}
				img.Data = b
			}
			out = append(out, img)
		case xml.EndElement:
			depth--
		}
	}
	return out, nil
}

// partErr wraps an error reading a part: ErrTooLarge for a part past
// MaxPartSize or MaxTotalSize, ErrFormat otherwise.
func partErr(what string, err error) error {
	if errors.Is(err, opc.ErrTooLarge) {
		return fmt.Errorf("%w: %s: %w", ErrTooLarge, what, err)
	}
	return fmt.Errorf("%w: %s: %v", ErrFormat, what, err)
}

// partKey names a part as the package finds it: parts are looked up
// without regard to case.
func partKey(name string) string { return strings.ToLower(opc.Clean(name)) }

// read returns an image part's data, within the call's budget. A part that
// another sheet has read is kept from then on, so that many sheets showing
// one picture do not read it each, and each part counts once against what
// the workbook's pictures may decompress to together.
func (rd *drawingReader) read(pkg *opc.Reader, name string) ([]byte, error) {
	c, key := rd.sheet.wb.shared, partKey(name)
	overBudget := fmt.Errorf("%w: image data past %d bytes", ErrTooLarge, rd.sheet.wb.maxPart)
	c.imageMu.Lock()
	img := c.images[key]
	if img == nil {
		n := pkg.Inflation(name)
		if n > c.imageLeft {
			c.imageMu.Unlock()
			return nil, fmt.Errorf("%w: the workbook's pictures decompress past %d bytes", ErrTooLarge, rd.sheet.wb.maxPart)
		}
		c.imageLeft -= n
		if c.images == nil {
			c.images = map[string]*sharedImage{}
		}
		img = &sharedImage{first: rd.sheet}
		c.images[key] = img
	}
	kept := img.data
	c.imageMu.Unlock()
	if kept != nil {
		if int64(len(kept)) > rd.budget {
			return nil, overBudget
		}
		rd.budget -= int64(len(kept))
		return kept, nil
	}
	b, err := rd.readPart(pkg, name)
	if err != nil {
		if errors.Is(err, ErrTooLarge) && !errors.Is(err, opc.ErrTotal) {
			err = overBudget
		}
		return nil, err
	}
	if img.first != rd.sheet {
		c.imageMu.Lock()
		if img.data == nil {
			img.data = b
		}
		b = img.data
		c.imageMu.Unlock()
	}
	return b, nil
}

// readPart reads an image part, within the budget.
func (rd *drawingReader) readPart(pkg *opc.Reader, name string) ([]byte, error) {
	rc, err := pkg.Open(name)
	if err != nil {
		return nil, partErr("part", err)
	}
	defer rc.Close()
	n := rd.budget
	if n < math.MaxInt64 {
		n++
	}
	b, err := io.ReadAll(io.LimitReader(rc, n))
	if errors.Is(err, opc.ErrTooLarge) && !errors.Is(err, opc.ErrTotal) {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, partErr("part", err)
	}
	if int64(len(b)) > rd.budget {
		return nil, ErrTooLarge
	}
	rd.budget -= int64(len(b))
	return b, nil
}

// pic returns the anchor's picture, or nil.
func (a *xAnchor) pic() *xPic {
	if a.Pic != nil {
		return a.Pic
	}
	if a.Alt != nil {
		if a.Alt.Fallback.Pic != nil {
			return a.Alt.Fallback.Pic
		}
		for _, c := range a.Alt.Choice {
			if c.Pic != nil {
				return c.Pic
			}
		}
	}
	return nil
}

// image converts the anchor's position; ok is false for an anchor with
// no picture or a broken position.
func (a *xAnchor) image(kind string) (Image, bool) {
	var img Image
	if a.pic() == nil {
		return img, false
	}
	ok := true
	emu := func(s string) float64 {
		v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil || v < -maxEMU || v > maxEMU {
			ok = false
		}
		return float64(v) / emuPerPoint
	}
	marker := func(x *xMarker) Marker {
		if x == nil {
			ok = false
			return Marker{}
		}
		c, err1 := strconv.Atoi(strings.TrimSpace(x.Col))
		r, err2 := strconv.Atoi(strings.TrimSpace(x.Row))
		if err1 != nil || err2 != nil || c < 0 || c >= MaxCols || r < 0 || r >= MaxRows {
			ok = false
		}
		m := Marker{Col: c, Row: r}
		if x.ColOff != "" {
			m.DX = emu(x.ColOff)
		}
		if x.RowOff != "" {
			m.DY = emu(x.RowOff)
		}
		return m
	}
	size := func() {
		if a.Ext == nil {
			ok = false
			return
		}
		img.Anchor.Width, img.Anchor.Height = emu(a.Ext.Cx), emu(a.Ext.Cy)
	}
	switch kind {
	case "twoCellAnchor":
		img.Anchor.From = marker(a.From)
		to := marker(a.To)
		img.Anchor.To = &to
	case "oneCellAnchor":
		img.Anchor.From = marker(a.From)
		size()
	default:
		img.Anchor.Absolute = true
		if a.Pos == nil {
			return img, false
		}
		img.Anchor.From.DX, img.Anchor.From.DY = emu(a.Pos.X), emu(a.Pos.Y)
		size()
	}
	return img, ok
}

// sheetImage is an image added to a sheet, with its pixel size.
type sheetImage struct {
	img   Image
	w, h  int
	media *mediaPart
}

// mediaPart is image data written once for every picture that shows it.
type mediaPart struct {
	data []byte
	name string // set when written
}

// AddImage places a PNG or JPEG picture on the sheet. ContentType may be
// left empty: it is taken from the data. A one-cell or absolute anchor
// with Width and Height 0 shows the image at its pixel size at 96 dpi;
// if only one of them is 0, it follows the image's aspect ratio. A picture
// with a two-cell anchor moves with its cells and keeps its size when they
// are resized. Name
// defaults to "Picture N". The data is copied; pictures with the same
// data share one part of the file.
func (s *SheetWriter) AddImage(img Image) error {
	if s.w.closed {
		return ErrClosed
	}
	if len(s.images) >= maxImages {
		return fmt.Errorf("%w: too many images", ErrTooLarge)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil {
		return fmt.Errorf("xlsx: image: %w", err)
	}
	ct := "image/" + format
	if format != "png" && format != "jpeg" {
		return fmt.Errorf("xlsx: image format %s is not PNG or JPEG", format)
	}
	if img.ContentType != "" && img.ContentType != ct && !(ct == "image/jpeg" && img.ContentType == "image/jpg") {
		return fmt.Errorf("xlsx: image is %s, not %s", ct, img.ContentType)
	}
	img.ContentType = ct
	a := &img.Anchor
	if a.To != nil && (a.Absolute || a.Width != 0 || a.Height != 0) {
		return errors.New("xlsx: a two-cell anchor has no width, height or absolute position")
	}
	if a.Absolute && (a.From.Col != 0 || a.From.Row != 0) {
		return errors.New("xlsx: an absolute anchor's position is From.DX and From.DY")
	}
	for _, m := range []*Marker{&a.From, a.To} {
		if m == nil {
			continue
		}
		if m.Col < 0 || m.Col >= MaxCols || m.Row < 0 || m.Row >= MaxRows {
			return fmt.Errorf("xlsx: image anchor cell %d,%d out of range", m.Col, m.Row)
		}
		if !okPoints(m.DX) || !okPoints(m.DY) {
			return errors.New("xlsx: image offset out of range")
		}
	}
	if a.To != nil {
		f, t := a.From, *a.To
		if t.Col < f.Col || t.Row < f.Row || (t.Col == f.Col && t.DX < f.DX) || (t.Row == f.Row && t.DY < f.DY) {
			return errors.New("xlsx: image anchor To is before From")
		}
	} else {
		if !okPoints(a.Width) || !okPoints(a.Height) || a.Width < 0 || a.Height < 0 {
			return errors.New("xlsx: image size out of range")
		}
		if cfg.Width <= 0 || cfg.Height <= 0 {
			return errors.New("xlsx: image has no pixels")
		}
		px := func(n int) float64 { return float64(n) * 72 / 96 }
		switch {
		case a.Width == 0 && a.Height == 0:
			a.Width, a.Height = px(cfg.Width), px(cfg.Height)
		case a.Width == 0:
			a.Width = a.Height * float64(cfg.Width) / float64(cfg.Height)
		case a.Height == 0:
			a.Height = a.Width * float64(cfg.Height) / float64(cfg.Width)
		}
	}
	if img.Name == "" {
		img.Name = "Picture " + strconv.Itoa(len(s.images)+1)
	}
	if a.To != nil {
		to := *a.To
		a.To = &to
	}
	h := sha256.Sum256(img.Data)
	mp := s.w.mediaParts[h]
	if mp == nil {
		mp = &mediaPart{data: bytes.Clone(img.Data)}
		if s.w.mediaParts == nil {
			s.w.mediaParts = map[[sha256.Size]byte]*mediaPart{}
		}
		s.w.mediaParts[h] = mp
	}
	img.Data = nil
	s.images = append(s.images, sheetImage{img: img, w: cfg.Width, h: cfg.Height, media: mp})
	return nil
}

func okPoints(v float64) bool {
	return !math.IsNaN(v) && math.Abs(v) <= maxEMU/emuPerPoint
}

func toEMU(pt float64) int64 { return int64(math.Round(pt * emuPerPoint)) }

// writeDrawing writes the sheet's drawing part and its images, and
// returns the drawing part's name.
func (s *SheetWriter) writeDrawing(p *opc.Writer, n int) (string, error) {
	part := fmt.Sprintf("xl/drawings/drawing%d.xml", n)
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	marker := func(tag string, m Marker) {
		fmt.Fprintf(&b, `<xdr:%s><xdr:col>%d</xdr:col><xdr:colOff>%d</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>%d</xdr:rowOff></xdr:%s>`,
			tag, m.Col, toEMU(m.DX), m.Row, toEMU(m.DY), tag)
	}
	ids := map[*mediaPart]string{}
	var parts []*mediaPart // new parts to write
	for i, si := range s.images {
		img := si.img
		rid, ok := ids[si.media]
		if !ok {
			if si.media.name == "" {
				s.w.media++
				ext := "png"
				if img.ContentType == "image/jpeg" {
					ext = "jpeg"
				}
				si.media.name = fmt.Sprintf("xl/media/image%d.%s", s.w.media, ext)
				parts = append(parts, si.media)
			}
			rid = p.AddRel(part, opc.RelImage, si.media.name, false)
			ids[si.media] = rid
		}
		a := img.Anchor
		cx, cy := toEMU(a.Width), toEMU(a.Height)
		switch {
		case a.To != nil:
			b.WriteString(`<xdr:twoCellAnchor editAs="oneCell">`)
			marker("from", a.From)
			marker("to", *a.To)
			cx, cy = int64(si.w)*9525, int64(si.h)*9525
		case a.Absolute:
			fmt.Fprintf(&b, `<xdr:absoluteAnchor><xdr:pos x="%d" y="%d"/><xdr:ext cx="%d" cy="%d"/>`, toEMU(a.From.DX), toEMU(a.From.DY), cx, cy)
		default:
			b.WriteString(`<xdr:oneCellAnchor>`)
			marker("from", a.From)
			fmt.Fprintf(&b, `<xdr:ext cx="%d" cy="%d"/>`, cx, cy)
		}
		fmt.Fprintf(&b, `<xdr:pic><xdr:nvPicPr><xdr:cNvPr id="%d" name="%s"`, i+2, opc.Escape(img.Name))
		if img.AltText != "" {
			b.WriteString(` descr="` + opc.Escape(img.AltText) + `"`)
		}
		fmt.Fprintf(&b, `/><xdr:cNvPicPr><a:picLocks noChangeAspect="1"/></xdr:cNvPicPr></xdr:nvPicPr><xdr:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></xdr:blipFill>`, rid)
		fmt.Fprintf(&b, `<xdr:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></xdr:spPr></xdr:pic><xdr:clientData/>`, cx, cy)
		switch {
		case a.To != nil:
			b.WriteString(`</xdr:twoCellAnchor>`)
		case a.Absolute:
			b.WriteString(`</xdr:absoluteAnchor>`)
		default:
			b.WriteString(`</xdr:oneCellAnchor>`)
		}
	}
	b.WriteString(`</xdr:wsDr>`)
	if err := create(p, part, "application/vnd.openxmlformats-officedocument.drawing+xml", b.Bytes()); err != nil {
		return "", err
	}
	for _, m := range parts {
		ct := "image/png"
		if strings.HasSuffix(m.name, ".jpeg") {
			ct = "image/jpeg"
		}
		if err := create(p, m.name, ct, m.data); err != nil {
			return "", err
		}
	}
	return part, nil
}
