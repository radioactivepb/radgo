package appimage

import (
	"os"
	"os/user"
	"path"
	"strconv"
	"strings"
)

// CleanEnviron returns a copy of env without what the AppImage runtime
// put there for this program; see sys/proc.CleanEnviron.
func CleanEnviron(env []string) []string {
	return real.clean(env, accountHome)
}

// accountHome returns the home folder the user database names, which
// does not depend on $HOME.
func accountHome() (string, error) {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// clean is CleanEnviron. What the runtime sets is taken from its source
// (AppImage/type2-runtime, src/runtime/runtime.c, and AppImageKit's
// older src/runtime.c): APPIMAGE, ARGV0 and APPDIR always; OWD only when
// it mounts the image, not when it unpacks it; and HOME and
// XDG_CONFIG_HOME when the folders <image>.home and <image>.config
// exist.
func (s sys) clean(env []string, home func() (string, error)) []string {
	// Never nil: exec.Cmd.Env nil would hand on everything.
	out := make([]string, 0, len(env))
	// inside without ok is still this program's own AppImage, whose file
	// has been moved or deleted since.
	if _, inside, _ := s.path(); !inside {
		return append(out, env...)
	}
	img := s.getenv("APPIMAGE")
	names := []string{"APPIMAGE", "APPDIR", "ARGV0"}
	if !unpackedByName(path.Clean(s.getenv("APPDIR"))) {
		names = append(names, "OWD")
	}
	// The whole entries to leave out: a value the caller set to something
	// else for the program to start stays.
	drop := map[string]bool{"XDG_CONFIG_HOME=" + img + ".config": true}
	for _, k := range names {
		if v := s.getenv(k); v != "" {
			drop[k+"="+v] = true
		}
	}
	for _, e := range env {
		if drop[e] {
			continue
		}
		if e == "HOME="+img+".home" {
			// The runtime keeps no record of the $HOME it replaced.
			if h, err := home(); err == nil && h != "" {
				e = "HOME=" + h
			}
		}
		out = append(out, e)
	}
	return out
}

// unpackedByName reports whether the innermost folder of dir that the
// runtime named is one it unpacked into, not one it mounted on.
func unpackedByName(dir string) bool {
	for ; dir != "/" && dir != "."; dir = path.Dir(dir) {
		b := path.Base(dir)
		if strings.HasPrefix(b, ".mount_") {
			return false
		}
		if strings.HasPrefix(b, "appimage_extracted_") {
			return true
		}
	}
	return false
}
