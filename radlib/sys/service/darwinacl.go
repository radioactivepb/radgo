package service

import (
	"fmt"
	"strings"
)

// darwinACLWrite are the macOS ACL rights that change a file or folder,
// or what a folder holds.
var darwinACLWrite = map[string]bool{
	"write": true, "append": true, "delete": true, "delete_child": true,
	"add_file": true, "add_subdirectory": true, "writeattr": true,
	"writeextattr": true, "writesecurity": true, "chown": true,
}

// aclLinesSafe checks the output of macOS "ls -lde": an entry line is
// " N: <principal> [inherited] allow|deny <right>,<right>,...". It returns
// an error wrapping ErrUnsafeExec for an allow entry that gives a change
// right to anyone but root (and the admin group when allowAdmin), and for
// an entry line it cannot read. Deny entries and entries that only pass
// to new children (only_inherit) are ignored. Other lines name the items.
func aclLinesSafe(out string, allowAdmin bool) error {
	item := ""
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimLeft(l, " ")
		i := strings.Index(t, ": ")
		if !strings.HasPrefix(l, " ") || i <= 0 || strings.Trim(t[:i], "0123456789") != "" {
			if l != "" {
				item = l
			}
			continue
		}
		f := strings.Fields(t[i+2:])
		k := 1
		if k < len(f) && f[k] == "inherited" {
			k++
		}
		if k+1 >= len(f) || (f[k] != "allow" && f[k] != "deny") {
			return fmt.Errorf("%w: cannot read the access control entry %q (%s)", ErrUnsafeExec, t, item)
		}
		if f[k] == "deny" {
			continue
		}
		rights := strings.Split(strings.Join(f[k+1:], ""), ",")
		write, onlyInherit := "", false
		for _, r := range rights {
			if r == "only_inherit" {
				onlyInherit = true
			}
			if darwinACLWrite[r] && write == "" {
				write = r
			}
		}
		if write == "" || onlyInherit {
			continue
		}
		switch f[0] {
		case "user:root":
			continue
		case "group:admin":
			if allowAdmin {
				continue
			}
		}
		return fmt.Errorf("%w: an access control entry gives %s the %s right (%s)", ErrUnsafeExec, f[0], write, item)
	}
	return nil
}
