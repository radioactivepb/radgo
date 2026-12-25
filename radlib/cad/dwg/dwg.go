package dwg

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Version is a DWG file version, named by the six-byte version ID at the
// start of the file (ODA spec §3.2.1 p. 19).
type Version string

// File versions that [Write] can produce.
const (
	R2000 Version = "AC1015"
	// R2004 stores true colours. AutoCAD 2004 opens the files that [Write]
	// makes; no other version has been tried.
	R2004 Version = "AC1018"
	// R2007, R2010, R2013 and R2018 store Unicode strings too. They are the
	// formats of AutoCAD 2007 to 2009, 2010 to 2012, 2013 to 2017, and 2018
	// and later.
	//
	// Experimental: the files that [Write] makes in them have not yet been
	// opened in AutoCAD. They follow files that AutoCAD saved, and [Read]
	// reads them back.
	R2007 Version = r2007
	R2010 Version = r2010
	R2013 Version = r2013
	R2018 Version = r2018
)

// DefaultVersion is the version [Write] produces when Options.Version is
// empty.
const DefaultVersion = R2000

// Errors returned by this package.
var (
	// ErrUnsupported is returned, wrapped with details, for a version or
	// entity type this package cannot write, and by Read for a version,
	// entity or field it cannot read.
	ErrUnsupported = errs.Unsupported("dwg: unsupported")
	// ErrInvalid is returned, wrapped with details, for a drawing that
	// cannot be stored, such as one with a NaN or infinite number, a
	// string too long for the format or too many objects.
	ErrInvalid = errors.New("dwg: invalid drawing")
)

// ParseVersion returns the version named by a release name such as
// "R2000" or "2004", or by a version ID such as "AC1015". The names are
// those of the constants, such as [R2018]. Case and surrounding space are
// ignored. Other names return an error wrapping ErrUnsupported, those of
// releases that store the format of an earlier one, such as 2011, too.
func ParseVersion(name string) (Version, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "R2000", "2000", "AC1015":
		return R2000, nil
	case "R2004", "2004", "AC1018":
		return R2004, nil
	case "R2007", "2007", "AC1021":
		return R2007, nil
	case "R2010", "2010", "AC1024":
		return R2010, nil
	case "R2013", "2013", "AC1027":
		return R2013, nil
	case "R2018", "2018", "AC1032":
		return R2018, nil
	}
	return "", fmt.Errorf("%w: version %q", ErrUnsupported, name)
}

// Options are options for [Write]. The zero value and nil are the
// defaults.
type Options struct {
	// Version is the file version. Empty means DefaultVersion.
	Version Version
}

