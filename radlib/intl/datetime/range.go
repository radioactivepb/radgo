package datetime

import (
	"sort"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

// This file ports ICU's DateIntervalFormat and DateIntervalInfo as V8
// uses them for Intl.DateTimeFormat formatRange and formatRangeToParts.

// RangePart is one piece of a formatted range. Source is "startRange",
// "endRange" or "shared".
type RangePart struct{ Type, Value, Source string }

// FormatRange formats the range from x to y in the Formatter's time zone.
func (f *Formatter) FormatRange(x, y time.Time) string {
	var b strings.Builder
	for _, p := range f.FormatRangeToParts(x, y) {
		b.WriteString(p.Value)
	}
	return b.String()
}

// FormatRangeToParts formats the range from x to y into typed parts.
// When x and y look the same at the Formatter's precision, the result is
// a single date with every part "shared".
func (f *Formatter) FormatRangeToParts(x, y time.Time) []RangePart {
	if ps := f.intervalFormat().format(x.In(f.zone.loc), y.In(f.zone.loc)); ps != nil {
		return ps
	}
	var out []RangePart
	for _, p := range f.FormatToParts(x) {
		out = append(out, RangePart{p.Type, p.Value, "shared"})
	}
	return out
}

// FormatRangeMillis is FormatRange for ECMAScript time values. It fails
// for NaN, infinities and values beyond ±8.64e15.
func (f *Formatter) FormatRangeMillis(x, y float64) (string, error) {
	tx, err := fromMillis(x)
	if err != nil {
		return "", err
	}
	ty, err := fromMillis(y)
	if err != nil {
		return "", err
	}
	return f.FormatRange(tx, ty), nil
}

// FormatRangeMillisToParts is FormatRangeMillis returning parts.
func (f *Formatter) FormatRangeMillisToParts(x, y float64) ([]RangePart, error) {
	tx, err := fromMillis(x)
	if err != nil {
		return nil, err
	}
	ty, err := fromMillis(y)
	if err != nil {
		return nil, err
	}
	return f.FormatRangeToParts(tx, ty), nil
}

// Interval pattern indexes (ICU's IntervalPatternIndex), in the order of
// calendar fields formatImpl compares.
const (
	ipiEra = iota
	ipiYear
	ipiMonth
	ipiDate
	ipiAmPm
	ipiHour
	ipiMinute
	ipiSecond
	ipiMilli
	ipiCount
)

// ipiLetter is fgCalendarFieldToPatternLetter for those fields.
var ipiLetter = [ipiCount]byte{'G', 'y', 'M', 'd', 'a', 'h', 'm', 's', 'S'}

// ipiLevel is SimpleDateFormat's fgCalendarFieldToLevel.
var ipiLevel = [ipiCount]int{0, 10, 20, 30, 40, 50, 60, 70, 80}

// charLevel is SimpleDateFormat::getLevelFromChar.
func charLevel(c byte) int {
	switch c {
	case 'G', 'O', 'V', 'X', 'Z', 'g', 'l', 'v', 'x', 'z':
		return 0
	case 'U', 'Y', 'r', 'u', 'y':
		return 10
	case 'D', 'L', 'M', 'Q', 'q', 'w':
		return 20
	case 'E', 'F', 'W', 'c', 'd', 'e':
		return 30
	case 'A', 'a':
		return 40
	case 'H', 'K', 'h', 'k':
		return 50
	case 'm':
		return 60
	case 's':
		return 70
	case 'S':
		return 80
	}
	return -1
}

// fieldUnitIgnored is SimpleDateFormat::isFieldUnitIgnored: whether
// every field of pattern is larger than the calendar field.
func fieldUnitIgnored(pattern string, field int) bool {
	level := ipiLevel[field]
	inQuote := false
	var prev byte
	count := 0
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if c != prev && count > 0 {
			if level <= charLevel(prev) {
				return false
			}
			count = 0
		}
		if c == '\'' {
			if i+1 < len(pattern) && pattern[i+1] == '\'' {
				i++
			} else {
				inQuote = !inQuote
			}
		} else if !inQuote && isLetter(c) {
			prev = c
			count++
		}
	}
	return !(count > 0 && level <= charLevel(prev))
}

