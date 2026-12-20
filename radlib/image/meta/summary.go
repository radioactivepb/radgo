package meta

import (
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/iptc"
	"git.radon.win/radon/radgo/radlib/image/xmp"
)

// Summary is the metadata people look at, merged from EXIF, XMP and
// IPTC. Descriptive fields (title, description, keywords, creators,
// copyright, rating) prefer XMP, then IPTC, then EXIF; capture fields
// (time, position, camera, exposure, orientation) prefer EXIF, then XMP,
// then IPTC. Zero values mean unknown.
type Summary struct {
	Title       string
	Description string
	Keywords    []string
	Creators    []string
	Copyright   string
	// Rating is 1 to 5 stars, -1 for rejected, 0 for none.
	Rating int

	// Taken is when the picture was taken. When the file records no time
	// zone, TakenZone is false and Taken is the camera's clock reading
	// in time.UTC; treat it as local time at the scene.
	Taken     time.Time
	TakenZone bool

	// Latitude and Longitude in degrees (south and west negative), and
	// Altitude in metres above sea level, when HasGPS and HasAltitude.
	HasGPS              bool
	Latitude, Longitude float64
	HasAltitude         bool
	Altitude            float64

	Make, Model, Lens string
	ExposureTime      float64 // seconds
	FNumber           float64
	ISO               int
	FocalLength       float64 // millimetres

	// Orientation is the EXIF orientation, 1 to 8 (1 when unknown); see
	// image/exif.Orient.
	Orientation int
}

// EXIF tag IDs used by Summary.
const (
	tagImageDescription   = 0x010E
	tagArtist             = 0x013B
	tagCopyright          = 0x8298
	tagRating             = 0x4746
	tagExposureTime       = 0x829A
	tagFNumber            = 0x829D
	tagISO                = 0x8827
	tagOffsetTimeOriginal = 0x9011
	tagSubSecOriginal     = 0x9291
	tagFocalLength        = 0x920A
	tagLensModel          = 0xA434
)

