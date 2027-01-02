// Package datetime formats dates and times for a locale as ECMA-402
// Intl.DateTimeFormat does in V8 (Node, Chrome): the same option model,
// ICU's DateTimePatternGenerator skeleton matching, and ICU's
// SimpleDateFormat field formatting and time zone names, over CLDR 48.2
// Gregorian calendar and time zone data.
//
// Only the Gregorian calendar (proleptic, as in ECMAScript) is
// implemented: locales whose default calendar is another one (th, fa,
// ar-SA) and -u-ca-/Calendar requests for other calendars format in
// Gregorian, and Resolved reports "gregory".
//
// Time zones come from the Go time package, so the system tzdata (or an
// embedded time/tzdata) must know the zone.
//
// A locale is available when ICU ships it, as V8 decides for
// Intl.DateTimeFormat. Any other locale formats as "en-US" and drops its
// -u- keywords, as Intl does when it falls back to its default locale
// (en-US in Node with no LANG set): one CLDR does not know ("zz-QQ",
// "und") or one ICU does not ship ("jbo", "la", even "gn", for which CLDR
// has month names). A partial match ("fr-QQ", or "az-Arab" for "az") uses
// its language's data and keeps its own tag, and so its region's (or its
// likely region's) hour cycle: "az-Arab-IQ" gives h12 where Node, which
// reports "az", gives h23, and "en-Shaw" gives h23 (from GB) where Node,
// which reports "en", gives h12.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package datetime

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/intlplain"
	"git.radon.win/radon/radgo/radlib/intl/internal/cldrdata"
	"git.radon.win/radon/radgo/radlib/intl/internal/icuhook"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/number"
)

// Options mirror Intl.DateTimeFormat's. Empty strings mean undefined.
type Options struct {
	Weekday   string // "narrow", "short", "long"
	Era       string // "narrow", "short", "long"
	Year      string // "numeric", "2-digit"
	Month     string // "numeric", "2-digit", "narrow", "short", "long"
	Day       string // "numeric", "2-digit"
	DayPeriod string // "narrow", "short", "long"
	Hour      string // "numeric", "2-digit"
	Minute    string // "numeric", "2-digit"
	Second    string // "numeric", "2-digit"
	// FractionalSecondDigits is 1 to 3; 0 means undefined.
	FractionalSecondDigits int
	// TimeZoneName is "short", "long", "shortOffset", "longOffset",
	// "shortGeneric" or "longGeneric".
	TimeZoneName string

	DateStyle string // "full", "long", "medium", "short"
	TimeStyle string // "full", "long", "medium", "short"

	Hour12    *bool  // overrides HourCycle
	HourCycle string // "h11", "h12", "h23", "h24"

	// TimeZone is an IANA name (case-insensitive) or an offset such as
	// "+05:30". Empty means the local zone (time.Local), named from $TZ
	// or /etc/localtime when possible.
	TimeZone string

	Calendar        string // only "gregory" and "iso8601" change nothing
	NumberingSystem string
	FormatMatcher   string // "best fit" (default) or "basic"; both use best fit

	// Defaults selects which fields are filled in when no date or time
	// field (and no style) is given: "date" (default, as for format()),
	// "time" (as for toLocaleTimeString) or "all" (toLocaleString).
	Defaults string
}

// Bool returns a pointer to b, for Options.Hour12.
func Bool(b bool) *bool { return &b }

// Part is one piece of formatted output. Type is "weekday", "era",
// "year", "month", "day", "dayPeriod", "hour", "minute", "second",
// "fractionalSecond", "timeZoneName" or "literal".
type Part struct{ Type, Value string }

// Resolved reports the options in effect, as resolvedOptions() does.
// Locale is "en-US" for a locale that is not available (see the package
// doc).
type Resolved struct {
	Locale, Calendar, NumberingSystem, TimeZone string
	HourCycle                                   string // "" when the format has no hour
	Hour12                                      *bool
	Weekday, Era, Year, Month, Day, DayPeriod   string
	Hour, Minute, Second, TimeZoneName          string
	FractionalSecondDigits                      int
	DateStyle, TimeStyle                        string
}

// ErrOption reports an invalid option value or combination.
var ErrOption = errors.New("datetime: invalid option")

// ErrTimeZone reports an unknown time zone.
var ErrTimeZone = errors.New("datetime: invalid time zone")

