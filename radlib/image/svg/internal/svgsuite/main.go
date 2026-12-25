// Command svgsuite compares package svg with Chrome and librsvg on a folder of
// SVG files, such as the W3C's tests:
//
//	git clone --depth 1 --filter=blob:none --sparse https://github.com/web-platform-tests/wpt
//	git -C wpt sparse-checkout set svg css/filter-effects css/css-masking resources fonts images
//	go run ./radlib/image/svg/internal/svgsuite -root wpt -only svg/ -out /tmp/svgsuite
//
// Each file is drawn on white in a window of 800 by 600 px, at two pixels per
// px, as a browser shows it. Files with scripts or animations are left out. The other programs'
// pictures stay in the output folder and are used again. Chrome runs through
// Playwright (node must find it), librsvg through rsvg-convert; a program
// that isn't there is left out.
//
// result.txt has a line per file: the pixels that differ from Chrome, from
// librsvg, and between those two, and for a reference test (link rel=match)
// how far ours and Chrome's pictures of it are from their pictures of the
// reference. "-" means that there is no picture. With -sheets, sheets/ gets
// the pictures of each file that differs from Chrome side by side: ours,
// Chrome's, librsvg's and, in black, where the first two differ.
package main

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/image/svg"
)

//go:embed chrome.js
var chromeJS []byte

var (
	root   = flag.String("root", "", "folder that the files' absolute URLs are relative to")
	only   = flag.String("only", "", "only files whose path below root starts with this; several with commas")
	out    = flag.String("out", "", "folder for pictures and result.txt")
	width  = flag.Int("w", 800, "width of the window")
	height = flag.Int("h", 600, "height of the window")
	scale  = flag.Int("scale", 2, "pixels per px; below 2 Chrome puts letters at whole pixels")
	fonts  = flag.String("fonts", "", "folder with the only fonts to use, with resvg's generic families; empty for the system's")
	tol    = flag.Int("tolerance", 40, "how far a channel may be off")
	sheets = flag.Bool("sheets", false, "write the pictures side by side")
)

// base is where chrome.js serves root. Ours reads the files.
const base = "http://svgsuite.test/"

func main() {
	flag.Parse()
	if *root == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "svgsuite:", err)
		os.Exit(1)
	}
}

type file struct {
	name string // below root, with slashes
	ref  string // the reference that it must look like, or ""
}

var (
	// What moves or runs has no one right picture.
	moving = regexp.MustCompile(`<([\w]+:)?(script|animate\w*|set|discard)[\s>]|\son(load|click|begin)=`)
	link   = regexp.MustCompile(`(?s)<[^<>]*\srel=["']match["'][^<>]*>`)
	href   = regexp.MustCompile(`\shref=["']([^"']+)["']`)
)

func collect() ([]file, error) {
	var files []file
	seen := map[string]bool{}
	add := func(f file) {
		if !seen[f.name] {
			seen[f.name] = true
			files = append(files, f)
		}
	}
	err := filepath.WalkDir(*root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".svg" {
			return err
		}
		name, _ := filepath.Rel(*root, p)
		name = filepath.ToSlash(name)
		if !slices.ContainsFunc(strings.Split(*only, ","), func(s string) bool { return strings.HasPrefix(name, s) }) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || moving.Match(b) {
			return err
		}
		f := file{name: name}
		if m := href.FindSubmatch(link.Find(b)); m != nil {
			ref := path.Join(path.Dir(name), string(m[1]))
			if strings.HasPrefix(string(m[1]), "/") {
				ref = strings.TrimPrefix(string(m[1]), "/")
			}
			if _, err := os.Stat(filepath.Join(*root, ref)); err == nil {
				f.ref = ref
			}
		}
		add(f)
		return nil
	})
	for _, f := range slices.Clone(files) {
		if f.ref != "" {
			add(file{name: f.ref})
		}
	}
	return files, err
}

