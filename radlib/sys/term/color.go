package term

import (
	"os"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/terminfo"
)

// ColorLevel is how many colours a terminal shows, from none to 24-bit.
// Levels are ordered: a terminal at one level shows every lower one.
type ColorLevel int

// Colour levels.
const (
	// ColorNone: write no colour or other SGR sequences.
	ColorNone ColorLevel = iota
	// Color16: the 8 ANSI colours (SGR 30-37 and 40-47) and, on most
	// terminals, their bright forms (SGR 90-97 and 100-107).
	Color16
	// Color256: the xterm 256-colour palette (SGR 38;5;n and 48;5;n).
	Color256
	// ColorTrue: 24-bit colour (SGR 38;2;r;g;b and 48;2;r;g;b).
	ColorTrue
)

// String returns "none", "16", "256" or "truecolor".
func (l ColorLevel) String() string {
	switch l {
	case ColorNone:
		return "none"
	case Color16:
		return "16"
	case Color256:
		return "256"
	case ColorTrue:
		return "truecolor"
	}
	return "ColorLevel(" + strconv.Itoa(int(l)) + ")"
}

// DetectColor returns how many colours a program may write to f, from f
// and the environment, in this order:
//
//  1. NO_COLOR set to anything but "" gives ColorNone (no-color.org).
//  2. FORCE_COLOR set to "0" or "false" gives ColorNone. FORCE_COLOR set
//     to "1", "true" or anything else not empty, or CLICOLOR_FORCE set to
//     anything but "" or "0", gives at least Color16 even when f is not
//     a terminal or TERM is "dumb"; FORCE_COLOR "2" and "3" give at least
//     Color256 and ColorTrue.
//  3. Otherwise, if f is not a terminal, ColorNone.
//  4. A Windows console gives ColorTrue when VT processing is on (call
//     EnableVT first) and ColorNone when it is off.
//  5. TERM "dumb" gives ColorNone, whatever COLORTERM says.
//  6. COLORTERM "truecolor" or "24bit" gives ColorTrue.
//     Otherwise TERM unset gives ColorNone.
//  7. The terminfo entry for TERM (terminfo.Lookup) decides: the RGB or
//     Tc extended capability or colors of 2^24 or more give ColorTrue,
//     colors of 256 or more Color256, of 8 or more Color16, fewer or
//     none ColorNone.
//  8. With no entry, a TERM holding "256color" gives Color256, one ending
//     in "-direct" ColorTrue, and any other Color16.
//
// A forced level from step 2 is a floor: the result is the larger of it
// and what steps 4 to 8 give. A program with a --color=always or never
// option skips DetectColor when the option is given.
func DetectColor(f *os.File) ColorLevel {
	console := func() (ColorLevel, bool) { return ColorNone, false }
	if f != nil {
		console = func() (ColorLevel, bool) { return consoleColor(f) }
	}
	return detectColor(IsTerminal(f), console, os.Getenv, terminfo.Lookup)
}

func detectColor(isTerm bool, console func() (ColorLevel, bool), getenv func(string) string, lookup func(string) (*terminfo.Entry, error)) ColorLevel {
	if getenv("NO_COLOR") != "" {
		return ColorNone
	}
	floor, forced := ColorNone, false
	switch v := getenv("FORCE_COLOR"); v {
	case "":
	case "0", "false":
		return ColorNone
	case "2":
		floor, forced = Color256, true
	case "3":
		floor, forced = ColorTrue, true
	default:
		floor, forced = Color16, true
	}
	if v := getenv("CLICOLOR_FORCE"); !forced && v != "" && v != "0" {
		floor, forced = Color16, true
	}
	if !isTerm && !forced {
		return ColorNone
	}
	if l, ok := console(); ok {
		return max(l, floor)
	}
	return max(termColor(getenv, lookup), floor)
}

// termColor is steps 5 to 8 of DetectColor.
func termColor(getenv func(string) string, lookup func(string) (*terminfo.Entry, error)) ColorLevel {
	name := getenv("TERM")
	if name == "dumb" {
		return ColorNone
	}
	switch strings.ToLower(getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return ColorTrue
	}
	if name == "" {
		return ColorNone
	}
	if e, err := lookup(name); err == nil {
		if e.ExtBools["RGB"] || e.ExtBools["Tc"] {
			return ColorTrue
		}
		n := int32(terminfo.NumAbsent)
		if len(e.Nums) > terminfo.NumMaxColors {
			n = e.Nums[terminfo.NumMaxColors]
		}
		switch {
		case n >= 1<<24:
			return ColorTrue
		case n >= 256:
			return Color256
		case n >= 8:
			return Color16
		}
		return ColorNone
	}
	switch {
	case strings.Contains(name, "256color"):
		return Color256
	case strings.HasSuffix(name, "-direct"):
		return ColorTrue
	}
	return Color16
}
