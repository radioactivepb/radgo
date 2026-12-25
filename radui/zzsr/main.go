// Command zzsr is a throwaway window for checking a screen reader: -mode
// controls shows plain controls, -mode terminal a terminal with a small
// built-in shell, so that what is printed is always the same.
// Not for committing.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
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

func term(r *widget.Root) widget.Widget {
	v := terminal.NewView(nil)
	s := &shell{out: make(chan string, 1024)}
	s.out <- "$ "
	v.Attach(s)
	r.Post(v.Focus)
	return v
}

func main() {
	mode := flag.String("mode", "terminal", "controls or terminal")
	flag.Parse()
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Reader " + *mode, Width: 700, Height: 480},
	}, func(r *widget.Root) widget.Widget {
		if *mode == "controls" {
			return controls()
		}
		// Trace only: a file asks for a second window of this process.
		go func() {
			for {
				time.Sleep(200 * time.Millisecond)
				if _, err := os.Stat("newwin.flag"); err == nil {
					r.Post(func() {
						_, err := r.App().OpenWindow(window.Options{Title: "Reader second", Width: 700, Height: 480}, term)
						if err != nil {
							log.Print(err)
						}
					})
					return
				}
			}
		}()
		return term(r)
	})
	if err != nil {
		log.Fatal(err)
	}
}
