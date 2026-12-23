package service

import (
	"errors"
	"testing"
)

func TestACLLinesSafe(t *testing.T) {
	const head = "drwxr-xr-x+ 4 root  wheel  128 Jan  1 00:00 /Library/App\n"
	for _, c := range []struct {
		out        string
		allowAdmin bool
		ok         bool
	}{
		{"", false, true},
		{"drwxr-xr-x  4 root  wheel  128 Jan  1 00:00 /Library\n", false, true},
		{head + " 0: group:everyone deny delete\n", false, true},
		{head + " 0: group:everyone inherited deny delete,delete_child\n", false, true},
		{head + " 0: group:staff allow list,search,readattr,readextattr,readsecurity\n", false, true},
		{head + " 0: user:root allow write,delete\n", false, true},
		{head + " 0: group:admin allow add_file\n", true, true},
		{head + " 0: group:staff allow write,only_inherit,file_inherit\n", false, true},
		{head + " 0: group:admin allow add_file\n", false, false},
		{head + " 0: group:wheel allow write\n", false, false},
		{head + " 0: group:staff allow list,add_file,search\n", false, false},
		{head + " 0: user:alice inherited allow write\n", false, false},
		{head + " 0: group:everyone deny delete\n 1: user:alice allow chown\n", false, false},
		{head + " 0: user:FFFFEEEE-DDDD-CCCC-BBBB-AAAA00000064 allow writesecurity\n", false, false},
		{head + " 0: user:alice allow write,file_inherit\n", false, false},
		{head + " 0: user:alice maybe write\n", false, false},
		{head + " 0: user:alice allow\n", false, false},
		{head + " 0: user:alice\n", false, false},
	} {
		err := aclLinesSafe(c.out, c.allowAdmin)
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrUnsafeExec)) {
			t.Errorf("aclLinesSafe(%q, %v) = %v", c.out, c.allowAdmin, err)
		}
	}
}
