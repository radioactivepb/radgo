package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// xtermPatch is the xterm whose behaviour esctest expects, where versions
// differ. From 413 on xterm has an option for it whether CR goes to the left
// margin, and leaves it off; this is the last one that does as DEC's terminals.
const xtermPatch = "412"

// runEsctest runs esctest2, checked out in dir, against a Screen, and returns
// its results by test.
func runEsctest(dir, include string, verbose bool) (map[string]result, error) {
	tmp, err := os.MkdirTemp("", "vtsuite")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	log := filepath.Join(tmp, "log")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-B", "esctest.py", "--expected-terminal=xterm", "--xterm-version="+xtermPatch,
		"--max-vt-level=5", "--timeout=0.3", "--no-print-logs", "--logfile="+log, "--include="+include)
	cmd.Dir = filepath.Join(dir, "esctest")
	if err := playTo(cmd, 80, 25, nil); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(log)
	if err != nil {
		return nil, err
	}
	if verbose {
		os.Stderr.Write(b)
	}
	return parseEsctest(b), nil
}

// parseEsctest reads esctest's log.
func parseEsctest(log []byte) map[string]result {
	all := map[string]result{}
	name := ""
	sc := bufio.NewScanner(bytes.NewReader(log))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		l := sc.Text()
		if n, ok := strings.CutPrefix(l, "Run test: "); ok {
			name = n
			continue
		}
		if name == "" {
			continue
		}
		switch {
		case l == "Passed.":
			all[name], name = pass, ""
		case strings.HasPrefix(l, "Fails as expected:"):
			// xterm itself fails it, or it needs one of xterm's options.
			all[name], name = xtermFails, ""
		case strings.HasPrefix(l, "Skipped because"):
			all[name], name = skipped, ""
		case strings.HasPrefix(l, "*** TEST "):
			all[name], name = fail, ""
		}
	}
	return all
}

// playTo runs cmd on a pty whose output goes to a Screen of cols by rows, and
// answers for the terminal around it. seen, if not nil, is called after each
// byte.
func playTo(cmd *exec.Cmd, cols, rows int, seen func(*vt.Screen, *pty.Pty)) error {
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LANG=C.UTF-8", "LC_ALL=C.UTF-8")
	p, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Col: uint16(cols), Row: uint16(rows)}})
	if err != nil {
		return err
	}
	defer p.Close()
	s := newScreen(cols, rows, func(b []byte) { p.Write(b) })
	buf := make([]byte, 65536)
	for {
		n, err := p.Read(buf)
		for i := range n {
			s.Write(buf[i : i+1])
			if seen != nil {
				seen(s, p)
			}
		}
		if err != nil {
			break
		}
	}
	return cmd.Wait()
}

// newScreen returns a Screen that also answers two of xterm's sequences with
// which a test looks at the cells: DECRQCRA and XTREPORTSGR. The Screen does
// not know them on purpose: with them any program can read what others have
// written.
func newScreen(cols, rows int, reply func([]byte)) *vt.Screen {
	s := vt.NewScreen(cols, rows, &vt.Options{LineSizes: true, Scrollback: 1000, OnReply: reply})
	s.SetColors(&vt.Colors{Background: 0xffffff})
	s.SetTracer(func(t vt.Trace) {
		if t.Handled || t.Kind != vt.TraceCSI {
			return
		}
		seq := string(bytes.TrimPrefix(t.Raw, []byte("\x1b[")))
		if args, ok := strings.CutSuffix(seq, "*y"); ok {
			a := numbers(args)
			sum := 0
			eachCell(s, a[2:], func(c vt.Cell) {
				if r := c.Rune; r != 0 {
					sum += int(r)
				} else if c.Width > 0 {
					sum += ' '
				}
			})
			reply(fmt.Appendf(nil, "\x1bP%d!~%04X\x1b\\", a[0], sum&0xffff))
		} else if args, ok := strings.CutSuffix(seq, "#|"); ok {
			common, first := map[string]bool{}, true
			var order []string
			eachCell(s, numbers(args), func(c vt.Cell) {
				is := map[string]bool{}
				for _, p := range sgrOf(c.Style) {
					is[p] = true
					if first {
						order = append(order, p)
						common[p] = true
					}
				}
				first = false
				for p := range common {
					common[p] = common[p] && is[p]
				}
			})
			out := []string{"0"}
			for _, p := range order {
				if common[p] {
					out = append(out, p)
				}
			}
			reply([]byte("\x1b[" + strings.Join(out, ";") + "m"))
		}
	})
	return s
}

// numbers reads the six parameters of a sequence about a rectangle; one that
// is missing is 0.
func numbers(args string) []int {
	n := make([]int, 6)
	for i, a := range strings.Split(args, ";") {
		if i < len(n) {
			n[i], _ = strconv.Atoi(a)
		}
	}
	return n
}

// eachCell calls f with the cells of a rectangle: top, left, bottom and right,
// from 1.
func eachCell(s *vt.Screen, r []int, f func(vt.Cell)) {
	cols, rows := s.Size()
	top, left, bottom, right := max(r[0], 1), max(r[1], 1), r[2], r[3]
	if bottom == 0 || bottom > rows {
		bottom = rows
	}
	if right == 0 || right > cols {
		right = cols
	}
	for y := top; y <= bottom; y++ {
		for x := left; x <= right; x++ {
			f(s.Line(y - 1)[x-1])
		}
	}
}

// sgrOf returns the SGR parameters that make st, one string for each setting.
func sgrOf(st vt.Style) []string {
	var out []string
	for _, a := range []struct {
		bit vt.Attr
		p   string
	}{{vt.AttrBold, "1"}, {vt.AttrFaint, "2"}, {vt.AttrItalic, "3"}, {vt.AttrBlink, "5"}, {vt.AttrReverse, "7"},
		{vt.AttrInvisible, "8"}, {vt.AttrStrike, "9"}} {
		if st.Attr&a.bit != 0 {
			out = append(out, a.p)
		}
	}
	switch u := st.Attr.Underline(); u {
	case vt.UnderlineNone:
	case vt.UnderlineDouble:
		out = append(out, "21")
	default:
		out = append(out, "4")
	}
	for i, c := range []vt.Color{st.FG, st.BG} {
		base := 30 + 10*i
		if n, ok := c.Index(); ok {
			switch {
			case n < 8:
				out = append(out, strconv.Itoa(base+int(n)))
			case n < 16:
				out = append(out, strconv.Itoa(base+60+int(n)-8))
			default:
				out = append(out, fmt.Sprintf("%d:5:%d", base+8, n))
			}
		} else if r, g, b, ok := c.RGB(); ok {
			out = append(out, fmt.Sprintf("%d:2::%d:%d:%d", base+8, r, g, b))
		}
	}
	return out
}
