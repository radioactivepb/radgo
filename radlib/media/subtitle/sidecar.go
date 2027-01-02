package subtitle

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// Sidecar is a subtitle file that lies beside a video.
//
// Experimental: new in 1.3.
type Sidecar struct {
	// Path is the file's path in the file system it was found in. For
	// IDX it is that of the .idx file, whose .sub file lies beside it.
	Path   string
	Format Format
	// Language is what the file's name says, as a tag such as "en" or
	// "pt-BR"; "" if it says nothing.
	Language string
	// Forced and HearingImpaired are what the name says of the kind of
	// subtitles.
	Forced, HearingImpaired bool
	// Label is what else the name says, such as "Commentary".
	Label string

	sub string // the .sub file of an .idx
}

// PictureList is a set of picture subtitles that can be read in any order.
// Its methods may not be used by several goroutines at once.
//
// Experimental: new in 1.3.
type PictureList interface {
	// Len returns the number of Screens.
	Len() int
	// Start returns when the i-th Screen begins. The starts do not go
	// back as i goes up.
	Start(i int) time.Duration
	// Screen reads the i-th Screen. An End of 0 means that it stays until
	// the next.
	Screen(i int) (Screen, error)
}

// Loaded is one set of subtitles of a file beside a video: a script, or
// pictures.
//
// Experimental: new in 1.3.
type Loaded struct {
	Language                string
	Forced, HearingImpaired bool
	Label                   string
	Script                  *Script     // of files of text
	Pictures                PictureList // of .sup files and .idx pairs
}

// The extensions of the files that Find looks for, and of videos, which it
// needs to tell whose a file is.
var (
	sidecarExt = map[string]Format{".srt": SRT, ".vtt": WebVTT, ".ass": ASS, ".ssa": ASS, ".sup": SUP, ".idx": IDX, ".ttml": TTML, ".dfxp": TTML}
	videoExt   = []string{
		".mkv", ".mp4", ".m4v", ".mov", ".webm", ".avi", ".ts", ".m2ts", ".mts", ".mpg", ".mpeg", ".vob", ".flv", ".ogv", ".wmv",
	}
)

// maxSidecars bounds what Find returns.
const maxSidecars = 256

