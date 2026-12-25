package dwg

import "git.radon.win/radon/radgo/radlib/cad/drawing"

// headerVars are the values of the header that depend on the drawing.
type headerVars struct {
	handseed uint64
	h        *fixedHandles
	textStd  uint64 // the Standard text style
	ext      [2]drawing.Point
	insunits int16
	lwCode   int // CELWEIGHT code
	guidFP   string
	guidVer  string
	sheet    *sheet // the first one
}

// Default values for header variables, from the R14 header dump of an
// empty drawing printed in ODA spec §9 pp. 80-83 (decoded with the
// layout on pp. 70-80) unless noted. Variables new in R2000 that have no
// value in that dump are noted where they are written.

// writeHeaderVars writes the variables of the AcDb:Header section for
// the version of w, in the order of ODA spec §9 pp. 70-80 (items marked
// "R13-R14 Only" are left out). It returns the writer of the handles, w itself
// before R2007.
func writeHeaderVars(w *bitWriter, v *headerVars) *bitWriter {
	h, hs := v.h, w
	r2004, wide := w.ver >= R2004, w.ver >= r2007
	if wide {
		hs = &bitWriter{ver: w.ver}
	}
	if w.ver >= r2013 {
		w.bits(0, 3) // REQUIREDVERSIONS
	}
	// Unknowns with the defaults the spec gives (p. 70).
	w.bd(412148564080.0)
	w.bd(1)
	w.bd(1)
	w.bd(1)
	if wide {
		w.text([]byte("m")) // observed
	} else {
		w.text(nil)
	}
	for i := 0; i < 3; i++ {
		w.text(nil)
	}
	if r2004 {
		w.bl(0) // observed; the spec has 24 for all versions
	} else {
		w.bl(24)
	}
	w.bl(0)
	if !r2004 {
		hs.handle(hardPointer, v.sheet.vpentOwn) // current viewport entity header (Pre-2004)
	}

	for _, b := range []bool{
		true,  // DIMASO
		true,  // DIMSHO
		false, // PLINEGEN
		false, // ORTHOMODE
		true,  // REGENMODE
		true,  // FILLMODE
		false, // QTEXTMODE
		false, // PSLTSCALE: dashes in drawing units on a sheet too, as cad/dxf writes
		false, // LIMCHECK
	} {
		w.bit(b)
	}
	if r2004 {
		w.bit(false) // "Undocumented" (p. 71)
	}
	for _, b := range []bool{
		true,  // USRTIMER
		true,  // SKPOLY
		false, // ANGDIR
		false, // SPLFRAME
		true,  // MIRRTEXT
		true,  // WORLDVIEW
		true,  // TILEMODE
		false, // PLIMCHECK
		true,  // VISRETAIN
		false, // DISPSILH
		false, // PELLIPSE
	} {
		w.bit(b)
	}
	for _, s := range []int16{
		1,    // PROXYGRAPHICS
		3020, // TREEDEPTH
		2,    // LUNITS
		4,    // LUPREC
		0,    // AUNITS
		0,    // AUPREC
		1,    // ATTMODE
		0,    // PDMODE
	} {
		w.bs(s)
	}
	if r2004 {
		w.unknown3() // p. 72
	}
	maxActive := int16(48) // MAXACTVP
	if wide {
		maxActive = 64
	}
	for _, s := range []int16{
		0, 0, 0, 0, 0, // USERI1-5
		8,  // SPLINESEGS
		6,  // SURFU
		6,  // SURFV
		6,  // SURFTYPE
		6,  // SURFTAB1
		6,  // SURFTAB2
		6,  // SPLINETYPE
		3,  // SHADEDGE
		70, // SHADEDIF
		0,  // UNITMODE
		maxActive,
		4,  // ISOLINES
		0,  // CMLJUST
		50, // TEXTQLTY
	} {
		w.bs(s)
	}
	for _, d := range []float64{
		1,             // LTSCALE
		0.2,           // TEXTSIZE
		0.05,          // TRACEWID
		0.1,           // SKETCHINC
		0.5,           // FILLETRAD
		0,             // THICKNESS
		0,             // ANGBASE
		0,             // PDSIZE
		0,             // PLINEWID
		0, 0, 0, 0, 0, // USERR1-5
		0.5, // CHAMFERA
		0.5, // CHAMFERB
		1,   // CHAMFERC
		0,   // CHAMFERD
		0.5, // FACETRES
		1,   // CMLSCALE
		1,   // CELTSCALE
	} {
		w.bd(d)
	}
	w.text([]byte(".")) // MENUNAME, as in the R14 dump
	// TDCREATE, TDUPDATE (Julian day, milliseconds), TDINDWG and
	// TDUSRTIMER (days, milliseconds). Files are dated 2000-01-01
	// (Julian day 2451545) so the output is deterministic.
	w.bl(julianDay)
	w.bl(0)
	w.bl(julianDay)
	w.bl(0)
	if r2004 {
		w.unknown3() // p. 73
	}
	w.bl(0)
	w.bl(0)
	w.bl(0)
	w.bl(0)
	w.cmc(256)              // CECOLOR: BYLAYER
	w.handle(0, v.handseed) // HANDSEED, code 0 (p. 73)
	hs.handle(hardPointer, h.layer0)
	hs.handle(hardPointer, v.textStd)
	hs.handle(hardPointer, h.ltByLayer) // CELTYPE
	if wide {
		hs.handle(hardPointer, h.materials[1]) // CMATERIAL: ByLayer
	}
	hs.handle(hardPointer, h.dimstyle)
	hs.handle(hardPointer, h.mlineStd)
	w.bd(0) // PSVPSCALE (R2000+)

	// Paper space: values of the R14 dump, or the first sheet's.
	w.bd3(0, 0, 0) // INSBASE
	if l := v.sheet.l; l != nil {
		w.bd3(0, 0, 0) // EXTMIN
		w.bd3(l.Width, l.Height, 0)
		w.rd2(0, 0) // LIMMIN
		w.rd2(l.Width, l.Height)
	} else {
		w.bd3(1e20, 1e20, 1e20)
		w.bd3(-1e20, -1e20, -1e20)
		w.rd2(0, 0)
		w.rd2(12, 9)
	}
	w.bd(0) // ELEVATION
	w.bd3(0, 0, 0)
	w.bd3(1, 0, 0)
	w.bd3(0, 1, 0)
	hs.handle(hardPointer, 0) // UCSNAME
	ucsR2000(w, hs)

	// Model space.
	w.bd3(0, 0, 0) // INSBASE
	w.bd3(v.ext[0].X, v.ext[0].Y, 0)
	w.bd3(v.ext[1].X, v.ext[1].Y, 0)
	w.rd2(v.ext[0].X, v.ext[0].Y)
	w.rd2(v.ext[1].X, v.ext[1].Y)
	w.bd(0)
	w.bd3(0, 0, 0)
	w.bd3(1, 0, 0)
	w.bd3(0, 1, 0)
	hs.handle(hardPointer, 0) // UCSNAME
	ucsR2000(w, hs)
	w.text(nil) // DIMPOST
	w.text(nil) // DIMAPOST

	// Dimension variables: the values of the R14 dump (which match the
	// STANDARD dimstyle example of §20.4.68.1 p. 182).
	for _, d := range []float64{1, 0.18, 0.0625, 0.38, 0.18, 0, 0, 0, 0} {
		w.bd(d) // DIMSCALE DIMASZ DIMEXO DIMDLI DIMEXE DIMRND DIMDLE DIMTP DIMTM
	}
	if wide {
		w.dimFixed()
	}
	for _, b := range []bool{false, false, true, true, false, false} {
		w.bit(b) // DIMTOL DIMLIM DIMTIH DIMTOH DIMSE1 DIMSE2
	}
	w.bs(0) // DIMTAD
	w.bs(0) // DIMZIN
	w.bs(0) // DIMAZIN (R2000, no R14 value; 0 as DIMZIN)
	if wide {
		w.bs(0) // DIMARCSYM
	}
	for _, d := range []float64{0.18, 0.09, 0, 25.4, 1, 0, 1, 0.09} {
		w.bd(d) // DIMTXT DIMCEN DIMTSZ DIMALTF DIMLFAC DIMTVP DIMTFAC DIMGAP
	}
	w.bd(0)      // DIMALTRND (R2000, no R14 value)
	w.bit(false) // DIMALT
	w.bs(2)      // DIMALTD
	w.bit(false) // DIMTOFL
	w.bit(false) // DIMSAH
	w.bit(false) // DIMTIX
	w.bit(false) // DIMSOXD
	w.cmc(0)     // DIMCLRD
	w.cmc(0)     // DIMCLRE
	w.cmc(0)     // DIMCLRT
	writeDimR2000Shorts(w)
	if wide {
		w.dimLate()
	}
	hs.handle(hardPointer, v.textStd) // DIMTXSTY
	hs.handle(hardPointer, 0)         // DIMLDRBLK
	hs.handle(hardPointer, 0)         // DIMBLK
	hs.handle(hardPointer, 0)         // DIMBLK1
	hs.handle(hardPointer, 0)         // DIMBLK2
	for i := 0; wide && i < 3; i++ {
		hs.handle(hardPointer, 0) // DIMLTYPE DIMLTEX1 DIMLTEX2
	}
	w.bs(-2) // DIMLWD: ByBlock (DXF reference value; see PROVENANCE)
	w.bs(-2) // DIMLWE

	for _, c := range []uint64{h.blockCtl, h.layerCtl, h.styleCtl, h.ltypeCtl, h.viewCtl, h.ucsCtl, h.vportCtl, h.appidCtl, h.dimstyleCtl} {
		hs.handle(hardOwner, c)
	}
	if !r2004 {
		hs.handle(hardOwner, h.vpentCtl) // R13-R15 only
	}
	hs.handle(hardPointer, h.dictGroup)
	hs.handle(hardPointer, h.dictMline)
	hs.handle(hardOwner, h.dictNamed)
	w.bs(1)     // TSTACKALIGN, default 1 (p. 78)
	w.bs(70)    // TSTACKSIZE, default 70 (p. 78)
	w.text(nil) // HYPERLINKBASE
	w.text(nil) // STYLESHEET
	hs.handle(hardPointer, h.dictLayouts)
	hs.handle(hardPointer, h.dictPlotSettings)
	hs.handle(hardPointer, h.dictPlotStyles)
	if r2004 {
		hs.handle(hardPointer, h.dictMaterials)
		hs.handle(hardPointer, h.dictColors)
	}
	if wide {
		hs.handle(hardPointer, h.dictVisuals)
	}
	if w.ver >= r2013 {
		hs.handle(hardPointer, 0) // unknown
	}
	// Flags (p. 79): CELWEIGHT in bits 0-4; LWDISPLAY and XEDIT on
	// (their bits clear); EXTNAMES (0x800) and PSTYLEMODE (0x2000, colour
	// dependent plot styles as in DXF $PSTYLEMODE=1) set.
	w.bl(int32(v.lwCode&0x1F) | 0x800 | 0x2000)
	w.bs(v.insunits)
	w.bs(0) // CEPSNTYPE: BYLAYER, so no CPSNID handle
	w.text([]byte(v.guidFP))
	w.text([]byte(v.guidVer))
	if r2004 {
		var clip byte
		if w.ver >= r2013 {
			clip = 2 // shown, not plotted: observed; before R2010 0 or 1 only
		}
		// P. 79; values from the Autodesk DXF Reference (HEADER).
		w.rc(127)  // SORTENTS: sort for everything
		w.rc(0)    // INDEXCTL: no indexes
		w.rc(1)    // HIDETEXT: text hides and is hidden
		w.rc(clip) // XCLIPFRAME
		w.rc(2)    // DIMASSOC: associative dimensions
		w.rc(0)    // HALOGAP
		w.bs(257)  // OBSCUREDCOLOR: ByEntity
		w.bs(257)  // INTERSECTIONCOLOR: ByEntity
		w.rc(0)    // OBSCUREDLTYPE: off
		w.rc(0)    // INTERSECTIONDISPLAY: off
		w.text(nil)
	}
	hs.handle(hardPointer, h.psRecord)
	hs.handle(hardPointer, h.msRecord)
	hs.handle(hardPointer, h.ltByLayer)
	hs.handle(hardPointer, h.ltByBlock)
	hs.handle(hardPointer, h.ltContinuous)
	if wide {
		w.viewVars(hs)
	}
	// Four unknown shorts (R14+, p. 80, "do not seem to be required"). From
	// R2007 on they are after the handles (PROVENANCE.md).
	for i := 0; i < 4; i++ {
		hs.bs(0)
	}
	return hs
}

