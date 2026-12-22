package datetime

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// zone is a resolved time zone: the Go location for offsets, and the
// CLDR canonical ID used for names ("" for offset zones).
type zone struct {
	loc      *time.Location
	id       string
	resolved string
}

var (
	zoneIDsOnce sync.Once
	zoneIDs     map[string]string // lower case -> ID
	zoneCount   map[string]int    // region -> canonical location zones
)

func loadZoneIDs() {
	zoneIDsOnce.Do(func() {
		zoneIDs = map[string]string{}
		v, _ := supp("tzids")
		for _, id := range strings.Fields(v) {
			zoneIDs[strings.ToLower(id)] = id
		}
		zoneCount = map[string]int{}
		for _, r := range suppData.Prefix("und", "tzr.") {
			zoneCount[r]++
		}
	})
}

func canonicalZone(id string) string {
	if c, ok := supp("tzc." + id); ok {
		return c
	}
	return id
}

// resolveZone resolves Options.TimeZone as V8 does: offsets, the UTC
// aliases, then a case-insensitive IANA/CLDR ID.
func resolveZone(name string) (*zone, error) {
	if name == "" {
		return localZone(), nil
	}
	if off, ok := parseOffsetZone(name); ok {
		return &zone{loc: time.FixedZone(name, off), resolved: offsetString(off)}, nil
	}
	loadZoneIDs()
	lower := strings.ToLower(name)
	switch lower {
	case "utc", "gmt", "etc/utc", "etc/gmt", "etc/uct", "gmt0", "gmt+0", "gmt-0":
		return &zone{loc: time.UTC, id: "Etc/UTC", resolved: "UTC"}, nil
	}
	id, ok := zoneIDs[lower]
	if !ok {
		return nil, ErrTimeZone
	}
	canon := canonicalZone(id)
	z := &zone{id: canon, resolved: canon}
	if canon == "Etc/UTC" || canon == "Etc/GMT" {
		z.resolved = "UTC"
	}
	for _, try := range []string{id, canon} {
		if loc, err := time.LoadLocation(try); err == nil {
			z.loc = loc
			return z, nil
		}
	}
	return nil, ErrTimeZone
}

// localZone names time.Local from $TZ or the /etc/localtime link.
func localZone() *zone {
	name := strings.TrimPrefix(os.Getenv("TZ"), ":")
	if name == "" {
		if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			if i := strings.Index(p, "zoneinfo/"); i >= 0 {
				name = p[i+len("zoneinfo/"):]
			}
		}
	}
	if name != "" {
		if z, err := resolveZone(name); err == nil && z.id != "" {
			z.loc = time.Local
			return z
		}
	}
	if time.Local == time.UTC {
		return &zone{loc: time.UTC, id: "Etc/UTC", resolved: "UTC"}
	}
	return &zone{loc: time.Local, resolved: time.Local.String()}
}

