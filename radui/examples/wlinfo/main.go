//go:build linux

// Command wlinfo lists the compositor's globals, outputs and seats, like a
// tiny wayland-info. With -keymap FILE it also saves the keyboard keymap.
//
//	go run ./examples/wlinfo
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"sort"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func main() {
	keymapOut := flag.String("keymap", "", "write the seat's XKB keymap to this file")
	flag.Parse()

	display, err := wayland.Dial()
	if err != nil {
		log.Fatal(err)
	}
	conn := display.Conn()
	defer conn.Close()
	reg, err := display.GetRegistry()
	if err != nil {
		log.Fatal(err)
	}
	if err := conn.Roundtrip(); err != nil {
		log.Fatal(err)
	}

	var names []uint32
	for n := range reg.Globals {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return names[i] < names[j] })
	var outputs []*wayland.Output
	var seats []*wayland.Seat
	for _, n := range names {
		g := reg.Globals[n]
		fmt.Printf("%3d %-45s v%d\n", g.Name, g.Interface, g.Version)
		switch g.Interface {
		case "wl_output":
			o := &wayland.Output{}
			reg.Bind(g, 4, &o.Proxy, o)
			outputs = append(outputs, o)
		case "wl_seat":
			s := &wayland.Seat{}
			reg.Bind(g, 9, &s.Proxy, s)
			seats = append(seats, s)
		}
	}
	if err := conn.Roundtrip(); err != nil {
		log.Fatal(err)
	}
	for _, o := range outputs {
		i := o.Info
		fmt.Printf("output %q %q: %dx%d @ %.2f Hz, scale %d, %dx%d mm, %s %s\n",
			i.Name, i.Description, i.Width, i.Height, float64(i.RefreshMilliHz)/1000, i.Scale,
			i.PhysWidthMM, i.PhysHeightMM, i.Make, i.Model)
	}
	for _, s := range seats {
		fmt.Printf("seat %q: capabilities %#x\n", s.Name, s.Capabilities)
		if s.Capabilities&wayland.SeatKeyboard == 0 {
			continue
		}
		kb, err := s.GetKeyboard()
		if err != nil {
			log.Fatal(err)
		}
		var keymap string
		kb.OnKeymap = func(format uint32, fd int, size uint32) {
			if format != wayland.KeymapXKBv1 {
				return
			}
			if keymap, err = wayland.ReadKeymap(fd, size); err != nil {
				log.Print(err)
			}
		}
		kb.OnRepeatInfo = func(rate, delay int32) { fmt.Printf("  key repeat: %d/s after %d ms\n", rate, delay) }
		if err := conn.Roundtrip(); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("  keymap: %d bytes\n", len(keymap))
		if *keymapOut != "" && keymap != "" {
			if err := os.WriteFile(*keymapOut, []byte(keymap), 0o644); err != nil {
				log.Fatal(err)
			}
		}
	}
}