// itvInfo is ICU's DateIntervalInfo for one data locale.
type itvInfo struct {
	fallback   string
	laterFirst bool                         // fallback has {1} before {0}
	pats       map[string]*[ipiCount]string // skeleton -> patterns
	order      []string                     // skeletons in ICU hash iteration order
}

var (
	itvMu    sync.Mutex
	itvCache = map[string]*itvInfo{}
)

// ICU's Hashtable starts with 251 buckets and only grows past 125
// entries, which no locale's interval data reaches.
const itvBuckets = 251

// ustrHash is ICU's ustr_hashUCharsN over an ASCII skeleton.
func ustrHash(s string) int32 {
	var h uint32
	inc := (len(s)-32)/32 + 1
	for i := 0; i < len(s); i += inc {
		h = h*37 + uint32(s[i])
	}
	if h == 0 {
		h = 1
	}
	return int32(h)
}

func loadItvInfo(loc string) *itvInfo {
	itvMu.Lock()
	defer itvMu.Unlock()
	if in := itvCache[loc]; in != nil {
		return in
	}
	in := &itvInfo{fallback: "{0} – {1}", pats: map[string]*[ipiCount]string{}}
	if fb, ok := calData.Get(loc, "if.intervalFormatFallback"); ok {
		i0, i1 := strings.Index(fb, "{0}"), strings.Index(fb, "{1}")
		if i0 >= 0 && i1 >= 0 {
			in.fallback = fb
			in.laterFirst = i0 > i1
		}
	}
	// The resource sink sees the nearest bundle first, each table in key
	// order, and keeps the first pattern per skeleton and field.
	var buckets [itvBuckets]string
	for l := loc; l != ""; l = locale.Parent(l) {
		own := calData.Local(l, "if.")
		keys := make([]string, 0, len(own))
		for k := range own {
			if k != "intervalFormatFallback" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := own[k]
			if v == cldrdata.None {
				continue
			}
			dot := strings.LastIndexByte(k, '.')
			if dot < 0 {
				continue
			}
			skel, letter := k[:dot], k[dot+1:]
			idx := -1
			switch letter {
			case "G":
				idx = ipiEra
			case "y":
				idx = ipiYear
			case "M":
				idx = ipiMonth
			case "d":
				idx = ipiDate
			case "a", "B":
				idx = ipiAmPm
			case "h", "H":
				idx = ipiHour
			case "m":
				idx = ipiMinute
			}
			if idx < 0 {
				continue
			}
			p := in.pats[skel]
			if p == nil {
				p = new([ipiCount]string)
				in.pats[skel] = p
				h := ustrHash(skel) & 0x7fffffff
				i := int((h ^ 0x4000000) % itvBuckets)
				jump := int(h%(itvBuckets-1)) + 1
				for buckets[i] != "" {
					i = (i + jump) % itvBuckets
				}
				buckets[i] = skel
			}
			if p[idx] == "" {
				p[idx] = v
			}
		}
	}
	for _, s := range buckets {
		if s != "" {
			in.order = append(in.order, s)
		}
	}
	itvCache[loc] = in
	return in
}

func (in *itvInfo) get(skel string, field int) string {
	if p := in.pats[skel]; p != nil {
		return p[field]
	}
	return ""
}

// skelWidths is DateIntervalInfo::parseSkeleton.
func skelWidths(s string) (w [58]int) {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'z' {
			w[c-'A']++
		}
	}
	return
}