func optErr(name, v string) error { return fmt.Errorf("%w: %s %q", ErrOption, name, v) }

func pick(name, v string, allowed ...string) error {
	if v == "" {
		return nil
	}
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return optErr(name, v)
}

type item struct {
	ch   byte // 0 for literal text
	n    int
	text string
}

// Formatter formats instants with fixed options.
type Formatter struct {
	zones     *cldrdata.Store // nil without names of time zones
	loc, zloc string
	region    string // target region for zone names
	pattern   string
	items     []item
	digits    [10]string
	zone      *zone
	dp        *dayPeriodRules
	hasMinute bool
	hasSecond bool
	r         Resolved

	// For formatRange: the hour character of the interval locale, the
	// locale's decimal separator, and the lazily built interval format.
	ivHour byte
	dec    string
	iv     *ivOnce
}

type hourCycle string

const (
	hcNone hourCycle = ""
	h11    hourCycle = "h11"
	h12    hourCycle = "h12"
	h23    hourCycle = "h23"
	h24    hourCycle = "h24"
)

func hcChar(hc hourCycle) byte {
	switch hc {
	case h11:
		return 'K'
	case h12:
		return 'h'
	case h23:
		return 'H'
	case h24:
		return 'k'
	}
	return 'j'
}

func hcFromChar(c byte) hourCycle {
	switch c {
	case 'K':
		return h11
	case 'h':
		return h12
	case 'H':
		return h23
	case 'k':
		return h24
	}
	return hcNone
}

// New returns a Formatter for a BCP 47 locale tag.
func New(tag string, o Options) (*Formatter, error) {
	return newFormatter(tag, o, zoneData)
}

func init() {
	intlplain.Date = func(tag string, opts any) (any, error) {
		return newFormatter(tag, opts.(Options), nil)
	}
}

