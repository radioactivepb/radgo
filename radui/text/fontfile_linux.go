package text

// systemDirs are the folders of packages: the distribution's, seen from
// inside a Flatpak too, and Nix's. /usr/local is the administrator's.
var systemDirs = []string{"/usr/share/", "/run/host/fonts/", "/nix/store/"}