// best is DateIntervalInfo::getBestSkeleton. diff is 0 (same), 1 (only
// widths differ), 2 (only z/K/k/a/b substitutions) or -1.
func (in *itvInfo) best(skeleton string) (string, int, bool) {
	input := skeleton
	replaced := false
	if strings.ContainsAny(skeleton, "zkKab") {
		input = strings.NewReplacer("z", "v", "k", "H", "K", "h", "a", "", "b", "").Replace(skeleton)
		replaced = true
	}
	iw := skelWidths(input)
	bestDist := int(^uint(0) >> 1)
	bestSkel, found := "", false
	diff := 0
	for _, s := range in.order {
		w := skelWidths(s)
		dist, fd := 0, 1
		for i := range w {
			a, b := iw[i], w[i]
			switch {
			case a == b:
			case a == 0 || b == 0:
				fd = -1
				dist += 0x1000
			case i == 'M'-'A' && (a <= 2) != (b <= 2):
				dist += 0x100
			case a > b:
				dist += a - b
			default:
				dist += b - a
			}
		}
		if dist < bestDist {
			bestSkel, found, bestDist, diff = s, true, dist, fd
		}
		if dist == 0 {
			diff = 0
			break
		}
	}
	if replaced && diff != -1 {
		diff = 2
	}
	return bestSkel, diff, found
}

type patternInfo struct {
	first, second string
	laterFirst    bool
}

// interval is ICU's DateIntervalFormat for one Formatter.
type interval struct {
	f        *Formatter
	gen      *generator
	info     *itvInfo
	skeleton string // fSkeleton
	full     string // fDateFormat's own pattern
	pats     [ipiCount]patternInfo
	datePat  *string
	timePat  *string
	dtFormat *string

	mu       sync.Mutex
	compiled map[string]*Formatter
}

type ivOnce struct {
	once sync.Once
	iv   *interval
}

func (f *Formatter) intervalFormat() *interval {
	f.iv.once.Do(func() {
		iv := &interval{
			f:        f,
			gen:      newGenerator(f.loc, f.ivHour, f.dec, false),
			info:     loadItvInfo(f.loc),
			skeleton: newSkeleton(f.pattern).skeletonString(),
			compiled: map[string]*Formatter{},
		}
		iv.full = iv.bestPattern(iv.skeleton)
		iv.initialize()
		f.iv.iv = iv
	})
	return f.iv.iv
}

// bestPattern is DateFormat::getBestPattern (no match options).
func (iv *interval) bestPattern(skel string) string { return iv.gen.bestPatternOpt(skel, 0) }

// initialize is DateIntervalFormat::initializePattern.
func (iv *interval) initialize() {
	for i := range iv.pats {
		iv.pats[i].laterFirst = iv.info.laterFirst
	}
	conv := iv.normalizeHour(iv.skeleton)
	date, normDate, tim, normTime := dateTimeSkeleton(conv)
	if tim != "" && date != "" {
		if v, ok := calData.Get(iv.f.loc, "dtf.medium"); ok && len([]rune(v)) >= 3 {
			iv.dtFormat = &v
		}
	}
	if !iv.setSeparate(normDate, normTime) {
		if tim != "" && date == "" {
			iv.timeOnlyFallbacks(tim)
		}
		return
	}
	switch {
	case tim == "":
	case date == "":
		iv.timeOnlyFallbacks(tim)
	default:
		skel := iv.skeleton
		for _, c := range []struct {
			field  int
			letter string
		}{{ipiDate, "d"}, {ipiMonth, "M"}, {ipiYear, "y"}, {ipiEra, "G"}} {
			if !strings.Contains(date, c.letter) {
				skel = c.letter + skel
				p := iv.bestPattern(skel)
				iv.setPatternInfo(c.field, nil, &p, iv.info.laterFirst)
			}
		}
		if iv.dtFormat == nil {
			return
		}
		datePattern := iv.bestPattern(date)
		for _, field := range []int{ipiAmPm, ipiHour, ipiMinute} {
			pi := &iv.pats[field]
			if pi.first != "" {
				combined := simpleFormat(*iv.dtFormat, pi.first+pi.second, datePattern)
				iv.setIntervalPattern(field, combined, pi.laterFirst)
			}
		}
	}
}