// Find returns the subtitle files that belong to a video, given by its path
// in fsys; os.DirFS makes one of a folder:
//
//	list, err := subtitle.Find(os.DirFS(dir), "Film.mkv")
//
// A file belongs to the video when its name is the video's, or begins with
// it: "Film.srt", "Film.en.srt", "Film.pt-BR.forced.ass". After a dot
// anything may follow; after a space, "_", "-" or a bracket only a language
// and words such as "forced". Files in a folder "Subs" or "Subtitles" beside
// the video count too, and all of them when the video is the only one in its
// folder, or when they are in a folder under it with the video's name.
//
// Those named as the video come first, then by language and path.
//
// Experimental: new in 1.3.
func Find(fsys fs.FS, video string) ([]Sidecar, error) {
	dir, base := path.Dir(video), path.Base(video)
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	// Other videos whose names begin with this one's, and whose files are
	// theirs.
	var longer []string
	videos := 0
	for _, e := range entries {
		n, ext := e.Name(), strings.ToLower(path.Ext(e.Name()))
		if e.IsDir() || !slices.Contains(videoExt, ext) {
			continue
		}
		videos++
		if s := n[:len(n)-len(ext)]; len(s) > len(stem) && hasPrefixFold(s, stem) {
			longer = append(longer, s)
		}
	}
	var out []Sidecar
	exact := map[string]bool{}
	// look takes what belongs to the video from a folder; all says that
	// every file of it does.
	look := func(dir string, entries []fs.DirEntry, all bool) {
		names := map[string]string{}
		for _, e := range entries {
			if !e.IsDir() {
				names[strings.ToLower(e.Name())] = e.Name()
			}
		}
		for _, e := range entries {
			n := e.Name()
			ext := strings.ToLower(path.Ext(n))
			format, ok := sidecarExt[ext]
			if !ok || e.IsDir() || len(out) >= maxSidecars {
				continue
			}
			name := n[:len(n)-len(ext)]
			s := Sidecar{Path: path.Join(dir, n), Format: format}
			if format == IDX {
				sub := names[strings.ToLower(name)+".sub"]
				if sub == "" {
					continue
				}
				s.sub = path.Join(dir, sub)
			}
			if slices.ContainsFunc(longer, func(l string) bool { return named(name, l, &Sidecar{}) }) {
				continue
			}
			if !named(name, stem, &s) {
				if !all {
					continue
				}
				describeName(name, &s)
			}
			exact[s.Path] = strings.EqualFold(name, stem)
			out = append(out, s)
		}
	}
	look(dir, entries, false)
	for _, e := range entries {
		if !e.IsDir() || !slices.ContainsFunc([]string{"subs", "subtitles", "sub"}, func(n string) bool { return strings.EqualFold(n, e.Name()) }) {
			continue
		}
		folder := path.Join(dir, e.Name())
		inner, err := fs.ReadDir(fsys, folder)
		if err != nil {
			continue
		}
		look(folder, inner, videos <= 1)
		for _, d := range inner {
			if d.IsDir() && strings.EqualFold(d.Name(), stem) {
				under := path.Join(folder, d.Name())
				if files, err := fs.ReadDir(fsys, under); err == nil {
					look(under, files, true)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Sidecar) int {
		if exact[a.Path] != exact[b.Path] {
			if exact[a.Path] {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Language, b.Language), cmp.Compare(a.Path, b.Path))
	})
	return out, nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// named reports whether the name of a file, without its extension, is that
// of the video with what Find allows after it, and notes what that says.
func named(name, stem string, s *Sidecar) bool {
	if !hasPrefixFold(name, stem) {
		return false
	}
	rest := name[len(stem):]
	switch {
	case rest == "":
		return true
	case rest[0] == '.':
		describeName(rest[1:], s)
		return true
	case strings.IndexByte(" _-([", rest[0]) >= 0:
		d := *s
		describeName(rest, &d)
		if d.Label != "" || d == *s {
			return false
		}
		*s = d
		return true
	}
	return false
}

// describeName reads the words of a file name.
func describeName(words string, s *Sidecar) {
	var label []string
	for _, part := range strings.FieldsFunc(words, func(r rune) bool { return strings.ContainsRune(". _()[],+", r) }) {
		// A tag such as "pt-BR" is one word.
		part = strings.Trim(part, "-")
		tokens := []string{part}
		if _, ok := language(part); !ok || part == "" {
			tokens = strings.FieldsFunc(part, func(r rune) bool { return r == '-' })
		}
		for _, w := range tokens {
			l, isLanguage := language(w)
			switch lower := strings.ToLower(w); {
			case lower == "forced":
				s.Forced = true
			case lower == "sdh" || lower == "cc" || lower == "hi" && s.Language != "":
				s.HearingImpaired = true
			case lower == "default" || lower == "full":
			case isLanguage && s.Language == "":
				s.Language = l
			default:
				label = append(label, w)
			}
		}
	}
	// Numbers only tell files apart.
	if s.Language != "" {
		label = slices.DeleteFunc(label, func(w string) bool { return strings.Trim(w, "0123456789") == "" })
	}
	s.Label = strings.Join(label, " ")
}

// The languages that names are read in: the two letter code, the three
// letter ones of ISO 639-2, and the English name.
var languages = []string{
	"ar ara arabic", "bg bul bulgarian", "bn ben bengali", "ca cat catalan", "cs ces cze czech",
	"da dan danish", "de deu ger german", "el ell gre greek", "en eng english", "es spa spanish",
	"et est estonian", "eu eus baq basque", "fa fas per persian", "fi fin finnish", "fr fra fre french",
	"gl glg galician", "he heb hebrew", "hi hin hindi", "hr hrv croatian", "hu hun hungarian",
	"id ind indonesian", "is isl ice icelandic", "it ita italian", "ja jpn japanese", "kn kan kannada",
	"ko kor korean", "lt lit lithuanian", "lv lav latvian", "mk mkd mac macedonian", "ml mal malayalam",
	"mr mar marathi", "ms msa may malay", "nb nob", "nl nld dut dutch", "no nor norwegian",
	"pl pol polish", "pt por portuguese", "ro ron rum romanian", "ru rus russian", "sk slk slo slovak",
	"sl slv slovenian", "sq sqi alb albanian", "sr srp serbian", "sv swe swedish", "ta tam tamil",
	"te tel telugu", "th tha thai", "tl tgl tagalog", "tr tur turkish", "uk ukr ukrainian",
	"ur urd urdu", "vi vie vietnamese", "zh zho chi chinese",
}

// language reads a word as a language: a code, a name, or a code with a
// region or a script, such as "pt-BR" or "zh-Hans".
func language(w string) (tag string, ok bool) {
	lang, more, _ := strings.Cut(w, "-")
	lower := strings.ToLower(lang)
	for _, l := range languages {
		f := strings.Fields(l)
		if !slices.Contains(f, lower) {
			continue
		}
		switch n := len(more); {
		case n == 0:
			return f[0], !strings.HasSuffix(w, "-")
		case (n == 2 || n == 3) && len(lang) <= 3:
			return f[0] + "-" + strings.ToUpper(more), true
		case n == 4 && len(lang) <= 3:
			return f[0] + "-" + strings.ToUpper(more[:1]) + strings.ToLower(more[1:]), true
		}
		return "", false
	}
	return "", false
}

// Load reads the file. A script file gives one set of subtitles; an .idx
// pair one for each of its languages. Pictures are read from the file as
// they are asked for, so it has to stay where it is. opt is for script
// files and may be nil.
//
// Experimental: new in 1.3.
func (s Sidecar) Load(fsys fs.FS, opt *ReadOptions) ([]Loaded, error) {
	l := Loaded{Language: s.Language, Forced: s.Forced, HearingImpaired: s.HearingImpaired, Label: s.Label}
	switch s.Format {
	case SUP:
		f, err := fsys.Open(s.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		// The list of what it holds takes thousands of small reads.
		later, now, err := onDemandOf(fsys, s.Path, f)
		if err != nil {
			return nil, err
		}
		list, err := openSUP(now)
		if err != nil {
			return nil, err
		}
		list.r = later
		l.Pictures = list
		return []Loaded{l}, nil
	case IDX:
		idx, err := fsys.Open(s.Path)
		if err != nil {
			return nil, err
		}
		defer idx.Close()
		sub, err := fsys.Open(s.sub)
		if err != nil {
			return nil, err
		}
		defer sub.Close()
		later, _, err := onDemandOf(fsys, s.sub, sub)
		if err != nil {
			return nil, err
		}
		v, err := OpenVobSub(idx, later)
		if err != nil {
			return nil, err
		}
		var out []Loaded
		for i, st := range v.Streams {
			one := l
			if tag, ok := language(st.Language); ok {
				one.Language = tag
			}
			one.Pictures = &vobList{v, i, byStart(st.Times)}
			out = append(out, one)
		}
		return out, nil
	}
	f, err := fsys.Open(s.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if l.Script, err = ParseOptions(f, opt); err != nil {
		return nil, err
	}
	return []Loaded{l}, nil
}

// onDemand reads a file of a file system that is opened for each read, so
// that nothing has to be closed.
type onDemand struct {
	fsys fs.FS
	name string
}

func (o *onDemand) ReadAt(p []byte, off int64) (int, error) {
	f, err := o.fsys.Open(o.name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	ra, ok := f.(io.ReaderAt)
	if !ok {
		return 0, fmt.Errorf("subtitle: %s can no longer be read at any place", o.name)
	}
	return ra.ReadAt(p, off)
}

// maxWhole bounds a file that has to be held in memory.
const maxWhole = 256 << 20

// onDemandOf returns a reader for a file that works once f, the open file, is
// closed, and one that is faster but needs f. A file that cannot be read at
// any place, such as one in a zip archive, is held in memory.
func onDemandOf(fsys fs.FS, name string, f fs.File) (later, now io.ReaderAt, err error) {
	if ra, ok := f.(io.ReaderAt); ok {
		return &onDemand{fsys, name}, ra, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxWhole+1))
	if err != nil {
		return nil, nil, fmt.Errorf("subtitle: %w", err)
	}
	if len(data) > maxWhole {
		return nil, nil, fmt.Errorf("%w: a file over %d bytes", ErrTooLarge, maxWhole)
	}
	r := bytes.NewReader(data)
	return r, r, nil
}

// byStart returns the starts in an order that does not go back, and which
// entry each is.
func byStart(times []time.Duration) []listed {
	out := make([]listed, len(times))
	for i, t := range times {
		out[i] = listed{t, i}
	}
	slices.SortStableFunc(out, func(a, b listed) int { return cmp.Compare(a.at, b.at) })
	return out
}

type listed struct {
	at time.Duration
	i  int
}

type vobList struct {
	v      *VobSub
	stream int
	order  []listed
}

func (l *vobList) Len() int                  { return len(l.order) }
func (l *vobList) Start(i int) time.Duration { return l.order[i].at }

func (l *vobList) Screen(i int) (Screen, error) {
	if i < 0 || i >= len(l.order) {
		return Screen{}, fmt.Errorf("subtitle: no Screen %d", i)
	}
	return l.v.Screen(l.stream, l.order[i].i)
}

// supSet is one display set of a .sup file.
type supSet struct {
	at       time.Duration
	off, end int64
	alone    bool // it needs none before it
}

// supList reads a .sup file in any order.
type supList struct {
	r    io.ReaderAt
	sets []supSet
	// What has been decoded: the sets from the last one that stands alone
	// up to next.
	g    pgs
	next int
}

// maxSetBytes bounds the bytes of one display set.
const maxSetBytes = 16 << 20

// openSUP notes where the display sets of a .sup file are.
func openSUP(r io.ReaderAt) (*supList, error) {
	l := &supList{r: r}
	var off int64
	var h [21]byte // a segment's header, and the start of a composition
	open := false
	for {
		n, err := r.ReadAt(h[:], off)
		if n < 13 {
			if err != nil && err != io.EOF {
				return nil, fmt.Errorf("subtitle: %w", err)
			}
			break // a file cut short gives the sets before
		}
		if h[0] != 'P' || h[1] != 'G' {
			if len(l.sets) == 0 {
				return nil, fmt.Errorf("%w: not a .sup file", ErrFormat)
			}
			break
		}
		size := int64(binary.BigEndian.Uint16(h[11:]))
		switch h[10] {
		case pgsComposition:
			if len(l.sets) >= maxEntries {
				return nil, fmt.Errorf("%w: over %d subtitles", ErrTooLarge, maxEntries)
			}
			at := time.Duration(binary.BigEndian.Uint32(h[2:])) * time.Second / 90000
			if k := len(l.sets); k > 0 {
				at = max(at, l.sets[k-1].at)
			}
			l.sets = append(l.sets, supSet{at: at, off: off, alone: size >= 8 && n == len(h) && h[20]&0xc0 != 0})
			open = true
		case pgsEnd:
			if open {
				l.sets[len(l.sets)-1].end = off + 13 + size
				open = false
			}
		}
		off += 13 + size
	}
	if open { // the last one has no end
		l.sets = l.sets[:len(l.sets)-1]
	}
	l.sets = slices.DeleteFunc(l.sets, func(s supSet) bool { return s.end == 0 })
	if len(l.sets) == 0 {
		return nil, fmt.Errorf("%w: no subtitles in the .sup file", ErrFormat)
	}
	return l, nil
}

func (l *supList) Len() int                  { return len(l.sets) }
func (l *supList) Start(i int) time.Duration { return l.sets[i].at }

func (l *supList) Screen(i int) (Screen, error) {
	if i < 0 || i >= len(l.sets) {
		return Screen{}, fmt.Errorf("subtitle: no Screen %d", i)
	}
	from := i
	for from > 0 && !l.sets[from].alone && from != l.next {
		from--
	}
	if from != l.next {
		l.g = pgs{}
	}
	out := Screen{Start: l.sets[i].at}
	for k := from; k <= i; k++ {
		l.next = -1
		screen, err := l.decode(l.sets[k])
		if err != nil {
			return Screen{}, err
		}
		l.next = k + 1
		if k == i && screen != nil {
			out = *screen
			out.Start = l.sets[i].at
		}
	}
	if i+1 < len(l.sets) {
		out.End = l.sets[i+1].at
	}
	return out, nil
}

// decode runs the segments of one set, and returns the Screen it makes, if it
// makes one.
func (l *supList) decode(s supSet) (*Screen, error) {
	n := s.end - s.off
	if n < 0 || n > maxSetBytes {
		return nil, fmt.Errorf("%w: a display set of %d bytes", ErrTooLarge, n)
	}
	data := make([]byte, n)
	if got, err := l.r.ReadAt(data, s.off); got < len(data) {
		return nil, fmt.Errorf("subtitle: %w", err)
	}
	// The decoder takes segments without the header of the file's.
	var segments []byte
	for len(data) >= 13 {
		size := int(binary.BigEndian.Uint16(data[11:]))
		if size > len(data)-13 {
			break
		}
		segments = append(segments, data[10:13+size]...)
		data = data[13+size:]
	}
	screens, err := l.g.decode(segments, s.at)
	if err != nil || len(screens) == 0 {
		return nil, err
	}
	return &screens[len(screens)-1], nil
}