// newFormatter is New with the names of time zones. Only New refers to
// zoneData, so that the linker can leave that out (see internal/intlplain);
// without it, a format that has the name of a zone is an error.
func newFormatter(tag string, o Options, zones *cldrdata.Store) (*Formatter, error) {
	t, err := locale.Parse(tag)
	if err != nil {
		return nil, err
	}
	if err := checkOptions(&o); err != nil {
		return nil, err
	}
	if zones == nil && (o.TimeZoneName != "" || o.TimeStyle == "full" || o.TimeStyle == "long") {
		return nil, errors.New("datetime: no names of time zones here")
	}
	f := &Formatter{zones: zones}
	t, ok := calData.Fallback(t)
	if !ok {
		tag = cldrdata.DefaultLocale
	}
	f.loc = calData.Resolve(t)
	if zones != nil {
		f.zloc = zones.Resolve(t)
	}
	f.region = t.Region
	if f.region == "" {
		if m, err := t.Maximize(); err == nil {
			f.region = m.Region
		}
	}

	// Locale keywords V8 honors: ca, nu, hc.
	resolvedTag := locale.Tag{Language: t.Language, Script: t.Script, Region: t.Region, Variants: t.Variants}
	icuTag := resolvedTag
	if ca, ok := t.Keyword("ca"); ok && (ca == "gregory" || ca == "iso8601") && (o.Calendar == "" || o.Calendar == ca) {
		resolvedTag.SetKeyword("ca", ca)
		icuTag.SetKeyword("ca", ca)
	}
	nf, err := icuNumber(tag, number.Options{UseGrouping: "false", NumberingSystem: o.NumberingSystem})
	if err != nil {
		return nil, err
	}
	nu := nf.Resolved().NumberingSystem
	if kw, ok := t.Keyword("nu"); ok && number.IsNumberingSystem(kw) && (o.NumberingSystem == "" || o.NumberingSystem == kw) {
		resolvedTag.SetKeyword("nu", kw)
	}
	tagHC, hasTagHC := t.Keyword("hc")
	if hasTagHC && hcFromChar(map[string]byte{"h11": 'K', "h12": 'h', "h23": 'H', "h24": 'k'}[tagHC]) == hcNone {
		hasTagHC = false
	}
	if hasTagHC {
		resolvedTag.SetKeyword("hc", tagHC)
		icuTag.SetKeyword("hc", tagHC)
	}
	f.setDigits(nf)
	dec := "."
	if ps, err := nf.FormatStringToParts("0.5"); err == nil {
		for _, p := range ps {
			if p.Type == "decimal" {
				dec = p.Value
			}
		}
	}
	g := newGenerator(f.loc, defaultHourChar(icuTag), dec, false)
	// ICU's SimpleDateFormat builds style time patterns with a generator
	// when the tag has -u-rg-/-u-hc- or the data locale differs from it.
	var styleGen *generator
	_, hasRG := t.Keyword("rg")
	dl, _ := locale.Parse(f.loc)
	if hasRG || hasTagHC || (t.Region != "" && dl.Region != t.Region) || (f.loc != "und" && dl.Language != t.Canonical().Language) {
		styleGen = newGenerator(f.loc, g.hourChar, dec, true)
	}

	// Hour cycle, as in V8's CreateDateTimeFormat.
	optHC := hourCycle(o.HourCycle)
	if o.Hour12 != nil {
		optHC = hcNone
	}
	hcDefault := hcFromChar(g.hourChar)
	hc := optHC
	if hc == hcNone && hasTagHC {
		hc = hourCycle(tagHC)
	}
	if o.Hour12 != nil {
		if *o.Hour12 {
			hc = h12
			if hcDefault == h11 || hcDefault == h12 {
				hc = hcDefault
			} else if t.Region == "JP" {
				hc = h11
			}
		} else {
			hc = h23
			if hcDefault == h23 || hcDefault == h24 {
				hc = hcDefault
			}
		}
	} else if hc == hcNone {
		hc = hcDefault
	}

	var skel strings.Builder
	explicit := false
	hasHour := false
	add := func(v string, m map[string]string) {
		if v != "" {
			skel.WriteString(m[v])
			explicit = true
		}
	}
	add(o.Weekday, map[string]string{"narrow": "EEEEE", "long": "EEEE", "short": "EEE"})
	add(o.Era, map[string]string{"narrow": "GGGGG", "long": "GGGG", "short": "GGG"})
	add(o.Year, map[string]string{"2-digit": "yy", "numeric": "y"})
	add(o.Month, map[string]string{"narrow": "MMMMM", "long": "MMMM", "short": "MMM", "2-digit": "MM", "numeric": "M"})
	add(o.Day, map[string]string{"2-digit": "dd", "numeric": "d"})
	add(o.DayPeriod, map[string]string{"narrow": "BBBBB", "long": "BBBB", "short": "B"})
	hch := string(hcChar(hc))
	if o.Hour != "" {
		hasHour = true
	}
	add(o.Hour, map[string]string{"2-digit": hch + hch, "numeric": hch})
	add(o.Minute, map[string]string{"2-digit": "mm", "numeric": "m"})
	add(o.Second, map[string]string{"2-digit": "ss", "numeric": "s"})
	if o.FractionalSecondDigits > 0 {
		skel.WriteString(strings.Repeat("S", o.FractionalSecondDigits))
		explicit = true
	}
	add(o.TimeZoneName, map[string]string{"long": "zzzz", "short": "z", "longOffset": "OOOO", "shortOffset": "O", "longGeneric": "vvvv", "shortGeneric": "v"})

	var pattern string
	dtfHC := hcNone
	if o.TimeStyle != "" {
		dtfHC = hc
	}
	if o.DateStyle != "" || o.TimeStyle != "" {
		if explicit {
			return nil, fmt.Errorf("%w: dateStyle/timeStyle with explicit fields", ErrOption)
		}
		pattern = stylePattern(g, styleGen, f.loc, o.DateStyle, o.TimeStyle, dtfHC)
	} else {
		dateFields := o.Weekday != "" || o.Year != "" || o.Month != "" || o.Day != ""
		timeFields := o.DayPeriod != "" || o.Hour != "" || o.Minute != "" || o.Second != "" || o.FractionalSecondDigits > 0
		need := !dateFields && !timeFields
		switch o.Defaults {
		case "", "date":
			if need {
				skel.WriteString("yMd")
			}
		case "time":
			if need {
				skel.WriteString(hch + "ms")
			}
		case "all":
			if need {
				skel.WriteString("yMd" + hch + "ms")
			}
		}
		if hasHour || (need && o.Defaults != "" && o.Defaults != "date") {
			dtfHC = hc
		}
		pattern = replaceHourCycle(g.bestPattern(skel.String()), dtfHC)
	}

	f.dec = dec
	f.ivHour = g.hourChar
	if dtfHC != hcNone {
		f.ivHour = hcChar(dtfHC)
	}
	f.iv = &ivOnce{}

	f.zone, err = resolveZone(o.TimeZone)
	if err != nil {
		return nil, err
	}
	f.setPattern(pattern)
	f.dp = dayPeriodsFor(t)

	// Resolved options.
	if (o.Hour12 != nil || o.HourCycle != "") && hasTagHC && hourCycle(tagHC) != dtfHC {
		kept := resolvedTag.Keywords[:0]
		for _, k := range resolvedTag.Keywords {
			if k.Key != "hc" {
				kept = append(kept, k)
			}
		}
		resolvedTag.Keywords = kept
	}
	f.r.Locale = resolvedTag.Canonical().String()
	f.r.Calendar = "gregory"
	if ca, ok := resolvedTag.Keyword("ca"); ok {
		f.r.Calendar = ca
	}
	if o.Calendar == "iso8601" {
		f.r.Calendar = "iso8601"
	}
	f.r.NumberingSystem = nu
	f.r.TimeZone = f.zone.resolved
	if dtfHC != hcNone && f.hasHourField() {
		f.r.HourCycle = string(dtfHC)
		f.r.Hour12 = Bool(dtfHC == h11 || dtfHC == h12)
	} else if dtfHC != hcNone && o.TimeStyle != "" {
		f.r.HourCycle = string(dtfHC)
		f.r.Hour12 = Bool(dtfHC == h11 || dtfHC == h12)
	}
	f.r.DateStyle, f.r.TimeStyle = o.DateStyle, o.TimeStyle
	if o.DateStyle == "" && o.TimeStyle == "" {
		f.resolveFields(pattern)
	}
	return f, nil
}