func (iv *interval) timeOnlyFallbacks(tim string) {
	p := iv.bestPattern("yMd" + tim)
	for _, field := range []int{ipiDate, ipiMonth, ipiYear} {
		iv.setPatternInfo(field, nil, &p, iv.info.laterFirst)
	}
	p = iv.bestPattern("GyMd" + tim)
	iv.setPatternInfo(ipiEra, nil, &p, iv.info.laterFirst)
}

// normalizeHour is DateIntervalFormat::normalizeHourMetacharacters.
func (iv *interval) normalizeHour(skel string) string {
	var hourCh, dpCh byte
	hourStart, hourLen, dpStart, dpLen := 0, 0, 0, 0
	for i := 0; i < len(skel); i++ {
		switch c := skel[i]; c {
		case 'j', 'J', 'C', 'h', 'H', 'k', 'K':
			if hourCh == 0 {
				hourCh, hourStart = c, i
			}
			hourLen++
		case 'a', 'b', 'B':
			if dpCh == 0 {
				dpCh, dpStart = c, i
			}
			dpLen++
		default:
			if hourCh != 0 && dpCh != 0 {
				i = len(skel)
			}
		}
	}
	if hourCh == 0 {
		return skel
	}
	hc := byte('H')
	conv := iv.bestPattern(string(hourCh))
	for {
		q := strings.IndexByte(conv, '\'')
		if q < 0 {
			break
		}
		q2 := strings.IndexByte(conv[q+1:], '\'')
		if q2 < 0 {
			q2 = q
		} else {
			q2 += q + 1
		}
		conv = conv[:q] + conv[q2+1:]
	}
	switch {
	case strings.Contains(conv, "h"):
		hc = 'h'
	case strings.Contains(conv, "K"):
		hc = 'K'
	case strings.Contains(conv, "k"):
		hc = 'k'
	}
	switch {
	case strings.Contains(conv, "b"):
		dpCh = 'b'
	case strings.Contains(conv, "B"):
		dpCh = 'B'
	case dpCh == 0:
		dpCh = 'a'
	}
	repl := string(hc)
	if hc != 'H' && hc != 'k' {
		n := 1
		if dpLen >= 5 || hourLen >= 5 {
			n = 5
		} else if dpLen >= 3 || hourLen >= 3 {
			n = 3
		}
		repl += strings.Repeat(string(dpCh), n)
	}
	r := skel[:hourStart] + repl + skel[hourStart+hourLen:]
	if dpStart > hourStart {
		dpStart += len(repl) - hourLen
	}
	// UnicodeString::remove pins the range to the string.
	dpStart = max(0, min(dpStart, len(r)))
	return r[:dpStart] + r[min(len(r), dpStart+dpLen):]
}

// dateTimeSkeleton is DateIntervalFormat::getDateTimeSkeleton.
func dateTimeSkeleton(skel string) (date, normDate, tim, normTime string) {
	var d, nd, t, nt strings.Builder
	var E, dd, M, y, m, v, z int
	var hourCh byte
	for i := 0; i < len(skel); i++ {
		c := skel[i]
		switch c {
		case 'E':
			d.WriteByte(c)
			E++
		case 'd':
			d.WriteByte(c)
			dd++
		case 'M':
			d.WriteByte(c)
			M++
		case 'y':
			d.WriteByte(c)
			y++
		case 'G', 'Y', 'u', 'Q', 'q', 'L', 'l', 'W', 'w', 'D', 'F', 'g', 'e', 'c', 'U', 'r':
			nd.WriteByte(c)
			d.WriteByte(c)
		case 'h', 'H', 'k', 'K':
			t.WriteByte(c)
			if hourCh == 0 {
				hourCh = c
			}
		case 'm':
			t.WriteByte(c)
			m++
		case 'z':
			z++
			t.WriteByte(c)
		case 'v':
			v++
			t.WriteByte(c)
		case 'a', 'V', 'Z', 'j', 's', 'S', 'A', 'b', 'B':
			t.WriteByte(c)
			nt.WriteByte(c)
		}
	}
	nd.WriteString(strings.Repeat("y", y))
	if M > 0 {
		if M < 3 {
			nd.WriteByte('M')
		} else {
			nd.WriteString(strings.Repeat("M", min(M, 5)))
		}
	}
	if E > 0 {
		if E <= 3 {
			nd.WriteByte('E')
		} else {
			nd.WriteString(strings.Repeat("E", min(E, 5)))
		}
	}
	if dd > 0 {
		nd.WriteByte('d')
	}
	if hourCh != 0 {
		nt.WriteByte(hourCh)
	}
	if m > 0 {
		nt.WriteByte('m')
	}
	if z > 0 {
		nt.WriteByte('z')
	}
	if v > 0 {
		nt.WriteByte('v')
	}
	return d.String(), nd.String(), t.String(), nt.String()
}

