// Package msix answers what a desktop program needs to know about
// Windows' packaged (MSIX, Store) apps: whether it runs inside one,
// whether its writes to AppData go somewhere else, and whether a given
// package is installed and by which command it can be started.
//
//	// A setting written here would be seen only inside the package.
//	if redirected, err := msix.AppDataRedirected(); err == nil && redirected {
//		log.Print("start this program from the Start menu, not from another app")
//	}
//
//	p, found, err := msix.FindPackage("Microsoft.WindowsTerminal_8wekyb3d8bbwe")
//	if err == nil && found && len(p.Aliases) > 0 {
//		err = exec.Command(p.Aliases[0]).Start()
//	}
//
// A program in a package has its new files under AppData written to the
// package's own folder. A program that a packaged app starts can inherit
// that although it has no package identity itself, so PackageIdentity
// alone does not tell; AppDataRedirected writes a file and looks where it
// went.
//
// A package is started through its execution aliases, small files under
// %LOCALAPPDATA%\Microsoft\WindowsApps that start it with arguments. An
// app without one, or whose aliases are all turned off, can only be
// started through the shell, without arguments, which this package does
// not do.
//
// All functions are safe for concurrent use. Outside Windows,
// PackageIdentity reports no package and the others return an error
// matching errors.ErrUnsupported.
//
// # Status
//
// Experimental: new in 0.7.
package msix

import (
	"fmt"
	"strings"
)

// Package is an installed packaged app.
type Package struct {
	// Family is the package family name, "Name_publisherid".
	Family string
	// Aliases are the full paths of the package's execution aliases that
	// are turned on, sorted by name; empty when there are none. They are
	// the files Windows keeps for them; that one turned off in Settings has
	// none has not been checked.
	Aliases []string
}

// PackageIdentity returns the family name of the package this program runs
// in; ok is false when it runs in none, and always outside Windows.
//
// A program started by a packaged app may have no identity and still have
// its writes redirected: see AppDataRedirected.
func PackageIdentity() (family string, ok bool) {
	return packageIdentity()
}

// AppDataRedirected reports whether what this program writes under AppData
// goes to a package's own folder instead. It finds out by writing a file
// under %LOCALAPPDATA%, asking where the file is and removing it, and
// remembers the answer for the life of the process. Outside Windows it
// returns an error matching errors.ErrUnsupported.
//
// Only files that are new are redirected: one that was there before the
// package keeps its place.
func AppDataRedirected() (bool, error) {
	return appDataRedirected()
}

// FindPackage looks for the package of the family name family
// ("Name_publisherid") among those installed for the user. found is true
// for an installed package even when it has no alias to start it by. It
// returns an error for a family that cannot be a family name, and one
// matching errors.ErrUnsupported outside Windows.
func FindPackage(family string) (p Package, found bool, err error) {
	if !validFamily(family) {
		return Package{}, false, fmt.Errorf("msix: %q is not a package family name", family)
	}
	return findPackage(family)
}

// inPackageCache reports a path under Packages\<family>\LocalCache, where
// Windows puts what a packaged app writes to AppData.
func inPackageCache(path string) bool {
	parts := strings.Split(strings.ToLower(path), `\`)
	for i := 0; i+2 < len(parts); i++ {
		if parts[i] == "packages" && parts[i+2] == "localcache" {
			return true
		}
	}
	return false
}

// validFamily reports whether family can be a package family name: a name
// and a publisher's ID, joined by one '_', and nothing a path would read.
func validFamily(family string) bool {
	name, id, ok := strings.Cut(family, "_")
	if !ok || name == "" || id == "" {
		return false
	}
	for _, c := range name + id {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return name != "." && name != ".."
}