// julianDay is 2000-01-01, the date of every file.
const julianDay = 2451545

// unknown3 writes the three unknown longs that R2004 has in two places.
func (w *bitWriter) unknown3() {
	for i := 0; i < 3; i++ {
		w.bl(0)
	}
}

// ucsR2000 writes the R2000 orthographic UCS items that follow UCSNAME:
// ORTHOREF, ORTHOVIEW, BASE and the six origins (p. 74-75).
func ucsR2000(w, hs *bitWriter) {
	hs.handle(hardPointer, 0)
	w.bs(0)
	hs.handle(hardPointer, 0)
	for i := 0; i < 6; i++ {
		w.bd3(0, 0, 0)
	}
}

// writeDimR2000Shorts writes DIMADEC through DIMATFIT (p. 77). Values
// that R14 had are taken from the dump (DIMDEC, DIMTDEC, DIMALTU,
// DIMALTTD, DIMAUNIT, DIMJUST, DIMSD1/2, DIMTOLJ, DIMTZIN, DIMALTZ,
// DIMALTTZ, DIMUPT); DIMLUNIT and DIMATFIT take the R14 DIMUNIT and
// DIMFIT values; DIMADEC, DIMFRAC, DIMTMOVE are 0 and DIMDSEP is '.'.
func writeDimR2000Shorts(w *bitWriter) {
	w.bs(0)  // DIMADEC
	w.bs(4)  // DIMDEC
	w.bs(4)  // DIMTDEC
	w.bs(2)  // DIMALTU
	w.bs(2)  // DIMALTTD
	w.bs(0)  // DIMAUNIT
	w.bs(0)  // DIMFRAC
	w.bs(2)  // DIMLUNIT
	w.bs(46) // DIMDSEP '.'
	w.bs(0)  // DIMTMOVE
	w.bs(0)  // DIMJUST
	w.bit(false)
	w.bit(false) // DIMSD1, DIMSD2
	w.bs(1)      // DIMTOLJ
	w.bs(0)      // DIMTZIN
	w.bs(0)      // DIMALTZ
	w.bs(0)      // DIMALTTZ
	w.bit(false) // DIMUPT
	w.bs(3)      // DIMATFIT
}