// setSeparate is DateIntervalFormat::setSeparateDateTimePtn.
func (iv *interval) setSeparate(dateSkel, timeSkel string) bool {
	skeleton := &timeSkel
	if timeSkel == "" {
		skeleton = &dateSkel
	}
	b, diff, ok := iv.info.best(*skeleton)
	if !ok {
		return false
	}
	best := &b
	if dateSkel != "" {
		p := iv.bestPattern(dateSkel)
		iv.datePat = &p
	}
	if timeSkel != "" {
		p := iv.bestPattern(timeSkel)
		iv.timePat = &p
	}
	if diff == -1 {
		return false
	}
	if timeSkel == "" {
		var ext, extBest string
		iv.setIntervalPatternFrom(ipiDate, skeleton, best, diff, &ext, &extBest)
		if iv.setIntervalPatternFrom(ipiMonth, skeleton, best, diff, &ext, &extBest) {
			best = &extBest
			skeleton = &ext
		}
		iv.setIntervalPatternFrom(ipiYear, skeleton, best, diff, &ext, &extBest)
		iv.setIntervalPatternFrom(ipiEra, skeleton, best, diff, &ext, &extBest)
	} else {
		iv.setIntervalPatternFrom(ipiMinute, skeleton, best, diff, nil, nil)
		iv.setIntervalPatternFrom(ipiHour, skeleton, best, diff, nil, nil)
		iv.setIntervalPatternFrom(ipiAmPm, skeleton, best, diff, nil, nil)
	}
	return true
}

func (iv *interval) setPatternInfo(field int, first, second *string, laterFirst bool) {
	p := &iv.pats[field]
	if first != nil {
		p.first = *first
	}
	if second != nil {
		p.second = *second
	}
	p.laterFirst = laterFirst
}

// setIntervalPattern splits an interval pattern (with an optional
// latestFirst:/earliestFirst: prefix) into its two parts.
func (iv *interval) setIntervalPattern(field int, pattern string, laterFirst bool) {
	if s, ok := strings.CutPrefix(pattern, "latestFirst:"); ok {
		pattern, laterFirst = s, true
	} else if s, ok := strings.CutPrefix(pattern, "earliestFirst:"); ok {
		pattern, laterFirst = s, false
	}
	split := splitInterval(pattern)
	first, second := pattern[:split], pattern[split:]
	iv.setPatternInfo(field, &first, &second, laterFirst)
}