// parseOffsetZone is V8's GetOffsetTimeZone: ±HH, ±HHMM or ±HH:MM.
func parseOffsetZone(s string) (int, bool) {
	sign := 1
	switch {
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	case strings.HasPrefix(s, "-"):
		s, sign = s[1:], -1
	case strings.HasPrefix(s, "−"):
		s, sign = s[len("−"):], -1
	default:
		return 0, false
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	if len(s) < 2 || !digit(s[0]) || !digit(s[1]) {
		return 0, false
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	if h > 23 {
		return 0, false
	}
	s = s[2:]
	m := 0
	if s != "" {
		s = strings.TrimPrefix(s, ":")
		if len(s) != 2 || s[0] < '0' || s[0] > '5' || !digit(s[1]) {
			return 0, false
		}
		m = int(s[0]-'0')*10 + int(s[1]-'0')
	}
	return sign * (h*3600 + m*60), true
}

func offsetString(off int) string {
	sign := byte('+')
	if off < 0 {
		sign, off = '-', -off
	}
	h, m := off/3600, off/60%60
	return string([]byte{sign, byte('0' + h/10), byte('0' + h%10), ':', byte('0' + m/10), byte('0' + m%10)})
}

func (f *Formatter) zget(key string) (string, bool) { return zoneData.Get(f.zloc, key) }

// zoneField formats z, v, O, Z, X, x and V fields (ICU's
// TimeZoneFormat::format with the style each count selects).
func (f *Formatter) zoneField(ch byte, n int, t time.Time) string {
	_, off := t.Zone()
	var name string
	short := false
	noFallback := false
	iso := ""
	switch ch {
	case 'z':
		short = n < 4
		name = f.specificName(t, short)
	case 'v':
		switch n {
		case 1:
			short = true
			name = f.genericName(t, true)
		case 4:
			name = f.genericName(t, false)
		}
	case 'O':
		short = n == 1
	case 'Z':
		switch {
		case n < 4:
			iso = "basicLocalFull"
		case n == 5:
			iso = "extFull"
		}
	case 'X', 'x':
		utc := ch == 'X'
		iso = map[int]string{1: "basicShort", 2: "basicFixed", 3: "extFixed", 4: "basicFull", 5: "extFull"}[n]
		if !utc {
			iso = "local:" + iso
		}
	case 'V':
		noFallback = true
		switch n {
		case 1:
			name = "unk"
		case 2:
			name = f.zone.id
		case 3:
			name = f.exemplar(f.zone.id)
		case 4:
			noFallback = false
			name = f.locationName(f.zone.id)
		}
	}
	if name != "" || noFallback {
		return name
	}
	if iso != "" {
		return isoOffset(off, iso)
	}
	return f.gmtOffset(off, short)
}

// metazone returns the metazone of the zone at t.
func (f *Formatter) metazone(id string, t time.Time) string {
	if t.Year() < 1970 {
		return ""
	}
	v, ok := supp("mz." + id)
	if !ok {
		return ""
	}
	u := t.UTC().Format("2006-01-02 15:04")
	for _, e := range strings.Split(v, ";") {
		p := strings.Split(e, "|")
		if len(p) != 3 {
			continue
		}
		// ICU's ZoneMeta fills a missing from/to with 1970-01-01 00:00
		// and 9999-12-31 23:59, so no zone has a metazone before 1970.
		from, to := p[1], p[2]
		if from == "" {
			from = "1970-01-01 00:00"
		}
		if to == "" {
			to = "9999-12-31 23:59"
		}
		if from <= u && u < to {
			return p[0]
		}
	}
	return ""
}

func nameKey(short bool, typ string) string {
	if short {
		return "short." + typ
	}
	return "long." + typ
}

// displayName is ICU's TimeZoneNames::getDisplayName: the zone's own
// name, else its metazone's.
func (f *Formatter) displayName(id string, short bool, typ string, t time.Time) string {
	if v, ok := f.zget("z." + id + "." + nameKey(short, typ)); ok {
		return v
	}
	if mz := f.metazone(id, t); mz != "" {
		if v, ok := f.zget("mz." + mz + "." + nameKey(short, typ)); ok {
			return v
		}
	}
	return ""
}

func (f *Formatter) specificName(t time.Time, short bool) string {
	if f.zone.id == "" {
		return ""
	}
	typ := "standard"
	if isDaylight(t) {
		typ = "daylight"
	}
	return f.displayName(f.zone.id, short, typ, t)
}

const dstCheckRange = 184 * 24 * time.Hour

// isDaylight reports whether t is in daylight time as CLDR and ICU see it.
// ICU uses IANA's rearguard data, where DST always adds to the offset. The
// main IANA format, which Go's embedded time/tzdata and some system tzdata
// packages (Debian's) use, gives a few zones negative DST: Europe/Dublin
// marks winter GMT as DST (save -1h) and summer IST as standard, so
// time.Time.IsDST is inverted there.
//
// isDaylight inverts IsDST only when a neighbouring period on both sides
// confirms it: both have the opposite DST flag and a different offset, and
// in both the period with the larger offset is not the one flagged DST. A
// change of standard offset next to a DST period has a neighbour on at most
// one side that looks inverted, so it keeps its flag, and on rearguard data
// the result always equals IsDST. Two historical main-format periods are
// known to come out as IsDST says rather than as rearguard data has them:
// Africa/Casablanca and Africa/El_Aaiun 2018-10-28 to 2019-05-05 (only one
// neighbour tells the formats apart) and Africa/Windhoek 2017-09-03 to
// 2017-10-24 (main data cannot tell them apart at all).
func isDaylight(t time.Time) bool {
	dst := t.IsDST()
	_, off := t.Zone()
	for _, dir := range [2]int{-1, 1} {
		n, ok := neighbour(t, dst, off, dir)
		if !ok {
			return dst
		}
		_, noff := n.Zone()
		if n.IsDST() == dst || noff == off || dst == (off > noff) {
			return dst
		}
	}
	return !dst
}

// neighbour returns a time in the nearest period before (dir -1) or after
// (dir 1) t whose DST flag or offset differs, skipping the 1 January splits
// Go makes in periods derived from the TZ footer. It looks at most 3
// periods away. Dublin needs all 3 in a leap year on Go with issue 81583:
// 31 December, 1 January, then the change in March.
func neighbour(t time.Time, dst bool, off, dir int) (time.Time, bool) {
	for range 3 {
		start, end := t.ZoneBounds()
		if dir < 0 {
			if start.IsZero() {
				return time.Time{}, false
			}
			t = start.Add(-time.Second)
		} else {
			if end.IsZero() {
				return time.Time{}, false
			}
			if !end.After(t) {
				// Go before 1.26.12, and 1.27 before 1.27.5, ends
				// a leap year at the start of its last UTC day
				// (golang.org/issue/81583).
				end = end.Add(24 * time.Hour)
			}
			t = end
		}
		if _, o := t.Zone(); t.IsDST() != dst || o != off {
			return t, true
		}
	}
	return time.Time{}, false
}

// genericName is ICU's TZGNCore::getDisplayName for UTZGNM_LONG/SHORT.
func (f *Formatter) genericName(t time.Time, short bool) string {
	id := f.zone.id
	if id == "" {
		return ""
	}
	if name := f.genericNonLocation(id, t, short); name != "" {
		return name
	}
	return f.locationName(id)
}

func (f *Formatter) genericNonLocation(id string, t time.Time, short bool) string {
	if v, ok := f.zget("z." + id + "." + nameKey(short, "generic")); ok {
		return v
	}
	mz := f.metazone(id, t)
	if mz == "" {
		return ""
	}
	name := ""
	if !isDaylight(t) {
		useStandard := true
		start, end := t.ZoneBounds()
		if !start.IsZero() && t.Sub(start) < dstCheckRange && isDaylight(start.Add(-time.Second)) {
			useStandard = false
		} else if !end.IsZero() && end.Sub(t) < dstCheckRange && isDaylight(end) {
			useStandard = false
		}
		if useStandard {
			if std := f.displayName(id, short, "standard", t); std != "" {
				name = std
				gen, _ := f.zget("mz." + mz + "." + nameKey(short, "generic"))
				if strings.EqualFold(std, gen) {
					name = ""
				}
			}
		}
	}
	if name != "" {
		return name
	}
	mzName, ok := f.zget("mz." + mz + "." + nameKey(short, "generic"))
	if !ok {
		return ""
	}
	golden := referenceZone(mz, f.targetRegion())
	if golden == "" || golden == id {
		return mzName
	}
	gloc, err := time.LoadLocation(golden)
	if err != nil {
		return mzName
	}
	_, off := t.Zone()
	gt := t.In(gloc)
	_, goff := gt.Zone()
	if off != goff || isDaylight(t) != isDaylight(gt) {
		return f.partialLocation(id, mz, mzName)
	}
	return mzName
}

func referenceZone(mz, region string) string {
	if v, ok := supp("mzp." + mz + "." + region); ok {
		return v
	}
	v, _ := supp("mzp." + mz + ".001")
	return v
}

func (f *Formatter) targetRegion() string {
	if f.region != "" {
		return f.region
	}
	return "001"
}

// canonicalCountry is ICU's ZoneMeta::getCanonicalCountry.
func canonicalCountry(id string) (string, bool) {
	r, ok := supp("tzr." + id)
	if !ok {
		return "", false
	}
	loadZoneIDs()
	if zoneCount[r] == 1 {
		return r, true
	}
	pz, _ := supp("pz." + r)
	return r, pz == id
}

// exemplar is ICU's getExemplarLocationName.
func (f *Formatter) exemplar(id string) string {
	if v, ok := f.zget("z." + id + ".exemplarCity"); ok {
		return v
	}
	if id == "" || strings.HasPrefix(id, "Etc/") || strings.HasPrefix(id, "SystemV/") || strings.Contains(id, "Riyadh8") {
		return ""
	}
	i := strings.LastIndexByte(id, '/')
	if i <= 0 || i+1 >= len(id) {
		return ""
	}
	return strings.ReplaceAll(id[i+1:], "_", " ")
}

func (f *Formatter) territory(r string) string {
	if v, ok := f.zget("t." + r); ok {
		return v
	}
	return r
}

// locationName is ICU's TZGNCore::getGenericLocationName.
func (f *Formatter) locationName(id string) string {
	if id == "" {
		return ""
	}
	country, primary := canonicalCountry(id)
	if country == "" {
		return ""
	}
	pat, ok := f.zget("regionFormat")
	if !ok {
		pat = "{0}"
	}
	if primary {
		return simpleFormat(pat, f.territory(country))
	}
	return simpleFormat(pat, f.exemplar(id))
}

// partialLocation is ICU's TZGNCore::getPartialLocationName.
func (f *Formatter) partialLocation(id, mz, mzName string) string {
	var loc string
	if country, _ := canonicalCountry(id); country != "" {
		if referenceZone(mz, country) == id {
			loc = f.territory(country)
		} else {
			loc = f.exemplar(id)
		}
	} else {
		loc = f.exemplar(id)
		if loc == "" {
			loc = id
		}
	}
	pat, ok := f.zget("fallbackFormat")
	if !ok {
		pat = "{1} ({0})"
	}
	return simpleFormat(pat, loc, mzName)
}

// gmtOffset is ICU's formatOffsetLocalizedGMT.
func (f *Formatter) gmtOffset(off int, short bool) string {
	gmt, ok := f.zget("gmtFormat")
	if !ok || !strings.Contains(gmt, "{0}") {
		gmt = "GMT{0}"
	}
	i := strings.Index(gmt, "{0}")
	prefix, suffix := unquote(gmt[:i]), unquote(gmt[i+3:])
	pos, neg := "+HH:mm", "-HH:mm"
	if hf, ok := f.zget("hourFormat"); ok {
		if j := strings.IndexByte(hf, ';'); j >= 0 {
			pos, neg = hf[:j], hf[j+1:]
		}
	}
	pat := pos
	if off < 0 {
		pat, off = neg, -off
	}
	h, m, s := off/3600, off/60%60, off%60
	switch {
	case s != 0:
		pat = expandOffset(pat)
	case m == 0 && short:
		pat = truncateOffset(pat)
	}
	var b strings.Builder
	b.WriteString(prefix)
	inQuote := false
	for i := 0; i < len(pat); {
		c := pat[i]
		if c == '\'' {
			if i+1 < len(pat) && pat[i+1] == '\'' {
				b.WriteByte('\'')
				i += 2
				continue
			}
			inQuote = !inQuote
			i++
			continue
		}
		if !inQuote && (c == 'H' || c == 'm' || c == 's') {
			j := i
			for j < len(pat) && pat[j] == c {
				j++
			}
			switch c {
			case 'H':
				if short {
					b.WriteString(f.num(h, 1))
				} else {
					b.WriteString(f.num(h, 2))
				}
			case 'm':
				b.WriteString(f.num(m, 2))
			case 's':
				b.WriteString(f.num(s, 2))
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	b.WriteString(suffix)
	return b.String()
}

func expandOffset(hm string) string {
	i := strings.Index(hm, "mm")
	if i < 0 {
		return hm
	}
	sep := ""
	if h := strings.LastIndexByte(hm[:i], 'H'); h >= 0 {
		sep = hm[h+1 : i]
	}
	return hm[:i+2] + sep + "ss" + hm[i+2:]
}

func truncateOffset(hm string) string {
	i := strings.Index(hm, "mm")
	if i < 0 {
		return hm
	}
	if h := strings.LastIndex(hm[:i], "HH"); h >= 0 {
		return hm[:h+2]
	}
	if h := strings.LastIndexByte(hm[:i], 'H'); h >= 0 {
		return hm[:h+1]
	}
	return hm
}

func unquote(s string) string {
	if !strings.Contains(s, "'") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// isoOffset is ICU's formatOffsetISO8601 for the X/x/Z styles.
func isoOffset(off int, style string) string {
	local := strings.HasPrefix(style, "local:")
	style = strings.TrimPrefix(style, "local:")
	basic := strings.HasPrefix(style, "basic")
	isShort := strings.HasSuffix(style, "Short")
	ignoreSec := isShort || strings.HasSuffix(style, "Fixed")
	abs := off
	if abs < 0 {
		abs = -abs
	}
	if !local && (abs == 0 || (ignoreSec && abs < 60)) {
		return "Z"
	}
	fields := [3]int{abs / 3600, abs / 60 % 60, abs % 60}
	minF, maxF := 1, 2
	if isShort {
		minF = 0
	}
	if ignoreSec {
		maxF = 1
	}
	last := maxF
	for last > minF && fields[last] == 0 {
		last--
	}
	sign := byte('+')
	if off < 0 {
		for i := 0; i <= last; i++ {
			if fields[i] != 0 {
				sign = '-'
				break
			}
		}
	}
	b := []byte{sign}
	for i := 0; i <= last; i++ {
		if !basic && i != 0 {
			b = append(b, ':')
		}
		b = append(b, byte('0'+fields[i]/10), byte('0'+fields[i]%10))
	}
	return string(b)
}