// Summary merges the blocks into a Summary. Blocks that fail to parse are
// skipped.
func (m *Metadata) Summary() Summary {
	s := Summary{Orientation: 1}
	e, _ := m.ParseEXIF()
	x, _ := m.ParseXMP()
	i, _ := m.ParseIPTC()
	if e == nil {
		e = &exif.Data{}
	}
	if x == nil {
		x = &xmp.Packet{}
	}
	if i == nil {
		i = &iptc.Data{}
	}
	estr := func(ifd exif.IFD, id uint16) string {
		if t := e.Find(ifd, id); t != nil {
			return strings.TrimSpace(t.Str)
		}
		return ""
	}
	efloat := func(ifd exif.IFD, id uint16) float64 {
		if t := e.Find(ifd, id); t != nil {
			if v, ok := t.Float(); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
				return v
			}
		}
		return 0
	}

	s.Title = first(x.Text(xmp.NsDC, "title"), i.Text(iptc.ObjectName))
	s.Description = first(x.Text(xmp.NsDC, "description"), i.Text(iptc.Caption), estr(exif.IFD0, tagImageDescription))
	s.Keywords = firstList(x.Strings(xmp.NsDC, "subject"), i.Texts(iptc.Keywords))
	var artists []string
	for _, a := range strings.Split(estr(exif.IFD0, tagArtist), ";") {
		if a = strings.TrimSpace(a); a != "" {
			artists = append(artists, a)
		}
	}
	s.Creators = firstList(x.Strings(xmp.NsDC, "creator"), i.Texts(iptc.Byline), artists)
	s.Copyright = first(x.Text(xmp.NsDC, "rights"), i.Text(iptc.CopyrightNotice), estr(exif.IFD0, tagCopyright))
	if r, err := strconv.ParseFloat(x.Text(xmp.NsXMP, "Rating"), 64); err == nil && !math.IsNaN(r) {
		s.Rating = clampRating(r)
	} else if t := e.Find(exif.IFD0, tagRating); t != nil && len(t.Ints) > 0 {
		s.Rating = clampRating(float64(t.Ints[0]))
	}

	// Capture time.
	if t, ok := exifTime(estr(exif.ExifIFD, exif.TagDateTimeOriginal), estr(exif.ExifIFD, tagSubSecOriginal), estr(exif.ExifIFD, tagOffsetTimeOriginal)); ok {
		s.Taken, s.TakenZone = t.time, t.zone
	} else if t, ok := xmpTime(first(x.Text(xmp.NsExif, "DateTimeOriginal"), x.Text(xmp.NsPhotoshop, "DateCreated"))); ok {
		s.Taken, s.TakenZone = t.time, t.zone
	} else if t, ok := iptcTime(i.Text(iptc.DateCreated), i.Text(iptc.TimeCreated)); ok {
		s.Taken, s.TakenZone = t.time, t.zone
	}

	// Position.
	if lat, ok := exifCoord(e, 1, 2); ok {
		if lon, ok := exifCoord(e, 3, 4); ok {
			s.HasGPS, s.Latitude, s.Longitude = true, lat, lon
		}
	}
	if !s.HasGPS {
		lat, ok1 := xmpCoord(x.Text(xmp.NsExif, "GPSLatitude"), 90)
		lon, ok2 := xmpCoord(x.Text(xmp.NsExif, "GPSLongitude"), 180)
		if ok1 && ok2 {
			s.HasGPS, s.Latitude, s.Longitude = true, lat, lon
		}
	}
	if t := e.Find(exif.GPSIFD, 6); t != nil {
		if v, ok := t.Float(); ok && !math.IsNaN(v) {
			s.HasAltitude, s.Altitude = true, v
			if r := e.Find(exif.GPSIFD, 5); r != nil && len(r.Ints) > 0 && r.Ints[0] == 1 {
				s.Altitude = -v
			}
		}
	} else if v, ok := parseRational(x.Text(xmp.NsExif, "GPSAltitude")); ok {
		s.HasAltitude, s.Altitude = true, v
		if x.Text(xmp.NsExif, "GPSAltitudeRef") == "1" {
			s.Altitude = -v
		}
	}

	// Camera.
	s.Make = first(estr(exif.IFD0, exif.TagMake), x.Text(xmp.NsTIFF, "Make"))
	s.Model = first(estr(exif.IFD0, exif.TagModel), x.Text(xmp.NsTIFF, "Model"))
	s.Lens = first(estr(exif.ExifIFD, tagLensModel), x.Text(xmp.NsExifEX, "LensModel"), x.Text(xmp.NsAux, "Lens"))
	s.ExposureTime = firstNum(efloat(exif.ExifIFD, tagExposureTime), x.Text(xmp.NsExif, "ExposureTime"))
	s.FNumber = firstNum(efloat(exif.ExifIFD, tagFNumber), x.Text(xmp.NsExif, "FNumber"))
	s.FocalLength = firstNum(efloat(exif.ExifIFD, tagFocalLength), x.Text(xmp.NsExif, "FocalLength"))
	if v := efloat(exif.ExifIFD, tagISO); v > 0 {
		s.ISO = int(v)
	} else if v := x.Strings(xmp.NsExif, "ISOSpeedRatings"); len(v) > 0 {
		s.ISO, _ = strconv.Atoi(v[0])
	}
	if t := e.Find(exif.IFD0, exif.TagOrientation); t != nil {
		s.Orientation = e.Orientation()
	} else if o, err := strconv.Atoi(x.Text(xmp.NsTIFF, "Orientation")); err == nil && o >= 1 && o <= 8 {
		s.Orientation = o
	}
	return s
}