// WriteFile writes d to the file at path, as [Write] does. It writes to a
// temporary file in the same directory and renames it over path only
// when the whole file was written, so a failure never leaves a partial
// file at path. A new file gets mode 0666 less the umask, as os.Create
// gives; a replaced file keeps its mode.
func WriteFile(path string, d *drawing.Drawing, opt *Options) (err error) {
	b, err := encode(d, opt)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o666)
	existing := false
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		mode, existing = fi.Mode().Perm(), true
	}
	var f *os.File
	var tmp string
	var rnd [8]byte
	for i := 0; ; i++ {
		if _, err := rand.Read(rnd[:]); err != nil {
			return err
		}
		tmp = filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+hex.EncodeToString(rnd[:])+".tmp")
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || i >= 9 {
			return err
		}
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = f.Write(b); err != nil {
		return err
	}
	if existing {
		// The umask does not apply to an explicit chmod, so the
		// replaced file's mode is kept exactly.
		if err = f.Chmod(mode); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Write writes d to out as a DWG file. The file holds the drawing's
// entities in model space and the layer, linetype and text style tables
// they use, along with the objects every drawing needs (block records
// for model and paper space, layouts, the standard dimension and
// multiline styles, the root dictionaries).
//
// Write does not modify d. It builds the whole file in memory and writes
// it to out in one call, so nothing is written when it returns an
// encoding error.
//
// R2004 and later store the true colours of entities and layers, and R2000 the
// nearest index or the one that is set. An entity with index 7 gets no
// true colour, as in cad/dxf. A layer with a true colour stores no index:
// it reads back with the nearest one.
//
// AutoCAD draws a TEXT from the start and at the size that a DWG file
// gives, and works them out from the alignment only when the text is
// changed. So Write works them out: the start of a text with an alignment
// other than left and baseline, the width factor of one with
// [drawing.AlignFit], and the height of an aligned one (3). It knows the
// widths of the characters of Arial, the font of the Standard style, up to
// U+00FF, and guesses those of other fonts. For another font, set
// Text.Insert to the true start or WidthScale to the true factor: one that
// is within half as much again of what the text may be in a font of fixed
// pitch or in one of narrow and wide characters, for a start on the right
// baseline too, is kept. A WidthScale of 0 or 1 is always replaced. After a
// change of such a text's Value or font, set Insert to Align again, or
// WidthScale to 0.
//
// R2007 and later store strings as UTF-16. R2000 and R2004 have no Unicode
// strings and store ASCII bytes: other characters are written as the \U+XXXX
// escapes DXF readers use (a surrogate pair of them for a character beyond
// U+FFFF). In every version such an escape in the text of a drawing stands
// for its character, and control characters are written as spaces. Table names
// (layers, linetypes, text styles) are matched case-insensitively after this
// escaping.
//
// A polyline's Style.LineWidth is stored as its constant width. Arcs
// are stored as cad/dxf stores them: an arc whose angles differ by 360
// degrees or more either way (|EndAngle-StartAngle| >= 360) is stored as
// a circle. Otherwise the counterclockwise sweep is taken from the angle
// difference before the angles are reduced to one turn, so a near-full
// turn whose stored angles round to equal (such as 0 to -1e-15, or -10
// to -10-1e-14) is stored as a circle, and an arc that sweeps nothing or
// a sliver whose stored angles round to equal (10 to 10, -1e-15 to 0)
// is stored as an arc with equal angles.
//
// An entity whose linetype the drawing does not list is written as ByLayer,
// as [drawing.Style] says, and a TEXT whose style it does not list has the
// Standard style.
//
// The characters that AutoCAD does not allow in the name of a layer, linetype
// or text style (<>/\":;?*|,=`) become underscores, and spaces around it are
// dropped, as in cad/dxf. Of names that are the same after that, the first
// is kept.
//
// Layers "0" and DEFPOINTS follow the rules in [drawing.Layer]: set ACI to
// colour layer "0". A layer's linetype that the drawing does not list is
// written as Continuous; spaces around the name do not count.
//
// It returns an error wrapping ErrUnsupported for an unknown version or
// an Entity type not defined in cad/drawing, ErrInvalid for a drawing it
// cannot store (a non-finite number, a string or list too long for the
// format, a degenerate entity, a sheet whose sizes are out of range, see
// [drawing.Layout]), or the error from out.
//
// Write and WriteFile are safe for concurrent use with different
// arguments.
func Write(out io.Writer, d *drawing.Drawing, opt *Options) error {
	b, err := encode(d, opt)
	if err != nil {
		return err
	}
	_, err = out.Write(b)
	return err
}

// encode checks the options and the drawing and builds the file.
func encode(d *drawing.Drawing, opt *Options) ([]byte, error) {
	ver := DefaultVersion
	if opt != nil && opt.Version != "" {
		ver = opt.Version
	}
	ver, err := ParseVersion(string(ver))
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, fmt.Errorf("%w: nil drawing", ErrInvalid)
	}
	if err := check(d); err != nil {
		return nil, err
	}
	return build(d, ver)
}