func checkOptions(o *Options) error {
	for _, c := range []struct{ name, v string }{
		{"weekday", o.Weekday}, {"era", o.Era}, {"dayPeriod", o.DayPeriod},
	} {
		if err := pick(c.name, c.v, "narrow", "short", "long"); err != nil {
			return err
		}
	}
	for _, c := range []struct{ name, v string }{
		{"year", o.Year}, {"day", o.Day}, {"hour", o.Hour}, {"minute", o.Minute}, {"second", o.Second},
	} {
		if err := pick(c.name, c.v, "numeric", "2-digit"); err != nil {
			return err
		}
	}
	if err := pick("month", o.Month, "numeric", "2-digit", "narrow", "short", "long"); err != nil {
		return err
	}
	if o.FractionalSecondDigits < 0 || o.FractionalSecondDigits > 3 {
		return optErr("fractionalSecondDigits", fmt.Sprint(o.FractionalSecondDigits))
	}
	if err := pick("timeZoneName", o.TimeZoneName, "short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"); err != nil {
		return err
	}
	if err := pick("dateStyle", o.DateStyle, "full", "long", "medium", "short"); err != nil {
		return err
	}
	if err := pick("timeStyle", o.TimeStyle, "full", "long", "medium", "short"); err != nil {
		return err
	}
	if err := pick("hourCycle", o.HourCycle, "h11", "h12", "h23", "h24"); err != nil {
		return err
	}
	if err := pick("formatMatcher", o.FormatMatcher, "basic", "best fit"); err != nil {
		return err
	}
	if err := pick("defaults", o.Defaults, "date", "time", "all"); err != nil {
		return err
	}
	if o.NumberingSystem != "" && !isType(o.NumberingSystem) {
		return optErr("numberingSystem", o.NumberingSystem)
	}
	if o.Calendar != "" && !isType(o.Calendar) {
		return optErr("calendar", o.Calendar)
	}
	return nil
}

