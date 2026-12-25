package dirs

import (
	"strings"
)

// Folder is one of the user's well-known folders.
type Folder string

// The well-known folders (XDG user directories on Linux, the standard
// folders on macOS).
const (
	Desktop   Folder = "DESKTOP"
	Documents Folder = "DOCUMENTS"
	Downloads Folder = "DOWNLOAD"
	Music     Folder = "MUSIC"
	Pictures  Folder = "PICTURES"
	Videos    Folder = "VIDEOS"
	Templates Folder = "TEMPLATES"
	Public    Folder = "PUBLICSHARE"
)

// Folders lists the well-known folders. Do not modify it; copy it.
var Folders = []Folder{Desktop, Documents, Downloads, Music, Pictures, Videos, Templates, Public}

// User returns the path of one of the user's folders. On Linux it reads
// user-dirs.dirs from ConfigHome, as xdg-user-dir does; a folder the file
// does not name, or names as the home directory itself (how a disabled
// folder is written), is the home directory, except that the Desktop
// defaults to ~/Desktop. On macOS the folders have fixed names under the
// home directory (Movies for Videos). On Windows, Default's Dirs asks the
// shell, which knows where a folder was moved (by OneDrive's folder
// backup, Group Policy or the user); without that answer the folder is
// taken to be under the home directory. Folders the system has no
// equivalent of (Templates, and Public on Windows) return "".
func (d *Dirs) User(f Folder) string {
	if d.home == "" {
		return ""
	}
	switch d.goos {
	case "darwin":
		return d.fixed(f, "Desktop", "Documents", "Downloads", "Music", "Pictures", "Movies", "", "Public")
	case "windows":
		p := d.fixed(f, "Desktop", "Documents", "Downloads", "Music", "Pictures", "Videos", "", "")
		if p != "" && d.known != nil {
			if k := d.known(f); k != "" {
				return k
			}
		}
		return p
	}
	if p, ok := d.userDirsFile()[f]; ok && p != d.home {
		return p
	}
	if f == Desktop {
		return d.join(d.home, "Desktop")
	}
	return d.home
}

func (d *Dirs) fixed(f Folder, names ...string) string {
	for i, k := range Folders {
		if k == f {
			if names[i] == "" {
				return ""
			}
			return d.join(d.home, names[i])
		}
	}
	return ""
}

func (d *Dirs) userDirsFile() map[Folder]string {
	data, err := d.read(d.join(d.ConfigHome(), "user-dirs.dirs"))
	if err != nil {
		return nil
	}
	return parseUserDirs(string(data), d.home)
}

// parseUserDirs reads the file format: lines of NAME="value" that the shell
// would accept, with comments and blank lines. Only XDG_*_DIR names with a
// quoted value starting with $HOME or an absolute path are taken, as in the
// xdg-user-dirs tools; later lines override earlier ones.
func parseUserDirs(text, home string) map[Folder]string {
	out := map[Folder]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "XDG_") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		name := line[len("XDG_"):eq]
		if !strings.HasSuffix(name, "_DIR") {
			continue
		}
		f := Folder(strings.TrimSuffix(name, "_DIR"))
		if !validName(string(f)) {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		if len(val) < 2 || val[0] != '"' {
			continue
		}
		s, ok := unquote(val[1:], home)
		if !ok || s == "" || s[0] != '/' {
			continue
		}
		out[f] = cleanPath(s)
	}
	return out
}

// unquote reads a double-quoted shell string up to its closing quote,
// expanding $HOME and ${HOME} and the escapes \\ \" \$ \`. Anything after the
// closing quote must be blank or a comment.
func unquote(s, home string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`", s[i+1]) >= 0:
			b.WriteByte(s[i+1])
			i++
		case c == '$' && strings.HasPrefix(s[i:], "${HOME}"):
			b.WriteString(home)
			i += len("${HOME}") - 1
		case c == '$' && strings.HasPrefix(s[i:], "$HOME") && !isIdent(s, i+len("$HOME")):
			b.WriteString(home)
			i += len("$HOME") - 1
		case c == '$':
			return "", false // another variable: not something we can expand
		case c == '"':
			rest := strings.TrimSpace(s[i+1:])
			return b.String(), rest == "" || rest[0] == '#'
		default:
			b.WriteByte(c)
		}
	}
	return "", false // unterminated
}

func cleanPath(p string) string {
	// Like filepath.Clean for slash paths, without importing it for a
	// Windows-aware version: user-dirs.dirs is a Unix file.
	parts := strings.Split(p, "/")
	var out []string
	for _, x := range parts {
		switch x {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, x)
		}
	}
	return "/" + strings.Join(out, "/")
}

func isIdent(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	c := s[i]
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}