func finite(f ...float64) bool {
	for _, x := range f {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func finitePts(ps ...drawing.Point) bool {
	for _, p := range ps {
		if !finite(p.X, p.Y) {
			return false
		}
	}
	return true
}

// Limits of the format: counts stored as BS must fit an int16, and BL
// counts an int32. maxEntities keeps the handle space and the object map
// within reason.
const (
	maxString   = math.MaxInt16
	maxList     = math.MaxInt32 / 64
	maxEntities = 1 << 24
)

// check rejects drawings this package cannot store.
func check(d *drawing.Drawing) error {
	inv := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
	}
	if !finitePts(d.Min, d.Max) {
		return inv("non-finite extents")
	}
	if len(d.Entities) > maxEntities {
		return inv("%d entities, more than %d", len(d.Entities), maxEntities)
	}
	for _, lt := range d.Linetypes {
		if !finite(lt.Pattern...) {
			return inv("linetype %q: non-finite pattern", lt.Name)
		}
		if len(lt.Pattern) > 255 {
			return inv("linetype %q: %d dashes, more than 255", lt.Name, len(lt.Pattern))
		}
	}
	for i, e := range d.Entities {
		if e == nil {
			return inv("entity %d is nil", i)
		}
		if v := reflect.ValueOf(e); v.Kind() == reflect.Pointer && v.IsNil() {
			// A typed nil such as (*drawing.Line)(nil): EntityStyle
			// would dereference it.
			return inv("entity %d is a nil %T", i, e)
		}
		if !finite(e.EntityStyle().LineWidth) {
			return inv("entity %d: non-finite line width", i)
		}
		switch e := e.(type) {
		case *drawing.Line, *drawing.Circle, *drawing.Arc, *drawing.Ellipse, *drawing.Text:
		case *drawing.Polyline:
			if len(e.Vertices) > maxList {
				return inv("entity %d: too many vertices", i)
			}
		case *drawing.Spline:
			if len(e.ControlPoints) > maxList || len(e.Knots) > maxList {
				return inv("entity %d: too many spline points", i)
			}
			if finiteEntity(e) && (e.Degree < 1 || len(e.ControlPoints) < e.Degree+1 || len(e.Knots) != len(e.ControlPoints)+e.Degree+1) {
				return inv("entity %d: spline needs degree >= 1, degree+1 control points and len(points)+degree+1 knots", i)
			}
		case *drawing.Hatch:
			if len(e.Loops) > maxList {
				return inv("entity %d: too many hatch loops", i)
			}
			for _, l := range e.Loops {
				if len(l) > maxList {
					return inv("entity %d: too many hatch vertices", i)
				}
			}
		default:
			return fmt.Errorf("%w: entity %d of type %T", ErrUnsupported, i, e)
		}
		if !finiteEntity(e) {
			return inv("entity %d (%T): non-finite number", i, e)
		}
	}
	if err := isheet.Check(d.Layouts); err != nil {
		return inv("%v", err)
	}
	return nil
}

// finiteEntity reports whether every number of e, of a type Write
// stores, is finite. Write refuses an entity that is not; Read reports
// such an entity as malformed.
func finiteEntity(e drawing.Entity) bool {
	if !finite(e.EntityStyle().LineWidth) {
		return false
	}
	switch e := e.(type) {
	case *drawing.Line:
		return finitePts(e.P1, e.P2)
	case *drawing.Circle:
		return finitePts(e.Center) && finite(e.Radius)
	case *drawing.Arc:
		return finitePts(e.Center) && finite(e.Radius, e.StartAngle, e.EndAngle)
	case *drawing.Ellipse:
		return finitePts(e.Center, e.MajorAxis) && finite(e.Ratio, e.StartParam, e.EndParam)
	case *drawing.Polyline:
		for _, v := range e.Vertices {
			if !finitePts(v.P) || !finite(v.Bulge) {
				return false
			}
		}
	case *drawing.Spline:
		return finitePts(e.ControlPoints...) && finite(e.Knots...)
	case *drawing.Text:
		return finitePts(e.Insert, e.Align) && finite(e.Height, e.Rotation, e.WidthScale, e.Oblique)
	case *drawing.Hatch:
		for _, l := range e.Loops {
			for _, v := range l {
				if !finitePts(v.P) || !finite(v.Bulge) {
					return false
				}
			}
		}
	}
	return true
}