func first(vs ...string) string {
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func firstList(ls ...[]string) []string {
	for _, l := range ls {
		if len(l) > 0 {
			return l
		}
	}
	return nil
}

func firstNum(v float64, s string) float64 {
	if v != 0 {
		return v
	}
	f, _ := parseRational(s)
	return f
}

// parseRational parses "1/250" or "5.6".
func parseRational(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if a, b, ok := strings.Cut(s, "/"); ok {
		n, err1 := strconv.ParseFloat(a, 64)
		d, err2 := strconv.ParseFloat(b, 64)
		if err1 != nil || err2 != nil || d == 0 {
			return 0, false
		}
		return n / d, true
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// clampRating maps r to -1..5; NaN is no rating (#398: converting it to
// int is implementation-defined).
func clampRating(r float64) int {
	switch {
	case math.IsNaN(r):
		return 0
	case r < 0:
		return -1
	case r > 5:
		return 5
	}
	return int(math.Round(r))
}

type stamp struct {
	time time.Time
	zone bool
}

// exifTime parses "2006:01:02 15:04:05" with optional sub-seconds and
// "+07:00" offset.
func exifTime(dt, subsec, offset string) (stamp, bool) {
	t, err := time.Parse("2006:01:02 15:04:05", dt)
	if err != nil {
		return stamp{}, false
	}
	if n, err := strconv.Atoi(subsec); err == nil && n >= 0 && len(subsec) <= 9 {
		t = t.Add(time.Duration(n) * time.Duration(math.Pow10(9-len(subsec))))
	}
	if z, err := time.Parse("-07:00", offset); err == nil {
		_, off := z.Zone()
		return stamp{time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.FixedZone("", off)), true}, true
	}
	return stamp{t, false}, true
}

// xmpTime parses the ISO 8601 subsets XMP allows.
func xmpTime(s string) (stamp, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return stamp{t, true}, true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return stamp{t, false}, true
		}
	}
	return stamp{}, false
}

// iptcTime parses IPTC DateCreated (CCYYMMDD) and TimeCreated (HHMMSS±HHMM).
func iptcTime(d, t string) (stamp, bool) {
	day, err := time.Parse("20060102", d)
	if err != nil {
		return stamp{}, false
	}
	if tm, err := time.Parse("150405-0700", t); err == nil {
		_, off := tm.Zone()
		return stamp{time.Date(day.Year(), day.Month(), day.Day(), tm.Hour(), tm.Minute(), tm.Second(), 0, time.FixedZone("", off)), true}, true
	}
	if tm, err := time.Parse("150405", t); err == nil {
		return stamp{time.Date(day.Year(), day.Month(), day.Day(), tm.Hour(), tm.Minute(), tm.Second(), 0, time.UTC), false}, true
	}
	return stamp{day, false}, true
}

// exifCoord reads a GPS coordinate from its reference and value tags.
func exifCoord(e *exif.Data, refTag, valTag uint16) (float64, bool) {
	v := e.Find(exif.GPSIFD, valTag)
	if v == nil || len(v.Rats) < 3 {
		return 0, false
	}
	var parts [3]float64
	for i := range 3 {
		if v.Rats[i][1] == 0 {
			if i == 0 {
				return 0, false
			}
			continue
		}
		parts[i] = float64(v.Rats[i][0]) / float64(v.Rats[i][1])
	}
	deg := parts[0] + parts[1]/60 + parts[2]/3600
	if r := e.Find(exif.GPSIFD, refTag); r != nil && (strings.HasPrefix(r.Str, "S") || strings.HasPrefix(r.Str, "W")) {
		deg = -deg
	}
	limit := 90.0
	if valTag == 4 {
		limit = 180
	}
	if math.IsNaN(deg) || math.Abs(deg) > limit {
		return 0, false
	}
	return deg, true
}

// xmpCoord parses XMP's "DDD,MM,SSk" or "DDD,MM.mmk" form (k is N, S, E
// or W).
func xmpCoord(s string, limit float64) (float64, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return 0, false
	}
	ref := s[len(s)-1]
	parts := strings.Split(s[:len(s)-1], ",")
	if len(parts) < 1 || len(parts) > 3 {
		return 0, false
	}
	deg := 0.0
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return 0, false
		}
		deg += f / math.Pow(60, float64(i))
	}
	switch ref {
	case 'S', 's', 'W', 'w':
		deg = -deg
	case 'N', 'n', 'E', 'e':
	default:
		return 0, false
	}
	return deg, math.Abs(deg) <= limit
}
