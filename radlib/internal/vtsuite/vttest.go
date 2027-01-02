package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// vtPage is what one test of vttest had written when it waited for a key, and
// what the Screen showed then.
type vtPage struct {
	Test string // the choices in the menus, such as 11.2.3
	Page int
	Out  []byte // since the page before, or since vttest began
	Rows []vtRow
}

// vtRow is a row of a screen: its text, and the SGR parameters of each cell
// that has any.
type vtRow struct {
	Text string
	SGR  map[int]string `json:",omitempty"`
}

// runVttest goes through all menus of the program vttest and returns the
// pages of its tests in order. Each test runs in a vttest of its own.
func runVttest(program string, only *regexp.Regexp) ([]vtPage, error) {
	program, err := exec.LookPath(program)
	if err != nil {
		return nil, err
	}
	var (
		all   = map[string][]vtPage{}
		order []string
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan bool, 8)
		walk  func(path []int)
	)
	walk = func(path []int) {
		defer wg.Done()
		slots <- true
		pages, choices := vttestAt(program, path)
		<-slots
		name := pathName(path)
		mu.Lock()
		if len(pages) > 0 && only.MatchString(name) {
			for i := range pages {
				pages[i].Test, pages[i].Page = name, i+1
			}
			all[name] = pages
			order = append(order, name)
		}
		mu.Unlock()
		for i := 1; i <= choices; i++ {
			next := append(append([]int(nil), path...), i)
			if len(next) > 5 || slices.Contains(notShown, pathName(next)) {
				continue
			}
			wg.Add(1)
			go walk(next)
		}
	}
	wg.Add(1)
	walk(nil)
	wg.Wait()
	sortNames(order)
	var out []vtPage
	for _, n := range order {
		out = append(out, all[n]...)
	}
	return out, nil
}

// notShown are menus whose tests can't be compared: the keyboard, Tektronix,
// window operations and vttest's own settings.
var notShown = []string{"5", "11.8.6", "11.8.8", "12"}

func pathName(path []int) string {
	var s []string
	for _, n := range path {
		s = append(s, strconv.Itoa(n))
	}
	return strings.Join(s, ".")
}

var (
	vtChoice = regexp.MustCompile(`Enter choice number \(0 - (\d+)\):\s*$`)
	vtPush   = regexp.MustCompile(`Push <RETURN>\s*$`)
)

// vttestAt starts vttest and makes the choices of path. It returns the pages
// that the last one shows, or how many choices the menu has that it leads to.
func vttestAt(program string, path []int) (pages []vtPage, choices int) {
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LANG=C", "LC_ALL=C")
	p, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Col: 80, Row: 24}})
	if err != nil {
		return nil, 0
	}
	defer func() { cmd.Process.Kill(); p.Close(); cmd.Wait() }()
	s := vt.NewScreen(80, 24, &vt.Options{LineSizes: true, OnReply: func(b []byte) { p.Write(b) }})
	read := make(chan []byte, 100)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				read <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(read)
				return
			}
		}
	}()
	var out []byte
	var last []vtRow // the menu before
	end := time.Now().Add(time.Minute)
	stuck := 0
	for time.Now().Before(end) {
		// Until it waits for a key.
		kind, quiet, began := "", time.Now(), time.Now()
		for kind == "" {
			if time.Since(began) > 15*time.Second {
				kind = "other" // it never stops writing
				break
			}
			select {
			case b, ok := <-read:
				if !ok {
					return pages, 0
				}
				out = append(out, b...)
				s.Write(b)
				quiet = time.Now()
			case <-time.After(60 * time.Millisecond):
				text := beforeCursor(s)
				switch {
				case vtChoice.MatchString(text):
					kind = "menu"
				case vtPush.MatchString(text):
					kind = "push"
				case time.Since(quiet) > 1500*time.Millisecond:
					kind = "other"
				}
			}
		}
		if kind == "menu" {
			menu := dump(s)
			switch {
			case len(path) == 0 && !sameMenu(menu, last): // it leads to a menu
				n, _ := strconv.Atoi(vtChoice.FindStringSubmatch(beforeCursor(s))[1])
				return pages, n
			case sameMenu(menu, last): // back from the test
				return pages, 0
			}
			last = menu
			fmt.Fprintf(p, "%d\r", path[0])
			path = path[1:]
			if len(path) == 0 {
				pages = nil
			}
			continue
		}
		if len(path) == 0 {
			pages = append(pages, vtPage{Out: out, Rows: dump(s)})
			out = nil
		}
		if kind == "other" {
			if stuck++; stuck > 3 {
				return pages, 0
			}
			fmt.Fprint(p, []string{"\r", "q", "0\r", "\r"}[stuck-1])
			continue
		}
		stuck = 0
		fmt.Fprint(p, "\r")
	}
	return pages, 0
}

