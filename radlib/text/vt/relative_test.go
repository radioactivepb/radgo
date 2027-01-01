package vt

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// px1 sends image id, of one pixel, and shows it as show says.
func px1(id int, show string) string {
	return fmt.Sprintf("\x1b_Ga=T,f=24,s=1,v=1,i=%d,%s;AAAA\x1b\\", id, show)
}

// put is a command that shows an image that is there.
func put(keys string) string { return "\x1b_Ga=p," + keys + "\x1b\\" }

// shownAt lists what a view shows: image/placement@column,row.
func shownAt(s *Screen, offset int) string {
	var out []string
	for _, v := range s.Images(offset) {
		out = append(out, fmt.Sprintf("%d/%d@%d,%d", v.Image.ID, v.ID, v.Col, v.Row))
	}
	return strings.Join(out, " ")
}

// What a program is told, and what is shown and kept, as kitty has it.
func TestRelativePlacement(t *testing.T) {
	parent := px1(1, "p=1,c=4,r=2,C=1")
	deep := func(n int) string {
		out := parent
		for i := range n {
			out += put(fmt.Sprintf("i=1,p=%d,P=1,Q=%d,H=1,c=1,r=1,q=1", i+2, i+1))
		}
		return out
	}
	for _, tc := range []struct{ name, in, reply, shown string }{
		{"inside it", parent + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=1,V=1"), "2,p=1;OK", "1/1@0,0 2/1@1,1"},
		{"left of it and above", "\x1b[3;5H" + parent + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=-3,V=-2"), "2,p=1;OK", "1/1@4,2 2/1@1,0"},
		{"partly beside the screen", parent + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=-1"), "2,p=1;OK", "1/1@0,0 2/1@-1,0"},
		{"beside the screen", parent + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=-2"), "2,p=1;OK", "1/1@0,0"},
		{"far away", parent + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=2147483647,V=-2147483648"), "2,p=1;OK", "1/1@0,0"},
		{"the first of the image", parent + "\x1b[1;7H" + put("i=1,p=2,c=1,r=1,C=1") + px1(2, "p=1,P=1,H=1"), "2,p=1;OK", "1/1@0,0 1/2@6,0 2/1@1,0"},
		{"without an id", parent + px1(2, "P=1,Q=1") + put("i=2,P=1,Q=1,H=1"), "2;OK", "1/1@0,0 2/0@0,0 2/0@1,0"},
		{"no such image", parent + put("i=1,p=2,P=9"), "1,p=2;ENOPARENT", "1/1@0,0"},
		{"no such placement", parent + put("i=1,p=2,P=1,Q=9"), "1,p=2;ENOPARENT", "1/1@0,0"},
		{"an image nothing shows", parent + "\x1b_Ga=t,f=24,s=1,v=1,i=3;AAAA\x1b\\" + put("i=1,p=2,P=3"), "1,p=2;ENOPARENT", "1/1@0,0"},
		{"to itself", parent + put("i=1,p=1,P=1,Q=1"), "1,p=1;EINVAL", "1/1@0,0"},
		{"to itself, without its id", parent + put("i=1,p=1,P=1"), "1,p=1;EINVAL", "1/1@0,0"},
		{"in a circle", deep(3) + put("i=1,p=2,P=1,Q=4"), "1,p=2;ECYCLE", "1/1@0,0 1/2@1,0 1/3@2,0 1/4@3,0"},
		{"a circle from the first", deep(3) + put("i=1,p=1,P=1,Q=3"), "1,p=1;ECYCLE", "1/1@0,0 1/2@1,0 1/3@2,0 1/4@3,0"},
		{"8 levels", deep(7) + put("i=1,p=9,P=1,Q=8,H=-7"), "1,p=9;OK",
			"1/1@0,0 1/2@1,0 1/3@2,0 1/4@3,0 1/5@4,0 1/6@5,0 1/7@6,0 1/8@7,0 1/9@0,0"},
		{"9 levels", deep(8) + put("i=1,p=10,P=1,Q=9"), "1,p=10;ETOODEEP",
			"1/1@0,0 1/2@1,0 1/3@2,0 1/4@3,0 1/5@4,0 1/6@5,0 1/7@6,0 1/8@7,0 1/9@8,0"},
		{"9 levels, by moving a chain", deep(8) + px1(2, "p=1,C=1,q=1") + put("i=1,p=1,P=2,Q=1"), "1,p=1;ETOODEEP",
			"1/1@0,0 1/2@1,0 1/3@2,0 1/4@3,0 1/5@4,0 1/6@5,0 1/7@6,0 1/8@7,0 1/9@8,0 2/1@0,0"},
		{"a virtual one with a parent", parent + put("i=1,p=2,U=1,P=1"), "1,p=2;EINVAL", "1/1@0,0"},
		{"a parent on the other screen", parent + "\x1b[?1049h" + put("i=1,p=2,P=1"), "1,p=2;ENOPARENT", ""},
	} {
		s, rep := newGfxScreen(12, 6)
		in := tc.in
		last := strings.LastIndex(in, "\x1b_G")
		s.Write([]byte(in[:last]))
		*rep = nil
		x, y := s.Cursor()
		s.Write([]byte(in[last:]))
		if got := string(*rep); !strings.HasPrefix(got, "\x1b_Gi="+tc.reply) {
			t.Errorf("%s: the answer is %q, want %q", tc.name, got, tc.reply)
		}
		if got := shownAt(s, 0); got != tc.shown {
			t.Errorf("%s: shows %s, want %s", tc.name, got, tc.shown)
		}
		if nx, ny := s.Cursor(); nx != x || ny != y {
			t.Errorf("%s: the cursor went from %d,%d to %d,%d", tc.name, x, y, nx, ny)
		}
		checkRelative(t, s)
	}
}

// A relative placement goes wherever its parent goes.
func TestRelativeMoves(t *testing.T) {
	at := func(row, col int) string { return fmt.Sprintf("\x1b[%d;%dH", row, col) }
	// The parent at 4,3 and 4 by 2 cells, its child at 5,4 and the child's at 3,2.
	pics := at(4, 5) + px1(1, "p=1,c=4,r=2,C=1") + px1(2, "p=1,c=2,r=1,P=1,Q=1,H=1,V=1") + px1(3, "p=1,c=1,r=1,P=2,Q=1,H=-2,V=-2")
	for _, tc := range []struct {
		name, in string
		do       func(*Screen)
		offset   int
		shown    string
	}{
		{name: "nothing", shown: "1/1@4,3 2/1@5,4 3/1@3,2"},
		{name: "output", in: at(8, 1) + "\n\n", shown: "1/1@4,1 2/1@5,2 3/1@3,0"},
		{name: "into the history", in: at(8, 1) + "\n\n\n\n", shown: "1/1@4,-1 2/1@5,0"},
		{name: "a look at the history", in: at(8, 1) + strings.Repeat("\n", 9), offset: 7, shown: "1/1@4,1 2/1@5,2 3/1@3,0"},
		{name: "a scroll region", in: "\x1b[2;8r\x1b[S", shown: "1/1@4,2 2/1@5,3 3/1@3,1"},
		{name: "and it goes at the region's top", in: "\x1b[3;8r\x1b[S", shown: "1/1@4,2 2/1@5,3"},
		{name: "down in it", in: "\x1b[2;8r\x1b[2T", shown: "1/1@4,5 2/1@5,6 3/1@3,4"},
		{name: "cut at the region's top", in: "\x1b[4;8r\x1b[S", shown: "1/1@4,3 2/1@5,3 3/1@3,1"},
		{name: "cut, and down again", in: "\x1b[4;8r\x1b[S\x1b[2T", shown: "1/1@4,5 2/1@5,5 3/1@3,3"},
		{name: "a region elsewhere", in: "\x1b[6;8r\x1b[S", shown: "1/1@4,3 2/1@5,4 3/1@3,2"},
		{name: "lines inserted", in: at(3, 1) + "\x1b[L", shown: "1/1@4,4 2/1@5,5 3/1@3,3"},
		{name: "sideways", in: "\x1b[?69h\x1b[2;12s" + at(1, 2) + "\x1b[2 @", shown: "1/1@2,3 2/1@3,4 3/1@1,2"},
		{name: "put elsewhere", in: at(1, 3) + put("i=1,p=1,c=4,r=2,C=1"), shown: "1/1@2,0 2/1@3,1"},
		{name: "put where the screen scrolls for it", in: "\x1b[?1049h" + pics + put("i=2,p=1,c=2,r=1,P=1,Q=1") + at(3, 9) + px1(4, "p=1,C=1") + at(8, 1) + put("i=1,p=1,c=4,r=2"), shown: "1/1@0,6 2/1@0,6 4/1@8,1"},
		{name: "put below another", in: at(1, 1) + px1(4, "p=1,C=1") + put("i=1,p=1,c=4,r=2,P=4,Q=1,H=3,V=4"), shown: "1/1@3,4 2/1@4,5 3/1@2,3 4/1@0,0"},
		{name: "the child elsewhere", in: put("i=2,p=1,c=2,r=1,P=1,Q=1,H=2,V=2"), shown: "1/1@4,3 2/1@6,5 3/1@4,3"},
		{name: "the child alone", in: at(1, 1) + put("i=2,p=1,c=2,r=1,C=1") + put("i=3,p=1,c=1,r=1,P=2,Q=1,H=1") + "\x1b_Ga=d,d=i,i=1\x1b\\", shown: "2/1@0,0 3/1@1,0"},
		{name: "the other screen", in: "\x1b[?1049h"},
		{name: "there and back", in: "\x1b[?1049h\x1b[2J\x1b[?1049l", shown: "1/1@4,3 2/1@5,4 3/1@3,2"},
		{name: "a wider screen", do: func(s *Screen) { s.Resize(20, 8) }, shown: "1/1@4,3 2/1@5,4 3/1@3,2"},
		{name: "a lower screen", in: at(8, 1) + "x", do: func(s *Screen) { s.Resize(12, 6) }, shown: "1/1@4,1 2/1@5,2 3/1@3,0"},

		{name: "the first deleted", in: "\x1b_Ga=d,d=i,i=1,p=1\x1b\\"},
		{name: "the image deleted", in: "\x1b_Ga=d,d=I,i=1\x1b\\"},
		{name: "the image sent again", in: "\x1b_Ga=t,f=24,s=1,v=1,i=1;AAAA\x1b\\"},
		{name: "the child deleted", in: "\x1b_Ga=d,d=i,i=2\x1b\\", shown: "1/1@4,3"},
		{name: "deleted at a cell", in: "\x1b_Ga=d,d=p,x=4,y=3\x1b\\", shown: "1/1@4,3 2/1@5,4"},
		{name: "deleted by row", in: "\x1b_Ga=d,d=y,y=3\x1b\\", shown: "1/1@4,3 2/1@5,4"},
		{name: "deleted by column", in: "\x1b_Ga=d,d=x,x=4\x1b\\", shown: "1/1@4,3 2/1@5,4"},
		{name: "deleted by range", in: "\x1b_Ga=d,d=r,x=2,y=3\x1b\\", shown: "1/1@4,3"},
		{name: "all deleted", in: "\x1b_Ga=d\x1b\\"},
		{name: "cleared", in: "\x1b[2J"},
		{name: "cleared with the parent in the history", in: put("i=2,p=1,c=2,r=1,P=1,Q=1,V=4") + at(8, 1) + "\n\n\n\n\n\x1b[2J", offset: 5, shown: "1/1@4,3"},
		{name: "the history cleared", in: at(8, 1) + "\n\n\n\n\n\x1b[3J"},
		{name: "reset", in: "\x1bc"},
	} {
		s, _ := newGfxScreen(12, 8)
		s.SetScrollback(100)
		s.Write([]byte(pics))
		s.ClearDirty()
		s.Write([]byte(tc.in))
		if tc.do != nil {
			tc.do(s)
		}
		if got := shownAt(s, tc.offset); got != tc.shown {
			t.Errorf("%s: shows %s, want %s", tc.name, got, tc.shown)
		}
		checkRelative(t, s)
	}
}

// The image of a relative placement that goes with its parent goes too, if
// nothing else shows it. One that the program deletes itself stays.
func TestRelativeImageGoes(t *testing.T) {
	s, _ := newGfxScreen(12, 6)
	s.Write([]byte(px1(1, "p=1,C=1") + px1(2, "P=1") + px1(3, "P=1") + put("i=3,p=1,C=1") + px1(4, "P=1") + "\x1b_Ga=d,d=i,i=4\x1b\\\x1b_Ga=d,d=i,i=1\x1b\\"))
	s.Write([]byte(px1(5, "p=1,U=1") + px1(6, "P=5") + put("i=5,p=2,P=5") + "\x1b_Ga=d,d=i,i=5\x1b\\"))
	for id, want := range map[uint32]bool{1: true, 2: false, 3: true, 4: true, 5: true, 6: false} {
		if got := s.gfx.images[id] != nil; got != want {
			t.Errorf("image %d is there: %v", id, got)
		}
	}
}

// Relative to a virtual placement: it is where the placeholders are.
func TestRelativeToVirtual(t *testing.T) {
	cells := func(row, col int, rows ...int) string {
		out := "\x1b[38;5;42m"
		for i, r := range rows {
			out += fmt.Sprintf("\x1b[%d;%dH%s%s", row+i, col, ph(r, 0, -1), ph(r, 1, -1))
		}
		return out + "\x1b[m"
	}
	s, rep := newGfxScreen(12, 6)
	s.SetScrollback(100)
	s.Write([]byte(px1(42, "p=1,U=1,c=2,r=3") + px1(2, "p=1,c=1,r=1,P=42,H=1,V=2") + px1(3, "p=1,c=1,r=1,P=2,H=1")))
	if got, want := string(*rep), "\x1b_Gi=42,p=1;OK\x1b\\\x1b_Gi=2,p=1;OK\x1b\\\x1b_Gi=3,p=1;OK\x1b\\"; got != want {
		t.Fatalf("the answers are %q", got)
	}
	step := func(name, in string, offset int, want string) {
		t.Helper()
		s.ClearDirty()
		was := s.Images(0)
		rows := map[int]bool{}
		for _, v := range was {
			rows[v.Row] = true
		}
		before := shownAt(s, 0)
		s.Write([]byte(in))
		if got := shownAt(s, offset); got != want {
			t.Errorf("%s: shows %s, want %s", name, got, want)
		}
		if shownAt(s, 0) != before && s.Shifted() == 0 { // both where it was and where it is have to be drawn
			for _, v := range s.Images(0) {
				rows[v.Row] = true
			}
			for y := range rows {
				if y >= 0 && !s.Dirty(y) {
					t.Errorf("%s: row %d is not marked", name, y)
				}
			}
		}
		checkRelative(t, s)
	}
	step("no placeholders", "", 0, "")
	step("placeholders", cells(2, 3, 0, 1, 2), 0, "2/1@3,3 3/1@4,3")
	step("elsewhere too", cells(1, 8, 0), 0, "2/1@3,2 3/1@4,2")
	step("only there", "\x1b[2;1H\x1b[J", 0, "2/1@8,2 3/1@9,2")
	step("only the last rows", "\x1b[2J"+cells(1, 3, 1, 2), 0, "2/1@3,1 3/1@4,1")
	step("cleared", "\x1b[2J", 0, "")
	step("again", cells(4, 5, 0, 1, 2), 0, "2/1@5,5 3/1@6,5")
	step("scrolled", "\x1b[6;1H\n\n\n\n", 0, "2/1@5,1 3/1@6,1")
	step("in the history", "\n\n\n\n", 6, "2/1@5,3 3/1@6,3")
	step("and not on the screen", "", 0, "")
	step("on the other screen", "\x1b[?1049h"+cells(1, 1, 0), 0, "2/1@1,2 3/1@2,2")
	step("the virtual one again", "\x1b_Gq=2,a=p,i=42,p=1,U=1,c=2,r=1\x1b\\", 0, "2/1@1,2 3/1@2,2")
	step("deleted at a cell", "\x1b_Ga=d,d=p,x=3,y=3\x1b\\", 0, "2/1@1,2")
	step("the virtual one deleted", "\x1b_Ga=d,d=i,i=42\x1b\\", 0, "")
	if n := len(s.gfx.relative); n != 0 {
		t.Errorf("%d are left", n)
	}
}

// What Images has returned for one offset stays when it is asked for another,
// where the placeholders are elsewhere.
func TestRelativeTwoOffsets(t *testing.T) {
	s, _ := newGfxScreen(12, 6)
	s.SetScrollback(100)
	s.Write([]byte(px1(42, "p=1,U=1,c=2,r=1") + px1(2, "p=1,c=1,r=1,P=42,H=1")))
	at := func(row, col int) string {
		return fmt.Sprintf("\x1b[38;5;42m\x1b[%d;%dH%s%s\x1b[m", row, col, ph(0, 0, -1), ph(0, 1, -1))
	}
	s.Write([]byte(at(1, 1) + "\x1b[6;1H\n\n\n\n\n\n" + at(3, 7)))
	now := s.Images(0)
	then := s.Images(6)
	if len(now) != 1 || len(then) != 1 {
		t.Fatalf("%d and %d pictures", len(now), len(then))
	}
	if now[0].Col != 7 || now[0].Row != 2 || then[0].Col != 1 || then[0].Row != 0 {
		t.Errorf("at %d,%d and %d,%d; want 7,2 and 1,0", now[0].Col, now[0].Row, then[0].Col, then[0].Row)
	}
	if now[0].Placement != then[0].Placement {
		t.Error("the placement has another pointer in the second call")
	}
}

// An animation shown as a relative placement runs while it is on the screen.
func TestRelativeAnimation(t *testing.T) {
	s, _ := newGfxScreen(10, 4)
	s.Write([]byte(px1(1, "p=1,C=1,c=1,r=1,q=2")))
	startAnimation(s, "P=1,V=2", 7, 2)
	s.ClearDirty()
	if _, changed := s.Animate(time.Now().Add(time.Second)); !changed || !s.Dirty(2) {
		t.Error("the animation stands still")
	}
	s.Write([]byte("\x1b[4;1H\n\n\n\n"))
	if next, _ := s.Animate(time.Now()); !next.IsZero() {
		t.Error("a timer for one in the history")
	}
}

// checkRelative fails if what a Screen keeps of relative placements does not
// hold together.
func checkRelative(t *testing.T, s *Screen) {
	t.Helper()
	g := &s.gfx
	for _, p := range g.placements {
		if p.parent != nil || p.gone || p.virtual {
			t.Errorf("a placement: parent %v, gone %v, virtual %v", p.parent != nil, p.gone, p.virtual)
		}
	}
	for _, p := range g.virtual {
		if p.gone || !p.virtual {
			t.Error("a virtual placement that is gone, or not virtual")
		}
	}
	for _, p := range g.relative {
		n := p.hangsOn(p.root())
		if p.gone || n < 1 || n > maxRelative {
			t.Errorf("a relative placement: gone %v, %d levels", p.gone, n)
		}
		for q := p.parent; q != nil; q = q.parent {
			if !slices.Contains(g.placements, q) && !slices.Contains(g.virtual, q) && !slices.Contains(g.relative, q) {
				t.Error("a parent that is not there")
			}
		}
	}
	checkImageCounts(t, s)
}

// Random commands leave nothing that does not hold together, and the same
// whether they come at once or byte by byte.
func TestRelativeRandom(t *testing.T) {
	runs := 3000
	if testing.Short() {
		runs = 300
	}
	for seed := range runs {
		rng := rand.New(rand.NewPCG(uint64(seed), 610))
		n := rng.IntN
		a, _ := newGfxScreen(10, 6)
		b, _ := newGfxScreen(10, 6)
		a.SetScrollback(5)
		b.SetScrollback(5)
		var all []string
		for range 40 {
			id := func() int { return 1 + n(4) }
			at := fmt.Sprintf("\x1b[%d;%dH", 1+n(6), 1+n(10))
			rel := fmt.Sprintf(",P=%d,Q=%d,H=%d,V=%d", id(), n(4), n(7)-3, n(7)-3)
			cmd := ""
			switch k := n(16); {
			case k < 3:
				cmd = at + px1(id(), fmt.Sprintf("p=%d,c=%d,r=%d,C=%d", n(4), 1+n(3), 1+n(3), n(2)))
			case k < 7:
				cmd = put(fmt.Sprintf("i=%d,p=%d,c=%d,r=%d", id(), n(4), 1+n(3), 1+n(3)) + rel)
			case k == 7:
				cmd = px1(id(), fmt.Sprintf("p=%d,c=2,r=2", n(4))+rel)
			case k == 8:
				cmd = px1(id(), fmt.Sprintf("p=%d,U=1,c=2,r=2", n(4)))
			case k == 9:
				cmd = fmt.Sprintf("%s\x1b[38;5;%dm%s\x1b[m", at, id(), ph(n(2), n(2), -1))
			case k == 10:
				cmd = fmt.Sprintf("\x1b_Ga=d,d=%c,i=%d,p=%d,x=%d,y=%d\x1b\\", "aAiIcCpPxXyYrR"[n(14)], id(), n(4), 1+n(4), 1+n(4))
			case k == 11:
				top := 1 + n(4)
				cmd = fmt.Sprintf("\x1b[%d;%dr\x1b[%d%c", top, top+1+n(6-top), 1+n(2), "ST"[n(2)])
			case k == 12:
				cmd = "\x1b[r\x1b[6;1H" + strings.Repeat("\n", 1+n(4))
			case k == 13:
				cmd = []string{"\x1b[?1049h", "\x1b[?1049l", "\x1b[2J", "\x1b[3J", "\x1b[J", "\x1b[2L", "\x1b[H\x1b[2J\x1b[3J"}[n(7)]
			default:
				cmd = at + "text"
			}
			all = append(all, cmd)
			a.Write([]byte(cmd))
			for i := range len(cmd) {
				b.Write([]byte{cmd[i]})
			}
			if n(12) == 0 {
				cols, rows := 8+n(4), 4+n(4)
				a.Resize(cols, rows)
				b.Resize(cols, rows)
				all = append(all, fmt.Sprintf("size %dx%d", cols, rows))
			}
			checkRelative(t, a)
			for _, offset := range []int{0, 2} {
				if x, y := shownAt(a, offset), shownAt(b, offset); x != y {
					t.Errorf("at once: %s, byte by byte: %s", x, y)
				}
			}
			if t.Failed() {
				t.Fatalf("seed %d, after %q", seed, all)
			}
		}
	}
}

// Many relative placements stay within the limits, and take no longer than
// other ones.
func TestRelativeMany(t *testing.T) {
	s, _ := newGfxScreen(80, 24)
	s.Write([]byte(px1(1, "p=1,C=1,q=2")))
	var b strings.Builder
	for i := range maxPlacements + 100 {
		fmt.Fprintf(&b, "\x1b_Ga=p,q=2,i=1,P=1,Q=1,H=%d,V=%d\x1b\\", i%70, i%20)
	}
	s.Write([]byte(b.String()))
	if n := len(s.gfx.relative); n != maxPlacements {
		t.Errorf("%d are kept", n)
	}
	checkRelative(t, s)
	start := time.Now()
	s.Write([]byte("\x1b[1;23r" + strings.Repeat("\x1b[T\x1b[S", 200)))
	s.Write([]byte("\x1b_Ga=d,d=i,i=1,p=1\x1b\\"))
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("400 scrolls took %v", took)
	}
	if n := len(s.gfx.relative); n != 0 {
		t.Errorf("%d are left", n)
	}
}
