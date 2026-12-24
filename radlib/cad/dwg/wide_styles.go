package dwg

// The materials and the visual style that every drawing of AutoCAD 2007 and
// later has. The spec names their dictionaries in the header (§9 p. 78) and
// does not describe the objects. Autodesk's DXF reference lists their values
// (MATERIAL and VISUALSTYLE); the order and the bit codes are those of the
// objects in the files of AutoCAD, which are the same in all of them but for
// drawings with settings of their own (PROVENANCE.md, "Drawings of AutoCAD
// 2007 and later").

const visualStyle2D = "2dWireframe"

// materialNames are the entries of the ACAD_MATERIAL dictionary.
var materialNames = [3]string{"ByBlock", "ByLayer", "Global"}

// writeStyles writes the dictionaries and their objects.
func (b *builder) writeStyles() {
	h := &b.h
	var entries []dictEntry
	for i, name := range materialNames {
		entries = append(entries, dictEntry{name, h.materials[i]})
		o := b.newDictObject(b.classType(classMaterial), h.materials[i], h.dictMaterials)
		o.main.material(name)
		o.dictHandles(h.dictMaterials)
		b.add(o)
	}
	b.writeDict(typeDictionary, h.dictMaterials, h.dictNamed, entries, 0)
	o := b.newDictObject(b.classType(classVisualStyle), h.visual, h.dictVisuals)
	o.main.visualStyle()
	o.dictHandles(h.dictVisuals)
	b.add(o)
	b.writeDict(typeDictionary, h.dictVisuals, h.dictNamed, []dictEntry{{visualStyle2D, h.visual}}, 0)
}

// material writes a MATERIAL without maps and with the colours of the object.
func (w *bitWriter) material(name string) {
	textured := func(source byte) { // a map (§ MATERIAL of the DXF reference)
		w.bd(1) // blend factor
		w.rc(2) // projection
		w.rc(1) // tiling
		w.rc(1) // auto transform
		for i := range 16 {
			w.bd([5]float64{1}[i%5]) // the matrix: the identity
		}
		w.rc(source)
		if source == 1 {
			w.text(nil) // the file: none
		}
	}
	w.text([]byte(name))
	w.text(nil)   // description
	w.rc(0)       // ambient colour of the object
	w.bd(1)       // ambient factor
	w.rc(0)       // diffuse colour of the object
	w.bd(1)       // diffuse factor
	textured(1)   // diffuse
	w.rc(0)       // specular colour of the object
	w.bd(1)       // specular factor
	textured(1)   // specular
	w.bd(0.5)     // gloss
	textured(1)   // reflection
	w.bd(1)       // opacity
	textured(1)   // opacity
	textured(1)   // bump
	w.bd(1)       // refraction index
	textured(0)   // refraction
	for range 3 { // translucence, self-illumination, reflectivity
		w.bd(0)
	}
	w.bl(0)  // illumination model
	w.bl(63) // channel flags
	w.bl(0)  // mode
}

// visualStyle writes the VISUALSTYLE "2dWireframe". From R2010 on the number
// 1 follows every value.
func (w *bitWriter) visualStyle() {
	after := func() {
		if w.ver >= r2010 {
			w.bs(1)
		}
	}
	short := func(vs ...int16) {
		for _, v := range vs {
			w.bs(v)
			after()
		}
	}
	double := func(v float64) { w.bd(v); after() }
	bit := func(v bool) { w.bit(v); after() }
	colour := func(v uint32) { w.cmcValue(v); after() }
	const white, gone = cmcRGB<<24 | 0xFFFFFF, 0xC8000000
	seven := aciValue(7)

	w.text([]byte(visualStyle2D))
	w.bl(4) // type
	if w.ver < r2010 {
		short(0, 2, 1) // face lighting model, its quality, colour mode
		double(-0.6)   // opacity
		double(-30)    // specular
		colour(white)
		short(0, 1, 4) // face modifiers, edge model, edge style
		colour(seven)  // intersections
		colour(gone)   // obscured edges
		short(1)       // linetype of obscured edges
		double(1)      // crease angle
		short(0)       // edge modifiers
		colour(gone)   // edges
		double(1)      // edge opacity
		short(1, 6, 2) // edge width, overhang, jitter
		colour(seven)  // silhouettes
		short(5)       // their width
		w.rc(0)        // halo gap
		short(0)       // isolines
		bit(false)     // hide precision
		short(0, 1, 1) // edges, display settings
		double(0)      // brightness
		short(0, 0)    // shadow
		bit(false)
		return
	}
	w.bs(2)
	w.bit(false)
	short(0, 2, 1, 0)
	double(0.6)
	double(30)
	colour(white)
	short(1, 4)
	colour(seven)
	colour(gone)
	short(1, 1)
	double(1)
	short(0)
	colour(gone)
	double(1)
	short(1, 6, 2)
	colour(seven)
	short(5, 0, 0)
	bit(false)
	short(1, 0)
	double(0)
	if w.ver < r2013 {
		return
	}
	for i := range 9 {
		bit(i < 2)
	}
	short(50, 0)
	double(1)
	short(0)
	colour(cmcRGB << 24)
	short(50, 3)
	colour(cmcRGB<<24 | 0x0000FF)
	bit(false)
	short(50, 50, 50)
	bit(false)
	short(50)
	w.cmcValue(cmcByLayer << 24)
	w.text([]byte("strokes_ogs.tif"))
	// 71 bits that were not taken apart. They are the same in nearly every style.
	w.bits(0x4C, 7)
	w.bits(0x8120280901501501, 64)
}