func beforeCursor(s *vt.Screen) string {
	x, y := s.Cursor()
	var b strings.Builder
	for _, c := range s.Line(y)[:x] {
		if c.Width > 0 {
			b.WriteString(plain(s.CellText(c)))
		}
	}
	return b.String()
}

// sameMenu tells that a is the menu b. A choice in it can have changed.
func sameMenu(a, b []vtRow) bool {
	differ := 0
	for i := range b {
		if a[i].Text != b[i].Text {
			differ++
		}
	}
	return b != nil && differ <= 2
}

// dump returns the rows of s as record_xterm.py does those of xterm.
func dump(s *vt.Screen) []vtRow {
	cols, rows := s.Size()
	var out []vtRow
	for y := range rows {
		r := vtRow{SGR: map[int]string{}}
		var b strings.Builder
		for x := range cols {
			c := s.Line(y)[x]
			b.WriteString(plain(s.CellText(c)))
			if sgr := strings.Join(sgrOf(c.Style), ";"); sgr != "" {
				r.SGR[x] = sgr
			}
		}
		r.Text = strings.TrimRight(b.String(), " ")
		out = append(out, r)
	}
	return out
}

func sortNames(names []string) {
	key := func(n string) string {
		k := ""
		for _, p := range strings.Split(n, ".") {
			k += fmt.Sprintf("%3s.", p)
		}
		return k
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(key(a), key(b)) })
}

// writePages writes the pages for record_xterm.py, one a line.
func writePages(file string, pages []vtPage) error {
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	e := json.NewEncoder(f)
	for _, p := range pages {
		if err := e.Encode(p); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

// readPages reads the pages that record_xterm.py has written.
func readPages(file string) ([]vtPage, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []vtPage
	for d := json.NewDecoder(f); ; {
		var p vtPage
		if err := d.Decode(&p); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
}

// comparePages plays pages to Screens and returns the results by page, with
// the first thing that is not as xterm has shown it for each that differs.
func comparePages(pages []vtPage) (map[string]result, map[string]string) {
	all, why := map[string]result{}, map[string]string{}
	var s *vt.Screen
	test := ""
	for _, p := range pages {
		if p.Test != test {
			s, test = newScreen(80, 24, func([]byte) {}), p.Test
		}
		s.Write(p.Out)
		name := fmt.Sprintf("%s/%d", p.Test, p.Page)
		if len(p.Rows) == 0 {
			all[name], why[name] = skipped, "xterm's page is not recorded"
		} else if w := differs(dump(s), p.Rows); w != "" {
			all[name], why[name] = fail, w
		} else {
			all[name] = pass
		}
	}
	return all, why
}

// differs describes the first row of got that is not as in want.
func differs(got, want []vtRow) string {
	for y := range want {
		if y >= len(got) {
			return fmt.Sprintf("%d rows, want %d", len(got), len(want))
		}
		if g, w := got[y].Text, want[y].Text; g != w {
			return fmt.Sprintf("row %d is %q, want %q", y+1, g, w)
		}
		text := []rune(want[y].Text)
		for x := range 80 {
			blank := x >= len(text) || text[x] == ' '
			if g, w := sortedSGR(got[y].SGR[x], blank), sortedSGR(want[y].SGR[x], blank); g != w {
				return fmt.Sprintf("row %d, column %d (%q): SGR %q, want %q", y+1, x+1, want[y].Text, g, w)
			}
		}
	}
	return ""
}

// sortedSGR orders SGR parameters. For a blank it leaves out what doesn't show
// there, such as the text's colour, which xterm keeps and a Screen doesn't.
func sortedSGR(s string, blank bool) string {
	if s == "" {
		return ""
	}
	p := strings.Split(s, ";")
	if blank && !slices.Contains(p, "7") {
		p = slices.DeleteFunc(p, func(p string) bool {
			return p != "4" && p != "21" && p != "9" && !strings.HasPrefix(p, "48") && !(len(p) == 2 && p[0] == '4') && !strings.HasPrefix(p, "10")
		})
	}
	slices.Sort(p)
	return strings.Join(p, ";")
}