// isType checks the Unicode "type" production (alphanum{3,8} groups).
func isType(s string) bool {
	for _, p := range strings.Split(s, "-") {
		if len(p) < 3 || len(p) > 8 {
			return false
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}

// stylePattern is V8's DateTimeStylePattern over ICU's
// DateFormat::createDateTimeInstance.
func stylePattern(g, styleGen *generator, loc, dateStyle, timeStyle string, hc hourCycle) string {
	get := func(key string) string { v, _ := calData.Get(loc, key); return v }
	timePat := ""
	if timeStyle != "" {
		timePat = get("tf." + timeStyle)
		if styleGen != nil {
			sk := map[string]string{"full": "jmmsszzzz", "long": "jmmssz", "medium": "jmmss", "short": "jmm"}[timeStyle]
			timePat = styleGen.bestPatternOpt(sk, 0)
		}
	}
	var pattern string
	switch {
	case dateStyle != "" && timeStyle != "":
		glue, ok := atTime(loc, dateStyle)
		if !ok {
			glue = get("dtf." + dateStyle)
		}
		pattern = simpleFormat(glue, timePat, get("df."+dateStyle))
	case dateStyle != "":
		return get("df." + dateStyle)
	default:
		pattern = timePat
	}
	if hc == hcFromPattern(pattern) {
		return pattern
	}
	skel := newSkeleton(pattern).skeletonString()
	var b strings.Builder
	to := hcChar(hc)
	for i := 0; i < len(skel); i++ {
		switch c := skel[i]; c {
		case 'a', 'b', 'B':
		case 'h', 'H', 'K', 'k':
			b.WriteByte(to)
		default:
			b.WriteByte(c)
		}
	}
	return replaceHourCycle(g.bestPattern(b.String()), hc)
}

func hcFromPattern(p string) hourCycle {
	inQuote := false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '\'':
			inQuote = !inQuote
		case 'K', 'h', 'H', 'k':
			if !inQuote {
				return hcFromChar(c)
			}
		}
	}
	return hcNone
}

// replaceHourCycle is V8's ReplaceHourCycleInPattern.
func replaceHourCycle(p string, hc hourCycle) string {
	if hc == hcNone {
		return p
	}
	to := hcChar(hc)
	var b strings.Builder
	replace := true
	var last byte
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch c {
		case '\'':
			replace = !replace
			b.WriteByte(c)
		case 'H', 'h', 'K', 'k':
			if replace && last == 'd' {
				b.WriteByte(' ')
			}
			if replace {
				b.WriteByte(to)
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
		last = c
	}
	return b.String()
}

func (f *Formatter) setDigits(nf *number.Formatter) {
	s, err := nf.FormatString("1234567890")
	if err == nil && utf8.RuneCountInString(s) == 10 {
		i := 0
		for _, r := range s {
			f.digits[(i+1)%10] = string(r)
			i++
		}
		return
	}
	for i := range f.digits {
		f.digits[i] = string(rune('0' + i))
	}
}

// setPattern compiles an LDML pattern into items.
func (f *Formatter) setPattern(p string) {
	f.pattern = p
	f.items = f.items[:0]
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			f.items = append(f.items, item{text: lit.String()})
			lit.Reset()
		}
	}
	inQuote := false
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == '\'':
			if i+1 < len(p) && p[i+1] == '\'' {
				lit.WriteByte('\'')
				i += 2
				continue
			}
			inQuote = !inQuote
			i++
		case !inQuote && isLetter(c):
			flush()
			j := i
			for j < len(p) && p[j] == c {
				j++
			}
			f.items = append(f.items, item{ch: c, n: j - i})
			switch c {
			case 'm':
				f.hasMinute = true
			case 's':
				f.hasSecond = true
			}
			i = j
		default:
			lit.WriteByte(c)
			i++
		}
	}
	flush()
}

func (f *Formatter) hasHourField() bool {
	for _, it := range f.items {
		switch it.ch {
		case 'h', 'H', 'k', 'K':
			return true
		}
	}
	return false
}