// setIntervalPatternFrom is the skeleton-driven setIntervalPattern. The
// pointer arguments alias as ICU's do: after an extension, skeleton and
// best may point at ext and extBest, which later calls rewrite.
func (iv *interval) setIntervalPatternFrom(field int, skeleton, best *string, diff int, ext, extBest *string) bool {
	pattern := iv.info.get(*best, field)
	if pattern == "" {
		if fieldUnitIgnored(*best, field) {
			return false
		}
		if field == ipiAmPm {
			pattern = iv.info.get(*best, ipiHour)
			if pattern != "" {
				adj := adjustFieldWidth(*skeleton, *best, pattern, diff, strings.Contains(iv.skeleton, "J"))
				iv.setIntervalPattern(field, adj, iv.info.laterFirst)
			}
			return false
		}
		letter := string(ipiLetter[field])
		if ext != nil {
			s, b := *skeleton, *best
			*ext = letter + s
			*extBest = letter + b
			pattern = iv.info.get(*extBest, field)
			if pattern == "" && diff == 0 {
				tmp, d, ok := iv.info.best(*extBest)
				diff = d
				if ok && d != -1 {
					pattern = iv.info.get(tmp, field)
					best = &tmp
				}
			}
		}
	}
	if pattern != "" {
		suppress := strings.Contains(iv.skeleton, "J")
		if diff != 0 || suppress {
			pattern = adjustFieldWidth(*skeleton, *best, pattern, diff, suppress)
		}
		iv.setIntervalPattern(field, pattern, iv.info.laterFirst)
		if ext != nil && *ext != "" {
			return true
		}
	}
	return false
}

// splitInterval is splitPatternInto2Part: the index of the first field
// whose letter already appeared.
func splitInterval(p string) int {
	var seen [256]bool
	inQuote := false
	var prev byte
	count := 0
	found := false
	i := 0
	for ; i < len(p); i++ {
		c := p[i]
		if c != prev && count > 0 {
			if seen[prev] {
				found = true
				break
			}
			seen[prev] = true
			count = 0
		}
		if c == '\'' {
			if i+1 < len(p) && p[i+1] == '\'' {
				i++
			} else {
				inQuote = !inQuote
			}
		} else if !inQuote && isLetter(c) {
			prev = c
			count++
		}
	}
	if count > 0 && !found && !seen[prev] {
		count = 0
	}
	return i - count
}

// replaceUnquoted is findReplaceInPattern: replace outside quotes.
func replaceUnquoted(s, old, new string) string {
	q := strings.IndexByte(s, '\'')
	if q < 0 {
		return strings.ReplaceAll(s, old, new)
	}
	var b strings.Builder
	src := s
	for q >= 0 {
		q2 := strings.IndexByte(src[q+1:], '\'')
		if q2 < 0 {
			q2 = len(src) - 1
		} else {
			q2 += q + 1
		}
		b.WriteString(strings.ReplaceAll(src[:q], old, new))
		b.WriteString(src[q : q2+1])
		src = src[q2+1:]
		q = strings.IndexByte(src, '\'')
	}
	b.WriteString(strings.ReplaceAll(src, old, new))
	return b.String()
}

// adjustFieldWidth is DateIntervalFormat::adjustFieldWidth.
func adjustFieldWidth(input, best, pattern string, diff int, suppressDayPeriod bool) string {
	iw := skelWidths(input)
	bw := skelWidths(best)
	p := pattern
	if suppressDayPeriod {
		for _, s := range []string{"\u00a0a", "\u202fa", "a\u00a0", "a\u202f", "a"} {
			p = replaceUnquoted(p, s, "")
		}
		p = replaceUnquoted(p, "  ", " ")
		p = strings.TrimSpace(p)
	}
	if diff == 2 {
		if strings.Contains(input, "z") {
			p = replaceUnquoted(p, "v", "z")
		}
		if strings.Contains(input, "K") {
			p = replaceUnquoted(p, "h", "K")
		}
		if strings.Contains(input, "k") {
			p = replaceUnquoted(p, "H", "k")
		}
		if strings.Contains(input, "b") {
			p = replaceUnquoted(p, "a", "b")
		}
	}
	if strings.Contains(p, "a") && bw['a'-'A'] == 0 {
		bw['a'-'A'] = 1
	}
	if strings.Contains(p, "b") && bw['b'-'A'] == 0 {
		bw['b'-'A'] = 1
	}
	widen := func(c byte, count int) int {
		k := c
		if k == 'L' {
			k = 'M'
		}
		n, in := bw[k-'A'], iw[k-'A']
		if n == count && in > n {
			return in - n
		}
		return 0
	}
	var b strings.Builder
	inQuote := false
	var prev byte
	count := 0
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c != prev && count > 0 {
			b.WriteString(strings.Repeat(string(prev), widen(prev, count)))
			count = 0
		}
		if c == '\'' {
			if i+1 < len(p) && p[i+1] == '\'' {
				b.WriteString("''")
				i++
				continue
			}
			inQuote = !inQuote
		} else if !inQuote && isLetter(c) {
			prev = c
			count++
		}
		b.WriteByte(c)
	}
	if count > 0 {
		b.WriteString(strings.Repeat(string(prev), widen(prev, count)))
	}
	return b.String()
}

