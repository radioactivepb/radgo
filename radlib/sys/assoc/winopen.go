package assoc

// What Open passes to the Windows shell, kept free of shell calls so that
// it is tested on every system (windows.go makes the call).

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// winOpenTarget returns target as the shell is to get it. The shell puts
// a URL into the handler's command line ("app.exe" "%1") as it is, so a
// quote, a space, or a backslash before the closing quote would change
// how the handler splits that line into arguments. They are
// percent-encoded, as a browser does before it starts a handler. Where
// percent-encoding has no such meaning (a path, a file: URL, which has
// forms that are not decoded, and the shell's own shell: names) a quote
// is refused: no file name holds one.
func winOpenTarget(target string) (string, error) {
	if target == "" || strings.ContainsFunc(target, func(r rune) bool { return r < ' ' }) {
		return "", errors.New("assoc: open: invalid target")
	}
	scheme, rest, ok := strings.Cut(target, ":")
	if !ok || len(scheme) < 2 || checkScheme(scheme) != nil ||
		strings.EqualFold(scheme, "file") || strings.EqualFold(scheme, "shell") {
		if strings.Contains(target, `"`) {
			return "", errors.New("assoc: open: target holds a quote")
		}
		return target, nil
	}
	body := strings.TrimRight(rest, `\`)
	return scheme + ":" + strings.NewReplacer(`"`, "%22", " ", "%20", "\x7f", "%7F").Replace(body) +
		strings.Repeat("%5C", len(rest)-len(body)), nil
}

// winProgramExts are the extensions the shell tries, in this order, for a
// path in which it finds no extension.
var winProgramExts = []string{".pif", ".com", ".exe", ".bat", ".lnk", ".cmd"}

// winNoExt reports whether the shell finds no extension in path: the last
// part has none, or one that holds a space.
func winNoExt(path string) bool {
	base := path[strings.LastIndexAny(path, `\/:`)+1:]
	i := strings.LastIndexByte(base, '.')
	return base != "" && (i < 0 || i == len(base)-1 || strings.Contains(base[i:], " "))
}

// winLooseFileURL is the path the shell reads from forms of a file: URL
// that net/url refuses or splits in another way: file://C:\dir\x,
// file:C:\dir\x, file:///C|/x, and a "%" that starts no escape. rest is what
// follows "file:". A URL that names a server gives a UNC path.
func winLooseFileURL(rest string) string {
	rest, _, _ = strings.Cut(strings.ReplaceAll(rest, "/", `\`), "#")
	p := strings.TrimLeft(rest, `\`)
	if len(p) >= 2 && isLetter(p[0]) && (p[1] == ':' || p[1] == '|') {
		p = p[:1] + ":" + p[2:]
	} else if len(rest)-len(p) == 2 {
		p = rest
	}
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '%' && i+2 < len(p) {
			if s, err := url.PathUnescape(p[i : i+3]); err == nil {
				b.WriteString(s)
				i += 2
				continue
			}
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

// winCheckSibling refuses a file for which the shell would start a program
// beside it: "report" with a "report.exe" in the same folder. A folder
// gets a "\" at its end, which leaves the shell nothing to add. A target
// that does not exist stays as it is, as "notepad" is a program's name,
// unless it ends in a space or dot: Windows drops those when it looks for
// the file, and the shell does not. stat reports what is at a path.
func winCheckSibling(target string, stat func(string) (exists, dir bool)) (string, error) {
	path := target
	if len(target) > 5 && strings.EqualFold(target[:5], "file:") {
		path = winLooseFileURL(target[5:])
		if u, err := url.Parse(target); err == nil && u.Opaque == "" {
			if p, _ := fileURLPath(u, "windows"); !strings.HasPrefix(p, `\\`) && !strings.Contains(p, "|") {
				path = p
			}
		}
	}
	if !winNoExt(path) {
		return target, nil
	}
	exists, dir := stat(path)
	if !exists && !strings.HasSuffix(path, " ") && !strings.HasSuffix(path, ".") {
		return target, nil
	}
	for _, e := range winProgramExts {
		if prog, isDir := stat(path + e); prog && !isDir {
			if dir {
				return path + `\`, nil
			}
			return "", fmt.Errorf("assoc: open %s: Windows would start %s instead", target, path+e)
		}
	}
	return target, nil
}
