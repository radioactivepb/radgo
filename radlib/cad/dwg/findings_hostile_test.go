package dwg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"testing"
	"time"
)

// parts are the sections of a file that Read decodes.
type parts struct {
	ver                       Version
	b                         []byte // the first bytes of the file, for R2000 all
	header, classes, omap, ob []byte
}

func partsOf(b []byte) (*parts, error) {
	p := &parts{ver: Version(b[:6]), b: b}
	secs := []struct {
		n string
		p *[]byte
	}{{secHeader, &p.header}, {secClasses, &p.classes}, {secHandles, &p.omap}, {secObjects, &p.ob}}
	var section func(string) ([]byte, error)
	switch {
	case p.ver == R2000:
		f := &rdFile{b: b, recs: map[int][2]int{}, lim: readLimits(nil)}
		var err error
		p.header, p.classes, p.omap, err = f.sectionsR2000()
		p.ob = b
		return p, err
	case p.ver == r2007:
		c, err := open2007(b, DefaultMaxFileSize)
		if err != nil {
			return nil, err
		}
		section = c.section
	default:
		c, err := openContainer(b, DefaultMaxFileSize, false)
		if err != nil {
			return nil, err
		}
		section = c.section
	}
	for _, s := range secs {
		var err error
		if *s.p, err = section(s.n); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// open does what parseFile does behind the container.
func (p *parts) open() (*rdFile, error) {
	lim := readLimits(nil)
	f := &rdFile{lim: lim, ver: p.ver, b: p.ob, classes: map[int]rdClass{}, recs: map[int][2]int{}}
	f.longSizes = f.ver >= r2018 || f.ver >= r2010 && p.b[0x0B] > 3
	f.backed = int64(len(f.b))
	f.work, f.vertsMax = 4*f.backed+1<<20, lim.MaxVertices
	if f.ver >= R2004 {
		f.vertsMax = int(min(int64(f.vertsMax), f.backed/minVertexBytes+1<<16))
	}
	f.verts = f.vertsMax
	hd, err := f.sentinelSection(p.header, sentHeaderStart, sentHeaderEnd, false)
	if err != nil {
		return nil, err
	}
	if f.hdr, err = f.readHeaderVars(hd); err != nil {
		return nil, err
	}
	if err = f.readClasses(p.classes); err != nil {
		return nil, err
	}
	n, err := f.objectMap(p.omap, nil)
	if err != nil {
		return nil, err
	}
	f.omap = make(map[uint64]int, n)
	_, err = f.objectMap(p.omap, f.omap)
	return f, err
}

// TestFindingsHostile changes some bytes of an object, of the object map, of
// the header or of the classes in real files, makes the CRC right again, and
// reads them: for a panic, an error of another kind, time and memory.
// $DWG_HOSTILE is the time it takes for each version, in seconds.
func TestFindingsHostile(t *testing.T) {
	dir, secs := os.Getenv("DWG_SAMPLES_NEWER"), os.Getenv("DWG_HOSTILE")
	if dir == "" || secs == "" {
		t.Skip("DWG_SAMPLES_NEWER and DWG_HOSTILE are not set")
	}
	n, _ := strconv.Atoi(secs)
	for _, v := range []Version{R2000, R2004, r2007, r2010, r2013, r2018} {
		t.Run(string(v), func(t *testing.T) {
			t.Parallel()
			hostile(t, dir, v, time.Duration(n)*time.Second)
		})
	}
}

func hostile(t *testing.T, dir string, v Version, d time.Duration) {
	files, _ := filepath.Glob(filepath.Join(dir, string(v), "*.dwg"))
	type src struct {
		name string
		*parts
		objs [][3]int // of each object, where it starts, its data and its end
		base time.Duration
	}
	var srcs []*src
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > 1<<20 { // small ones, to try many
			continue
		}
		p, err := partsOf(b)
		if err != nil {
			continue
		}
		f, err := p.open()
		if err != nil {
			continue
		}
		s := &src{name: filepath.Base(name), parts: p}
		hs := make([]uint64, 0, len(f.omap))
		for h := range f.omap {
			hs = append(hs, h)
		}
		sort.Slice(hs, func(i, j int) bool { return hs[i] < hs[j] })
		for _, h := range hs {
			at := f.omap[h]
			o, err := f.readObject(at)
			if err != nil {
				continue
			}
			_, k, _ := readMS(f.b[at:])
			if v >= r2010 {
				_, m, _ := readUMC(f.b[at+k:])
				k += m
			}
			s.objs = append(s.objs, [3]int{at, at + k, at + k + o.size})
			if o.typ < 0x50 && o.typ != 0x4F && o.typ != typeDictionary { // those that Read decodes, more often
				for range 8 {
					s.objs = append(s.objs, [3]int{at, at + k, at + k + o.size})
				}
			}
		}
		if len(s.objs) > 0 {
			srcs = append(srcs, s)
		}
	}
	if len(srcs) == 0 {
		t.Skip("no files")
	}
	r := rand.New(rand.NewSource(int64(v[5]) + time.Now().Unix()/3600))
	kinds := map[string]int{}
	var slow time.Duration
	slowWhat, runs := "", 0
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		s := srcs[r.Intn(len(srcs))]
		var undo []func()
		poke := func(b []byte, from, to int) {
			if to <= from {
				return
			}
			at := from + r.Intn(to-from)
			for i := at; i < min(to, at+1+r.Intn(4)); i++ {
				old := b[i]
				undo = append(undo, func() { b[i] = old })
				switch r.Intn(4) {
				case 0:
					b[i] ^= 1 << r.Intn(8)
				case 1:
					b[i] = 0
				case 2:
					b[i] = 0xFF
				default:
					b[i] = byte(r.Intn(256))
				}
			}
		}
		what := ""
		switch k := r.Intn(20); {
		case k == 0:
			what = "header"
			poke(s.header, 20, len(s.header)-18)
		case k == 1:
			what = "classes"
			poke(s.classes, 20, len(s.classes)-18)
		case k == 2:
			what = "map"
			poke(s.omap, 0, len(s.omap))
		default:
			o := s.objs[r.Intn(len(s.objs))]
			what = fmt.Sprintf("object at %#x", o[0])
			for range 1 + r.Intn(3) {
				poke(s.ob, o[1], o[2])
			}
			c0, c1 := s.ob[o[2]], s.ob[o[2]+1]
			undo = append(undo, func() { s.ob[o[2]], s.ob[o[2]+1] = c0, c1 })
			binary.LittleEndian.PutUint16(s.ob[o[2]:], crc8(crcSeedSection, s.ob[o[0]:o[2]]))
		}
		start := time.Now()
		err := func() (err error) {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("PANIC %v in %s, %s\n%s", p, s.name, what, debug.Stack())
				}
			}()
			f, err := s.open()
			if err != nil {
				return err
			}
			if runs%2 == 0 { // on past the entities that Read refuses, and through project
				f.lim.SkipUnsupported = true
			}
			_, err = f.toDrawing()
			return err
		}()
		if e := time.Since(start); e > slow {
			slow, slowWhat = e, s.name+" "+what
		}
		runs++
		switch {
		case err == nil:
			kinds["ok"]++
		case errors.Is(err, ErrUnsupported):
			kinds["unsupported"]++
		case errors.Is(err, ErrFormat):
			kinds["format"]++
		case errors.Is(err, ErrTooLarge):
			kinds["too large"]++
		default:
			kinds["other"]++
			if kinds["other"] < 4 {
				t.Errorf("%v", err)
			}
		}
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	t.Logf("%s: %d files, %d runs, %v, the slowest %v (%s)", v, len(srcs), runs, kinds, slow, slowWhat)
}