// segment is one piece of range output: literal text, or a date
// formatted with a pattern.
type segment struct {
	text    string
	pattern string
	t       time.Time
	isDate  bool
}

// format is DateIntervalFormat::formatImpl followed by V8's part
// building. It returns nil where V8 falls back to the single date.
func (iv *interval) format(x, y time.Time) []RangePart {
	field := diffField(x, y)
	if field < 0 {
		return nil
	}
	sameDay := field >= ipiAmPm
	ip := iv.pats[field]
	var segs []segment
	firstIndex := 0
	switch {
	case ip.first == "" && ip.second == "":
		if fieldUnitIgnored(iv.full, field) {
			return nil
		}
		segs, firstIndex = iv.fallback(iv.full, x, y, sameDay)
	case ip.first == "":
		segs, firstIndex = iv.fallback(ip.second, x, y, sameDay)
	default:
		a, b := x, y
		if ip.laterFirst {
			a, b, firstIndex = y, x, 1
		}
		segs = append(segs, segment{pattern: ip.first, t: a, isDate: true})
		if ip.second != "" {
			segs = append(segs, segment{pattern: ip.second, t: b, isDate: true})
		}
	}
	return iv.parts(segs, firstIndex)
}

// diffField finds the largest calendar field that differs, or -1.
func diffField(x, y time.Time) int {
	era := func(t time.Time) int {
		if t.Year() <= 0 {
			return 0
		}
		return 1
	}
	eraYear := func(t time.Time) int {
		if t.Year() <= 0 {
			return 1 - t.Year()
		}
		return t.Year()
	}
	switch {
	case era(x) != era(y):
		return ipiEra
	case eraYear(x) != eraYear(y):
		return ipiYear
	case x.Month() != y.Month():
		return ipiMonth
	case x.Day() != y.Day():
		return ipiDate
	case (x.Hour() >= 12) != (y.Hour() >= 12):
		return ipiAmPm
	case x.Hour()%12 != y.Hour()%12:
		return ipiHour
	case x.Minute() != y.Minute():
		return ipiMinute
	case x.Second() != y.Second():
		return ipiSecond
	case x.Nanosecond()/1e6 != y.Nanosecond()/1e6:
		return ipiMilli
	}
	return -1
}

// splitPlaceholders splits a two-argument SimpleFormatter pattern into
// the text before, between and after {0} and {1}, and whether {0}
// comes first.
func splitPlaceholders(p string) (pre, mid, post string, zeroFirst bool) {
	i0, i1 := strings.Index(p, "{0}"), strings.Index(p, "{1}")
	if i0 < 0 || i1 < 0 {
		return "", " – ", "", true
	}
	if i0 < i1 {
		return simpleFormat(p[:i0]), simpleFormat(p[i0+3 : i1]), simpleFormat(p[i1+3:]), true
	}
	return simpleFormat(p[:i1]), simpleFormat(p[i1+3 : i0]), simpleFormat(p[i0+3:]), false
}

