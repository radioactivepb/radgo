package notify

import (
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

// This file holds the decisions behind Options.StartOnClick, with no
// Windows calls, so they are tested on every system.

// ActivationArg is the first argument Windows gives the program when a
// click on one of its notifications starts it (Options.StartOnClick).
// COM adds "-Embedding" after it. See IsActivation.
//
// Experimental: goes with Options.StartOnClick; the argument may change.
const ActivationArg = "--radlib-notification"

// IsActivation reports whether args (os.Args) are those of a program that
// a click on a notification started (Options.StartOnClick). Check it
// before parsing flags: the click itself then arrives in Events. Only Windows
// starts programs this way, but IsActivation looks at args alone, on every
// system.
//
// Experimental: goes with Options.StartOnClick.
func IsActivation(args []string) bool {
	return len(args) > 1 && args[1] == ActivationArg
}

const (
	// classKey is where New registers the activator, under
	// HKEY_CURRENT_USER.
	classKey = `Software\Classes\CLSID\`

	// activatorGroup is the toasts' group with StartOnClick: the same in
	// every run, so a later run can replace and withdraw them.
	activatorGroup = "radlib"

	// maxActivationArgs bounds the arguments read from a click, in
	// UTF-16 units. A toast's whole document is at most 5 KB.
	maxActivationArgs = 8 << 10
)

// activatorCLSID is the COM class of the app's activator. It is computed
// from the app ID, so nothing has to be stored to find it again: a
// version 8 UUID over a hash of the ID.
func activatorCLSID(appID string) wincom.GUID {
	h := sha256.Sum256([]byte("radlib/sys/notify activator\x00" + appID))
	g := wincom.GUID{
		Data1: uint32(h[0])<<24 | uint32(h[1])<<16 | uint32(h[2])<<8 | uint32(h[3]),
		Data2: uint16(h[4])<<8 | uint16(h[5]),
		Data3: uint16(h[6]&0x0F|0x80)<<8 | uint16(h[7]),
	}
	copy(g.Data4[:], h[8:16])
	g.Data4[0] = g.Data4[0]&0x3F | 0x80
	return g
}

// activationCommand is the command line Windows starts exe with. A
// Windows path never holds a quote.
func activationCommand(exe string) string { return `"` + exe + `" ` + ActivationArg }

// temporaryProgram reports whether exe will be gone soon, so that Windows
// must not be told to start it later: it is in the temporary folder tmp
// (go test, or a program opened inside a zip file) or in a go-build
// folder (go run).
func temporaryProgram(exe, tmp string) bool {
	low := func(p string) string {
		return strings.ToLower(strings.ReplaceAll(filepath.Clean(p), `\`, "/"))
	}
	e := low(exe)
	if tmp != "" && strings.HasPrefix(e, strings.TrimSuffix(low(tmp), "/")+"/") {
		return true
	}
	return slices.ContainsFunc(strings.Split(e, "/"), func(c string) bool {
		return strings.HasPrefix(c, "go-build")
	})
}