func picture(who, name string) string {
	return filepath.Join(*out, who, strings.ReplaceAll(name, "/", "~")+".png")
}

func run() error {
	files, err := collect()
	if err != nil {
		return err
	}
	for _, d := range []string{"ours", "chrome", "rsvg", "sheets"} {
		if err := os.MkdirAll(filepath.Join(*out, d), 0o755); err != nil {
			return err
		}
	}
	src, err := setFonts()
	if err != nil {
		return err
	}
	each(files, func(f file) {
		if strings.HasSuffix(f.name, ".svg") {
			begin := time.Now()
			if err := ours(f.name, src); err != nil {
				fmt.Printf("%s: %v\n", f.name, err)
				os.Remove(picture("ours", f.name))
			} else if d := time.Since(begin); d > 3*time.Second {
				fmt.Printf("%s: took %v\n", f.name, d)
			}
		}
	})
	if err := chrome(files); err != nil {
		fmt.Println("without Chrome:", err)
	}
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		fmt.Println("without librsvg:", err)
	} else {
		each(files, rsvg)
	}
	return compare(files)
}

// setFonts has everyone use the same families for the generic ones: those of
// resvg's tests in its folder of fonts, or the Liberation fonts, which stand
// in for Chrome's standard fonts on Linux.
func setFonts() (svg.FontSource, error) {
	generic := map[string][]string{
		"serif": {"Liberation Serif"}, "sans-serif": {"Liberation Sans"}, "monospace": {"Liberation Mono"},
	}
	dirs := sysfont.Dirs()
	if *fonts != "" {
		generic = map[string][]string{
			"serif": {"Noto Serif"}, "sans-serif": {"Noto Sans"}, "cursive": {"Yellowtail"},
			"fantasy": {"Sedgwick Ave Display"}, "monospace": {"Noto Mono"},
		}
		dir, err := filepath.Abs(*fonts)
		if err != nil {
			return nil, err
		}
		dirs = []string{dir}
	}
	// The W3C's tests write with Ahem, whose letters are squares.
	if ahem, err := os.ReadFile(filepath.Join(*root, "fonts", "Ahem.ttf")); err == nil {
		dir, err := filepath.Abs(filepath.Join(*out, "fonts"))
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "Ahem.ttf"), ahem, 0o644); err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	list := sysfont.Scan(dirs...)
	slices.SortStableFunc(list, func(a, b sysfont.Font) int { return strings.Compare(a.Path, b.Path) })
	text := "<fontconfig>"
	for _, d := range dirs {
		text += "<dir>" + d + "</dir>"
	}
	alias := func(from, to string) {
		text += "<match><test name=\"family\"><string>" + from + "</string></test>" +
			"<edit name=\"family\" mode=\"assign\" binding=\"strong\"><string>" + to + "</string></edit></match>\n"
	}
	for g, f := range generic {
		alias(g, f[0])
	}
	alias("Times New Roman", generic["serif"][0])
	alias("Arial", generic["sans-serif"][0])
	conf, err := filepath.Abs(filepath.Join(*out, "fonts.conf"))
	if err != nil {
		return nil, err
	}
	text += "<cachedir>" + filepath.Dir(conf) + "/fontcache</cachedir></fontconfig>\n"
	if err := os.WriteFile(conf, []byte(text), 0o644); err != nil {
		return nil, err
	}
	return svg.NewFontSet(list, &svg.FontSetOptions{Generic: generic}), os.Setenv("FONTCONFIG_FILE", conf)
}

func each(files []file, do func(file)) {
	ch := make(chan file)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range ch {
				do(f)
			}
		}()
	}
	for _, f := range files {
		ch <- f
	}
	close(ch)
	wg.Wait()
}