// fallbackRange is fallbackFormatRange: both dates in one pattern,
// joined by the locale's fallback interval pattern.
func (iv *interval) fallbackRange(pattern string, x, y time.Time) ([]segment, int) {
	pre, mid, post, zeroFirst := splitPlaceholders(iv.info.fallback)
	a, b, first := x, y, 0
	if !zeroFirst {
		a, b, first = y, x, 1
	}
	return []segment{
		{text: pre},
		{pattern: pattern, t: a, isDate: true},
		{text: mid},
		{pattern: pattern, t: b, isDate: true},
		{text: post},
	}, first
}

// fallback is DateIntervalFormat::fallbackFormat.
func (iv *interval) fallback(pattern string, x, y time.Time, sameDay bool) ([]segment, int) {
	if !(sameDay && iv.datePat != nil && iv.timePat != nil && iv.dtFormat != nil) {
		return iv.fallbackRange(pattern, x, y)
	}
	pre, mid, post, timeFirst := splitPlaceholders(*iv.dtFormat)
	timeSegs, first := iv.fallbackRange(*iv.timePat, x, y)
	dateSeg := segment{pattern: *iv.datePat, t: x, isDate: true}
	segs := []segment{{text: pre}}
	if timeFirst {
		segs = append(segs, timeSegs...)
		segs = append(segs, segment{text: mid}, dateSeg)
	} else {
		segs = append(segs, dateSeg, segment{text: mid})
		segs = append(segs, timeSegs...)
	}
	return append(segs, segment{text: post}), first
}

func (iv *interval) compile(p string) *Formatter {
	iv.mu.Lock()
	defer iv.mu.Unlock()
	if c := iv.compiled[p]; c != nil {
		return c
	}
	c := *iv.f
	c.items, c.hasMinute, c.hasSecond = nil, false, false
	c.setPattern(p)
	iv.compiled[p] = &c
	return &c
}

type posField struct {
	ch         byte
	typ        string
	start, end int
}

// parts formats the segments, finds the two date spans as ICU's
// addOverlapSpans does (from fields that occur twice) and builds V8's
// parts. It returns nil when no field repeats.
func (iv *interval) parts(segs []segment, firstIndex int) []RangePart {
	var out strings.Builder
	var fields []posField
	for _, s := range segs {
		if !s.isDate {
			out.WriteString(s.text)
			continue
		}
		for _, p := range iv.compile(s.pattern).fieldParts(s.t) {
			start := out.Len()
			out.WriteString(p.Value)
			if p.ch != 0 {
				fields = append(fields, posField{p.ch, p.Type, start, out.Len()})
			}
		}
	}
	const maxInt = int(^uint(0) >> 1)
	s1a, s1b, s2a, s2b := maxInt, 0, maxInt, 0
	for i := range fields {
		for j := i + 1; j < len(fields); j++ {
			if fields[i].ch != fields[j].ch {
				continue
			}
			s1a = min(s1a, fields[i].start)
			s1b = max(s1b, fields[i].end)
			s2a = min(s2a, fields[j].start)
			s2b = max(s2b, fields[j].end)
			break
		}
	}
	if s1a == maxInt {
		return nil
	}
	var spanStart, spanEnd [2]int
	spanStart[firstIndex], spanEnd[firstIndex] = s1a, s1b
	spanStart[1-firstIndex], spanEnd[1-firstIndex] = s2a, s2b
	source := func(a, b int) string {
		for k, name := range []string{"startRange", "endRange"} {
			if spanStart[k] <= a && a <= spanEnd[k] && spanStart[k] <= b && b <= spanEnd[k] {
				return name
			}
		}
		return "shared"
	}
	str := out.String()
	var parts []RangePart
	prev := 0
	for _, f := range fields {
		if f.start > prev {
			parts = append(parts, RangePart{"literal", str[prev:f.start], source(prev, f.start)})
		}
		parts = append(parts, RangePart{f.typ, str[f.start:f.end], source(f.start, f.end)})
		prev = f.end
	}
	if prev < len(str) {
		parts = append(parts, RangePart{"literal", str[prev:], source(prev, len(str))})
	}
	return parts
}