// resolveFields is the component part of V8's ResolvedOptions: the first
// matching letter run found anywhere in the pattern.
func (f *Formatter) resolveFields(p string) {
	find := func(pairs ...string) string {
		for i := 0; i+1 < len(pairs); i += 2 {
			if strings.Contains(p, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	f.r.Weekday = find("EEEEE", "narrow", "EEEE", "long", "EEE", "short", "ccccc", "narrow", "cccc", "long", "ccc", "short")
	f.r.Era = find("GGGGG", "narrow", "GGGG", "long", "GGG", "short")
	f.r.Year = find("yy", "2-digit", "y", "numeric")
	f.r.Month = find("MMMMM", "narrow", "MMMM", "long", "MMM", "short", "MM", "2-digit", "M", "numeric",
		"LLLLL", "narrow", "LLLL", "long", "LLL", "short", "LL", "2-digit", "L", "numeric")
	f.r.Day = find("dd", "2-digit", "d", "numeric")
	f.r.DayPeriod = find("BBBBB", "narrow", "bbbbb", "narrow", "BBBB", "long", "bbbb", "long", "B", "short", "b", "short")
	f.r.Hour = find("HH", "2-digit", "H", "numeric", "hh", "2-digit", "h", "numeric", "kk", "2-digit", "k", "numeric", "KK", "2-digit", "K", "numeric")
	f.r.Minute = find("mm", "2-digit", "m", "numeric")
	f.r.Second = find("ss", "2-digit", "s", "numeric")
	n := 0
	for i := 0; i < len(p) && n < 3; i++ {
		if p[i] == 'S' {
			n++
		}
	}
	f.r.FractionalSecondDigits = n
	f.r.TimeZoneName = find("zzzz", "long", "z", "short", "OOOO", "longOffset", "O", "shortOffset", "vvvv", "longGeneric", "v", "shortGeneric")
}

// Resolved returns the options in effect.
func (f *Formatter) Resolved() Resolved { return f.r }

// Pattern returns the LDML date pattern the Formatter uses.
func (f *Formatter) Pattern() string { return f.pattern }

// Format formats t in the Formatter's time zone.
func (f *Formatter) Format(t time.Time) string {
	var b strings.Builder
	for _, p := range f.FormatToParts(t) {
		b.WriteString(p.Value)
	}
	return b.String()
}

// FormatMillis formats an ECMAScript time value (milliseconds since the
// epoch). It fails for NaN, infinities and values beyond ±8.64e15.
func (f *Formatter) FormatMillis(ms float64) (string, error) {
	t, err := fromMillis(ms)
	if err != nil {
		return "", err
	}
	return f.Format(t), nil
}

// FormatMillisToParts is FormatMillis returning parts.
func (f *Formatter) FormatMillisToParts(ms float64) ([]Part, error) {
	t, err := fromMillis(ms)
	if err != nil {
		return nil, err
	}
	return f.FormatToParts(t), nil
}

// ErrRange reports an invalid time value.
var ErrRange = errors.New("datetime: invalid time value")

func fromMillis(ms float64) (time.Time, error) {
	if math.IsNaN(ms) || math.Abs(ms) > 8.64e15 {
		return time.Time{}, ErrRange
	}
	ms = math.Trunc(ms)
	if ms == 0 {
		ms = 0 // -0
	}
	sec := math.Floor(ms / 1000)
	return time.Unix(int64(sec), int64(ms-sec*1000)*1e6), nil
}

var partType = map[byte]string{
	'G': "era", 'y': "year", 'Y': "year", 'u': "year", 'U': "yearName", 'r': "relatedYear",
	'M': "month", 'L': "month", 'd': "day",
	'h': "hour", 'H': "hour", 'k': "hour", 'K': "hour", 'm': "minute", 's': "second",
	'S': "fractionalSecond", 'E': "weekday", 'e': "weekday", 'c': "weekday",
	'a': "dayPeriod", 'b': "dayPeriod", 'B': "dayPeriod",
	'z': "timeZoneName", 'Z': "timeZoneName", 'v': "timeZoneName", 'V': "timeZoneName",
	'O': "timeZoneName", 'X': "timeZoneName", 'x': "timeZoneName",
}

// FormatToParts formats t into typed parts.
func (f *Formatter) FormatToParts(t time.Time) []Part {
	var out []Part
	for _, p := range f.fieldParts(t) {
		if n := len(out); p.ch == 0 && n > 0 && out[n-1].Type == "literal" {
			out[n-1].Value += p.Value
			continue
		}
		out = append(out, p.Part)
	}
	return out
}

// fieldPart is a Part with the pattern letter it came from (0 for a
// literal).
type fieldPart struct {
	Part
	ch byte
}

// fieldParts formats t into unmerged parts.
func (f *Formatter) fieldParts(t time.Time) []fieldPart {
	t = t.In(f.zone.loc)
	var out []fieldPart
	for _, it := range f.items {
		if it.ch == 0 {
			if it.text != "" {
				out = append(out, fieldPart{Part{"literal", it.text}, 0})
			}
			continue
		}
		v, typ := f.field(it.ch, it.n, t)
		if typ == "" {
			typ = partType[it.ch]
		}
		if typ == "" {
			if it.ch == 'l' {
				continue
			}
			typ = "unknown"
		}
		if v == "" {
			continue
		}
		out = append(out, fieldPart{Part{typ, v}, it.ch})
	}
	return out
}

func (f *Formatter) num(v, minDigits int) string {
	s := fmt.Sprint(v)
	if len(s) > 10 {
		s = s[len(s)-10:]
	}
	for len(s) < minDigits {
		s = "0" + s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteString(f.digits[s[i]-'0'])
	}
	return b.String()
}

var weekdayKeys = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func widthName(n int, short bool) string {
	switch {
	case n == 4:
		return "wide"
	case n == 5:
		return "narrow"
	case n == 6 && short:
		return "short"
	}
	return "abbreviated"
}

func (f *Formatter) sym(key string) string {
	v, _ := calData.Get(f.loc, key)
	return v
}

// field formats one pattern field (ICU's SimpleDateFormat::subFormat).
// A non-empty second result overrides the part type.
func (f *Formatter) field(ch byte, n int, t time.Time) (string, string) {
	year, month, day := t.Date()
	switch ch {
	case 'G':
		era := "1"
		if year <= 0 {
			era = "0"
		}
		w := "Abbr"
		if n == 4 {
			w = "Names"
		} else if n == 5 {
			w = "Narrow"
		}
		return f.sym("G." + w + "." + era), ""
	case 'y', 'Y', 'U', 'r':
		y := year
		if y <= 0 {
			y = 1 - y
		}
		if n == 2 {
			return f.num(y%100, 2), ""
		}
		return f.num(y, n), ""
	case 'u':
		if year < 0 {
			return "-" + f.num(-year, n), ""
		}
		return f.num(year, n), ""
	case 'M', 'L':
		ctx := "format"
		if ch == 'L' {
			ctx = "stand-alone"
		}
		if n >= 3 {
			return f.sym(fmt.Sprintf("M.%s.%s.%d", ctx, widthName(n, false), int(month))), ""
		}
		return f.num(int(month), n), ""
	case 'd':
		return f.num(day, n), ""
	case 'D':
		return f.num(t.YearDay(), n), ""
	case 'F':
		return f.num((day-1)/7+1, n), ""
	case 'E', 'e', 'c':
		if ch != 'E' && n < 3 {
			// Local day of week, with Sunday first.
			return f.num(int(t.Weekday())+1, n), ""
		}
		ctx := "format"
		if ch == 'c' {
			ctx = "stand-alone"
		}
		return f.sym("E." + ctx + "." + widthName(n, true) + "." + weekdayKeys[t.Weekday()]), ""
	case 'a':
		return f.ampm(n, t), ""
	case 'b':
		if h := t.Hour(); h == 12 && (!f.hasMinute || t.Minute() == 0) && (!f.hasSecond || t.Second() == 0) {
			if v, ok := calData.Get(f.loc, "P.format."+dpWidth(n)+".noon"); ok {
				return v, ""
			}
		}
		return f.ampm(n, t), ""
	case 'B':
		return f.flexibleDayPeriod(n, t), ""
	case 'h':
		h := t.Hour() % 12
		if h == 0 {
			h = 12
		}
		return f.num(h, n), ""
	case 'H':
		return f.num(t.Hour(), n), ""
	case 'k':
		h := t.Hour()
		if h == 0 {
			h = 24
		}
		return f.num(h, n), ""
	case 'K':
		return f.num(t.Hour()%12, n), ""
	case 'm':
		return f.num(t.Minute(), n), ""
	case 's':
		return f.num(t.Second(), n), ""
	case 'S':
		ms := t.Nanosecond() / 1e6
		minD := n
		if n > 3 {
			minD = 3
		}
		switch n {
		case 1:
			ms /= 100
		case 2:
			ms /= 10
		}
		s := f.num(ms, minD)
		if n > 3 {
			s += f.num(0, n-3)
		}
		return s, ""
	case 'Q', 'q':
		return f.num((int(month)-1)/3+1, n), ""
	case 'w':
		_, w := t.ISOWeek()
		return f.num(w, n), ""
	case 'W':
		return f.num((day-1)/7+1, n), ""
	case 'z', 'Z', 'v', 'V', 'O', 'X', 'x':
		return f.zoneField(ch, n, t), ""
	}
	return "", ""
}

func dpWidth(n int) string {
	switch {
	case n == 4 || n > 5:
		return "wide"
	case n == 5:
		return "narrow"
	}
	return "abbreviated"
}

func (f *Formatter) ampm(n int, t time.Time) string {
	k := "am"
	if t.Hour() >= 12 {
		k = "pm"
	}
	w := "abbreviated"
	if n == 4 {
		w = "wide"
	} else if n == 5 {
		w = "narrow"
	}
	return f.sym("P.format." + w + "." + k)
}

// flexibleDayPeriod is ICU's 'B' (UDAT_FLEXIBLE_DAY_PERIOD_FIELD).
func (f *Formatter) flexibleDayPeriod(n int, t time.Time) string {
	if f.dp == nil {
		return f.ampm(n, t)
	}
	hour := t.Hour()
	minute, second := 0, 0
	if f.hasMinute {
		minute = t.Minute()
	}
	if f.hasSecond {
		second = t.Second()
	}
	var period string
	switch {
	case hour == 0 && minute == 0 && second == 0 && f.dp.midnight:
		period = "midnight"
	case hour == 12 && minute == 0 && second == 0 && f.dp.noon:
		period = "noon"
	default:
		period = f.dp.forHour[hour]
	}
	name, ok := "", false
	if period != "am" && period != "pm" && period != "midnight" {
		name, ok = calData.Get(f.loc, "P.format."+dpWidth(n)+"."+period)
	}
	if !ok && (period == "midnight" || period == "noon") {
		period = f.dp.forHour[hour]
		name, ok = calData.Get(f.loc, "P.format."+dpWidth(n)+"."+period)
	}
	if period == "am" || period == "pm" || !ok {
		return f.ampm(n, t)
	}
	return name
}

// dayPeriodRules is ICU's DayPeriodRules for one locale.
type dayPeriodRules struct {
	forHour        [24]string
	midnight, noon bool
}

var (
	dpMu    sync.Mutex
	dpCache = map[string]*dayPeriodRules{}
)

// dayPeriodsFor finds the rule set by truncating the locale's base name
// (ICU's DayPeriodRules::getInstance).
func dayPeriodsFor(t locale.Tag) *dayPeriodRules {
	parts := []string{t.Language}
	if t.Script != "" {
		parts = append(parts, t.Script)
	}
	if t.Region != "" {
		parts = append(parts, t.Region)
	}
	for len(parts) > 0 {
		name := strings.Join(parts, "-")
		if v, ok := supp("dp." + name); ok {
			return parseDayPeriods(name, v)
		}
		parts = parts[:len(parts)-1]
	}
	return nil
}

func parseDayPeriods(name, v string) *dayPeriodRules {
	dpMu.Lock()
	defer dpMu.Unlock()
	if r := dpCache[name]; r != nil {
		return r
	}
	r := &dayPeriodRules{}
	hour := func(s string) int {
		var h int
		fmt.Sscanf(s, "%d", &h)
		return h
	}
	for _, rule := range strings.Split(v, ";") {
		fs := strings.Fields(rule)
		switch {
		case len(fs) == 3 && fs[1] == "at":
			switch fs[0] {
			case "midnight":
				r.midnight = true
			case "noon":
				r.noon = true
			}
		case len(fs) == 3:
			from, before := hour(fs[1])%24, hour(fs[2])%24
			for h, i := from, 0; i < 24; h, i = (h+1)%24, i+1 {
				if i > 0 && h == before {
					break
				}
				r.forHour[h] = fs[0]
			}
		}
	}
	if r.forHour[0] == "" {
		return nil
	}
	dpCache[name] = r
	return r
}

// icuNumber is icuhook.NewNumber with number's types: the digits ICU's
// NumberFormat gives for the locale, not number.New's, which falls back
// to en-US for a locale without ICU number data (lag) and so would drop
// its -u-nu- keyword (#107, review comment 2398).
func icuNumber(tag string, o number.Options) (*number.Formatter, error) {
	nf, err := icuhook.NewNumber(tag, o)
	if err != nil {
		return nil, err
	}
	return nf.(*number.Formatter), nil
}