// size returns the size of the document in the window: that of its attributes,
// where a percentage and nothing mean the window. whole is set for those.
func size(e *svg.Element) (w, h string, whole bool) {
	one := func(name string, window int) string {
		s, _ := e.Attrib("", name)
		s = strings.TrimSpace(s)
		if s == "" || s == "auto" {
			s = "100%"
		}
		if p, ok := strings.CutSuffix(s, "%"); ok {
			if v, err := strconv.ParseFloat(p, 64); err == nil {
				whole = true
				return strconv.FormatFloat(v*float64(window)/100, 'f', -1, 64)
			}
		}
		return s
	}
	return one("width", *width), one("height", *height), whole
}

func load(u string) ([]byte, error) {
	name, ok := strings.CutPrefix(u, base)
	if !ok {
		return nil, errors.New("not in the suite")
	}
	name, _, _ = strings.Cut(name, "#")
	name, _, _ = strings.Cut(name, "?")
	name, err := url.PathUnescape(name)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(*root, filepath.FromSlash(path.Clean("/"+name))))
}

func ours(name string, src svg.FontSource) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PANIC: %v\n%s", r, debug.Stack())
		}
	}()
	b, err := load(base + name)
	if err != nil {
		return err
	}
	e, err := svg.ParseElement(bytes.NewReader(b))
	if err != nil {
		return err
	}
	w, h, _ := size(e)
	set := func(name, value string) {
		for i := range e.Attr {
			if e.Attr[i].Name.Space == "" && e.Attr[i].Name.Local == name {
				e.Attr[i].Value = value
				return
			}
		}
		e.Attr = append(e.Attr, xml.Attr{Name: xml.Name{Local: name}, Value: value})
	}
	set("width", w)
	set("height", h)
	d, err := svg.Build(e, &svg.Options{BaseURL: base + name, Load: load, Fonts: src})
	if err != nil {
		return err
	}
	return save(picture("ours", name), d.Rasterize(int(d.Width*float64(*scale)+.5), int(d.Height*float64(*scale)+.5)))
}

func window() image.Rectangle { return image.Rect(0, 0, *width**scale, *height**scale) }

// save puts the picture at the top left corner of a white window.
func save(name string, p image.Image) error {
	all := image.NewRGBA(window())
	draw.Draw(all, all.Rect, image.White, image.Point{}, draw.Src)
	if p != nil {
		draw.Draw(all, all.Rect, p, p.Bounds().Min, draw.Over)
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, all)
}

func chrome(files []file) error {
	var list bytes.Buffer
	for _, f := range files {
		if _, err := os.Stat(picture("chrome", f.name)); err != nil {
			fmt.Fprintf(&list, "%s\t%s\n", f.name, picture("chrome", f.name))
		}
	}
	if list.Len() == 0 {
		return nil
	}
	js := filepath.Join(*out, "chrome.js")
	if err := os.WriteFile(js, chromeJS, 0o644); err != nil {
		return err
	}
	c := exec.Command("node", js, *root, strconv.Itoa(*width), strconv.Itoa(*height), strconv.Itoa(*scale))
	c.Stdin, c.Stdout, c.Stderr = &list, os.Stdout, os.Stderr
	return c.Run()
}

func rsvg(f file) {
	if _, err := os.Stat(picture("rsvg", f.name)); err == nil || !strings.HasSuffix(f.name, ".svg") {
		return
	}
	name := filepath.Join(*root, f.name)
	b, err := os.ReadFile(name)
	if err != nil {
		return
	}
	e, err := svg.ParseElement(bytes.NewReader(b))
	if err != nil {
		return
	}
	args := []string{"-u"}
	if w, h, whole := size(e); whole {
		w, h = times(w), times(h)
		args = append(args, "-a", "-w", w, "-h", h, "--page-width", w, "--page-height", h)
	} else {
		args = append(args, "-z", strconv.Itoa(*scale))
	}
	b, err = exec.Command("timeout", append([]string{"20", "rsvg-convert"}, append(args, name)...)...).Output()
	if err != nil {
		return
	}
	if p, err := png.Decode(bytes.NewReader(b)); err == nil {
		_ = save(picture("rsvg", f.name), p)
	}
}

