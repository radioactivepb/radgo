// Command zzsr is a throwaway window for checking a screen reader: -mode
// controls shows plain controls, -mode terminal a terminal with a small
// built-in shell, so that what is printed is always the same, -mode probe
// a few controls and -mode native the same as native Win32 ones.
// Not for committing.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/window"
)

// shell answers what is typed: "hello", "many", "slow", "full" and "q".
type shell struct {
	out  chan string
	mu   sync.Mutex
	line string
	rest string
	full bool
	once sync.Once
}

func (s *shell) Read(b []byte) (int, error) {
	if s.rest == "" {
		t, ok := <-s.out
		if !ok {
			return 0, io.EOF
		}
		s.rest = t
	}
	n := copy(b, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

func (s *shell) Close() error { s.once.Do(func() { close(s.out) }); return nil }

func (s *shell) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range string(b) {
		switch {
		case s.full:
			if c == 'q' {
				s.full = false
				s.out <- "\x1b[?1049l"
			}
		case c == '\r':
			s.out <- "\r\n"
			s.command(s.line)
			s.line = ""
		case c == 0x7f || c == 8:
			if s.line != "" {
				s.line = s.line[:len(s.line)-1]
				s.out <- "\b \b"
			}
		case c >= ' ' && c < 0x7f:
			s.line += string(c)
			s.out <- string(c)
		}
	}
	return len(b), nil
}

func (s *shell) command(l string) {
	switch strings.TrimSpace(l) {
	case "hello":
		s.out <- "The answer is forty two.\r\n"
	case "many":
		var b strings.Builder
		for i := 1; i <= 60; i++ {
			fmt.Fprintf(&b, "Line number %d\r\n", i)
		}
		s.out <- b.String()
	case "slow":
		go func() {
			for _, w := range []string{"Building", "Testing", "Finished"} {
				time.Sleep(1500 * time.Millisecond)
				s.out <- w + " the program.\r\n"
			}
			s.out <- "$ "
		}()
		return
	case "full":
		s.full = true
		s.out <- "\x1b[?1049h\x1b[2J\x1b[H" + "Full screen program\r\n\r\nPress q to leave."
		return
	}
	s.out <- "$ "
}

func controls() widget.Widget {
	small := widget.NewRadioGroup(nil)
	fruit := []string{"Apple", "Banana", "Cherry"}
	slider := widget.NewSlider(0, 100, 40, nil)
	slider.Step = 10
	return widget.Column(
		widget.NewButton("Save file", func() {}),
		widget.NewCheckbox("Wrap lines", nil),
		small.NewRadio("Small size"), small.NewRadio("Large size"),
		slider,
		widget.NewTextField("Your name"),
		widget.NewPasswordField("Secret word"),
		widget.NewDropdown([]string{"Red", "Green", "Blue"}, 0, nil),
		widget.Grow(widget.NewList(len(fruit), func(i int) string { return fruit[i] }), 1),
	)
}

// probe is -mode native's window in radgo's widgets: save gets the focus
// at the start, as it has there.
func probe() (w widget.Widget, save *widget.Button) {
	fruit := []string{"Apple", "Banana", "Cherry"}
	save = widget.NewButton("Save file", func() {})
	return widget.Column(
		save,
		widget.NewCheckbox("Wrap lines", nil),
		widget.NewLabel("Secret word"),
		widget.NewPasswordField("Secret word"),
		widget.Grow(widget.NewList(len(fruit), func(i int) string { return fruit[i] }), 1),
	), save
}

func main() {
	mode := flag.String("mode", "terminal", "controls, terminal, probe or native")
	flag.Parse()
	if *mode == "native" {
		if err := runNative(); err != nil {
			log.Fatal(err)
		}
		return
	}
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Reader " + *mode, Width: 700, Height: 480},
	}, func(r *widget.Root) widget.Widget {
		if *mode == "controls" {
			return controls()
		}
		if *mode == "probe" {
			w, save := probe()
			r.Post(save.Focus)
			return w
		}
		v := terminal.NewView(nil)
		s := &shell{out: make(chan string, 1024)}
		s.out <- "$ "
		v.Attach(s)
		r.Post(v.Focus)
		return v
	})
	if err != nil {
		log.Fatal(err)
	}
}
