package icc

import "sync"

func newVirtual(version uint32, class, space, pcs Signature, desc string) *Profile {
	return &Profile{Version: version, Class: class, ColorSpace: space, PCS: pcs,
		Description: desc, tags: map[Signature]*tagValue{}}
}

func (p *Profile) set(s string, typ Signature, v any) { p.tags[sig(s)] = &tagValue{typ: typ, val: v} }

// lab4Profile and lab2Profile are LittleCMS's built-in Lab identity
// profiles, used by black point detection.
var lab4Profile, lab2Profile = func() (*Profile, *Profile) {
	id := func() *pipeline {
		l := &pipeline{origTyp: typMAB}
		l.add(identityStage(3))
		return l
	}
	p4 := newVirtual(0x04400000, ClassAbstract, SpaceLab, SpaceLab, "Lab identity built-in")
	p4.set("wtpt", typXYZ, d50)
	p4.set("A2B0", typMAB, id())
	b := id()
	b.origTyp = typMBA
	p4.set("B2A0", typMBA, b)

	idCLUT := func() *pipeline {
		// _cmsStageAllocIdentityCLut, which PreOptimize removes.
		l := &pipeline{origTyp: typMft2}
		l.add(identityStage(3))
		return l
	}
	p2 := newVirtual(0x02100000, ClassAbstract, SpaceLab, SpaceLab, "Lab identity built-in")
	p2.set("wtpt", typXYZ, d50)
	p2.set("A2B0", typMft2, idCLUT())
	p2.set("B2A0", typMft2, idCLUT())
	return p4, p2
}()

type xyY struct{ x, y, Y float64 }

func xyY2XYZ(v xyY) xyz {
	return xyz{v.x / v.y * v.Y, v.Y, (1 - v.x - v.y) / v.y * v.Y}
}

// rgbToXYZMatrix is _cmsBuildRGB2XYZtransferMatrix, adapted to D50.
func rgbToXYZMatrix(white xyY, r, g, b xyY) (mat3, bool) {
	prim := mat3{r.x, g.x, b.x, r.y, g.y, b.y, 1 - r.x - r.y, 1 - g.x - g.y, 1 - b.x - b.y}
	inv, ok := prim.inverse()
	if !ok {
		return mat3{}, false
	}
	xn, yn := white.x, white.y
	coef := inv.eval([3]float64{xn / yn, 1, (1 - xn - yn) / yn})
	m := mat3{
		coef[0] * r.x, coef[1] * g.x, coef[2] * b.x,
		coef[0] * r.y, coef[1] * g.y, coef[2] * b.y,
		coef[0] * (1 - r.x - r.y), coef[1] * (1 - g.x - g.y), coef[2] * (1 - b.x - b.y),
	}
	brad, ok := adaptationMatrix(xyY2XYZ(white), d50)
	if !ok {
		return mat3{}, false
	}
	return brad.mul(m), true
}

// NewRGB builds a matrix/TRC display profile from a white point and
// primaries given as CIE xy chromaticities and one transfer curve per
// channel, as LittleCMS's cmsCreateRGBProfile does.
func newRGB(desc string, white, r, g, b xyY, trc [3]*curve) *Profile {
	p := newVirtual(0x04400000, ClassDisplay, SpaceRGB, SpaceXYZ, desc)
	p.set("wtpt", typXYZ, d50)
	if chad, ok := adaptationMatrix(xyY2XYZ(white), d50); ok {
		p.set("chad", typSF32, [9]float64(chad))
	}
	if m, ok := rgbToXYZMatrix(xyY{white.x, white.y, 1}, r, g, b); ok {
		p.set("rXYZ", typXYZ, xyz{m[0], m[3], m[6]})
		p.set("gXYZ", typXYZ, xyz{m[1], m[4], m[7]})
		p.set("bXYZ", typXYZ, xyz{m[2], m[5], m[8]})
	}
	p.set("rTRC", typPara, trc[0])
	p.set("gTRC", typPara, trc[1])
	p.set("bTRC", typPara, trc[2])
	return p
}

var srgbOnce = sync.OnceValue(func() *Profile {
	c := &curve{typ: 4, p: [7]float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045}}
	return newRGB("sRGB built-in", xyY{0.3127, 0.3290, 1},
		xyY{0.64, 0.33, 1}, xyY{0.30, 0.60, 1}, xyY{0.15, 0.06, 1}, [3]*curve{c, c, c})
})

// SRGB returns the built-in sRGB profile, identical to LittleCMS's
// cmsCreate_sRGBProfile.
func SRGB() *Profile { return srgbOnce() }