// times returns a length times the scale, or a unit's as it is.
func times(s string) string {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return s
	}
	return strconv.FormatFloat(v*float64(*scale), 'f', -1, 64)
}

func open(who, name string) *image.RGBA {
	if name == "" {
		return nil
	}
	f, err := os.Open(picture(who, name))
	if err != nil {
		return nil
	}
	defer f.Close()
	p, err := png.Decode(f)
	if err != nil {
		return nil
	}
	if p, ok := p.(*image.RGBA); ok && p.Rect == window() {
		return p
	}
	q := image.NewRGBA(window())
	draw.Draw(q, q.Rect, p, image.Point{}, draw.Src)
	return q
}

func off(a, b []uint8) bool {
	for i := range 3 {
		if d := int(a[i]) - int(b[i]); d > *tol || -d > *tol {
			return true
		}
	}
	return false
}

// differ counts the pixels that differ, or returns -1 without both pictures.
func differ(a, b *image.RGBA) int {
	if a == nil || b == nil {
		return -1
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if off(a.Pix[i:], b.Pix[i:]) {
			n++
		}
	}
	return n
}

func compare(files []file) error {
	type row struct {
		file
		n [5]int
	}
	var mu sync.Mutex
	var rows []row
	each(files, func(f file) {
		o, c, r := open("ours", f.name), open("chrome", f.name), open("rsvg", f.name)
		x := row{f, [5]int{differ(o, c), differ(o, r), differ(c, r), differ(o, open("ours", f.ref)), differ(c, open("chrome", f.ref))}}
		mu.Lock()
		rows = append(rows, x)
		mu.Unlock()
		if name := picture("sheets", f.name); *sheets && x.n[0] > 0 {
			_ = sheet(name, o, c, r)
		} else {
			os.Remove(name)
		}
	})
	slices.SortFunc(rows, func(a, b row) int { return strings.Compare(a.name, b.name) })
	f, err := os.Create(filepath.Join(*out, "result.txt"))
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	fmt.Fprintf(w, "%8s %8s %8s %8s %8s\n", "chrome", "rsvg", "chr-rsvg", "ref", "chr-ref")
	same, limit := 0, window().Dx()*window().Dy()/1000
	compared := 0
	for _, x := range rows {
		if !strings.HasSuffix(x.name, ".html") { // some references are web pages
			compared++
		}
		for _, n := range x.n {
			if n < 0 {
				fmt.Fprintf(w, "%8s ", "-")
			} else {
				fmt.Fprintf(w, "%8d ", n)
			}
		}
		fmt.Fprintln(w, x.name)
		if x.n[0] >= 0 && x.n[0] <= limit {
			same++
		}
	}
	fmt.Printf("%d files, %d like Chrome's (0.1 %% of the pixels)\n", compared, same)
	return w.Flush()
}

// sheet draws the pictures side by side.
func sheet(name string, ours, chrome, rsvg *image.RGBA) error {
	w, h := window().Dx(), window().Dy()
	s := image.NewRGBA(image.Rect(0, 0, 2*w+4, 2*h+4))
	draw.Draw(s, s.Rect, image.NewUniform(color.RGBA{255, 0, 200, 255}), image.Point{}, draw.Src)
	for i, p := range []*image.RGBA{ours, chrome, rsvg, nil} {
		at := image.Rect(0, 0, w, h).Add(image.Pt(i%2*(w+4), i/2*(h+4)))
		if p != nil {
			draw.Draw(s, at, p, image.Point{}, draw.Src)
		} else if i == 3 && ours != nil && chrome != nil {
			for y := range h {
				for x := range w {
					c := color.RGBA{255, 255, 255, 255}
					if k := y*ours.Stride + x*4; off(ours.Pix[k:], chrome.Pix[k:]) {
						c = color.RGBA{A: 255}
					}
					s.SetRGBA(at.Min.X+x, at.Min.Y+y, c)
				}
			}
		}
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, s)
}
