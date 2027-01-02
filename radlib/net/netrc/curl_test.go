package netrc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The netrc files and the expected credentials below are those of curl
// 8.23.0's tests (tests/data/testNNN and tests/unit/unit1304.c), with
// %HOSTIP read as 127.0.0.1. curl is Copyright (c) 1996 - 2026, Daniel
// Stenberg and many contributors, and its licence (the curl licence, MIT
// style) lets them be copied with this notice.
//
// Left out: the cases that need a user name picked in advance (131, 380,
// 682, 683, 685, and unit1304's look-ups by login), which this package
// has no call for, and those about URL or command-line credentials,
// redirects, proxies and protocols, which are not the file format's.
func TestCurlCases(t *testing.T) {
	const ip = "127.0.0.1"
	const two = "# the following two lines were created while testing curl\n" +
		"machine 127.0.0.1 login user1 password passwd1\n" +
		"machine 127.0.0.1 login user2 password passwd2\n"
	const unit1304 = "machine example.com login admin password passwd\n" +
		"machine curl.example.com login none password none\n"
	accounts := "\nmachine github.com\npassword weird\npassword firstone\nlogin daniel\n\n" +
		"machine github.com\n\nmachine github.com\nlogin debbie\n\n" +
		"machine github.com\npassword weird\npassword \"second\\r\"\nlogin debbie\n\n"
	cases := []struct {
		test, data, host string
		login, password  string
		ok               bool
	}{
		{"130", "# comment\n# machine 127.0.0.1 login user1 password commented\n" +
			"machine 127.0.0.1 login user1 password passwd1\nmachine 127.0.0.1 login user2 password passwd2\n" +
			"default login userdef password passwddef\n", ip, "user1", "passwd1", true},
		{"133", two, ip, "user1", "passwd1", true},
		{"257 first", "machine supersite.com login user1 password passwd1\nmachine anotherone.com login user2 password passwd2\n", "supersite.com", "user1", "passwd1", true},
		{"257 second", "machine supersite.com login user1 password passwd1\nmachine anotherone.com login user2 password passwd2\n", "anotherone.com", "user2", "passwd2", true},
		// curl asks for the user debbie; without one the first entry wins.
		{"478", accounts, "github.com", "daniel", "firstone", true},
		{"479 machine", "\nmachine a.com\n  login alice\n  password alicespassword\n\ndefault\n  login bob\n\n", "a.com", "alice", "alicespassword", true},
		{"479 default", "\nmachine a.com\n  login alice\n  password alicespassword\n\ndefault\n  login bob\n\n", "b.com", "bob", "", true},
		{"480", "machine 127.0.0.1\n  login alice\n  password \"password\\r\\ncommand\"\n", ip, "alice", "password\r\ncommand", true},
		{"486 machine", "\nmachine a.com\n  login alice\n  password alicespassword\n\ndefault\n\n", "a.com", "alice", "alicespassword", true},
		{"486 default", "\nmachine a.com\n  login alice\n  password alicespassword\n\ndefault\n\n", "b.com", "", "", false},
		{"494", "\nmacdef testmacro\n\tbin\n\tcd default\n\tcd login\n\tput login.bin\n\tcd ..\n\tcd password\n\tput password.bin\n\tquit\n\n" +
			"machine 127.0.0.1 login user1 password passwd1\n", ip, "user1", "passwd1", true},
		{"679", `machine 127.0.0.1 login "user one" password "with spaces and \"\n\r\t\a"` + "\n", ip, "user one", "with spaces and \"\n\r\ta", true},
		{"680", `machine 127.0.0.1 login user1 password "with spaces and \"\n\r\t\a` + "\n", ip, "", "", false},
		{"684", "machine 127.0.0.1 password 5up3r53cr37\n", ip, "", "5up3r53cr37", true},
		{"744", "machine foo.host login foo password baaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaar", "foo.host",
			"foo", "baaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaar", true},
		{"792", "machine 127.0.0.1 login username password\x00 hello\n", ip, "username", "", true},
		{"793", "machine 127.0.0.1 login username \"password\"\x00 hello\n", ip, "username", "", true},
		// The login curl sends here, "anonymous", is FTP's own default.
		{"1599", "default\t passwor\x10dlogin anonymou\\ ' password login anonymous\t   passwor\x10d.'macdef\n", ip, "", "login", true},
		{"1672", "\nmacdef testmacro\n\tbin\n\tcd \"broken quote\n\tput password.bin\n\tquit\n\nmachine 127.0.0.1 login user1 password passwd1\n", ip, "user1", "passwd1", true},
		{"2005", "machine 127.0.0.1\npassword 5up3r53cr37\n\nmachine example.com\n", ip, "", "5up3r53cr37", true},
		{"2039", "# the following two lines were created while testing curl\ndefault login userdef password passwddef\n" +
			"machine 127.0.0.1 login user1 password passwd1\nmachine 127.0.0.1 login user2 password passwd2\n", ip, "userdef", "passwddef", true},
		{"2309", "\nmachine github.com\n\nlogin daniel\npassword $y$j9T$WUVjiVvDbRAWafDLs6cab1$01NX.oaZKf5lw8MR2Nk9Yaxv4CqbE0IaDF.GpGxPul1\n", "github.com",
			"daniel", "$y$j9T$WUVjiVvDbRAWafDLs6cab1$01NX.oaZKf5lw8MR2Nk9Yaxv4CqbE0IaDF.GpGxPul1", true},
		{"2429", "# only a comment line", ip, "", "", false},
		{"1304 first", unit1304, "example.com", "admin", "passwd", true},
		{"1304 second", unit1304, "curl.example.com", "none", "none", true},
		{"1304 no host", unit1304, "test.example.com", "", "", false},
		{"1304 empty 1", `default login ""`, "example.com", "", "", true},
		{"1304 empty 2", `default password ""`, "example.com", "", "", true},
		{"1304 empty 3", `default login "" password secret`, "example.com", "", "secret", true},
		{"1304 empty 4", `default password "" login admin`, "example.com", "admin", "", true},
		{"1304 empty 5", `default login "" password ""`, "example.com", "", "", true},
		{"1304 empty 6", `machine "" login ignored password ignored`, "example.com", "", "", false},
		{"1304 empty 7", `machine "" login ignored password ignored` + "\nmachine example.com login admin password passwd", "example.com", "admin", "passwd", true},
		{"1304 empty 8", `machine example.com login "" password ""`, "example.com", "", "", true},
	}
	for _, c := range cases {
		e, ok, err := Find([]byte(c.data), c.host)
		if err != nil && (c.ok || !errors.Is(err, ErrSyntax)) || ok != c.ok || e.Login != c.login || e.Password != c.password {
			t.Errorf("curl %s: Find(%q, %q) = %q %q %v, want %q %q %v",
				c.test, c.data, c.host, e.Login, e.Password, ok, c.login, c.password, c.ok)
		}
	}
}

// Rules of curl 8.23.0's parser (lib/netrc.c) that its tests do not reach,
// and the two of "#" that the package documentation states.
func TestCurlRules(t *testing.T) {
	cases := []struct {
		name, data      string
		login, password string
		ok              bool
	}{
		{"keywords in any case", "MACHINE h LOGIN a PassWord p", "a", "p", true},
		{"quoted keyword is not one", `machine h login a "password" p`, "a", "", true},
		{"quoted machine is not one", `"machine" h login a`, "", "", false},
		{"an entry with nothing is skipped", "machine h\nmachine h login a password p", "a", "p", true},
		{"an account is not enough", "machine h account q\nmachine h login a", "a", "", true},
		{"a keyword without a value", "machine h login", "", "", false},
		{"macdef ends the entry", "machine h login a\nmacdef m\n cmd\n\npassword p\n", "a", "", true},
		{"macdef without a name", "macdef\nmachine h login a password p\n\nmachine h login b\n", "b", "", true},
		{"a line of blanks ends a macro", "macdef m\n cmd\n \t \nmachine h login a\n", "a", "", true},
		{"a comment line does not end a macro", "macdef m\n#\nmachine h login evil\n\nmachine h login a\n", "a", "", true},
		{"a value may start with #", "machine h login #a password #p", "#a", "#p", true},
		{"a comment where a keyword may stand", "machine h login a password p # password evil\n", "a", "p", true},
		{"an unterminated quote after the entry", "machine h login a\nmachine b password \"x\n", "a", "", true},
		{"an unterminated quote before the entry", "machine b password \"x\nmachine h login a\n", "", "", false},
		{"a default before the machine", "default login d\nmachine h login a", "d", "", true},
		// ſ (U+017F) folds to s in Unicode: it is another host name.
		{"ASCII case only", "machine ſ.example login a", "", "", false},
	}
	for _, c := range cases {
		host := "h"
		if c.name == "ASCII case only" {
			host = "s.example"
		}
		e, ok, err := Find([]byte(c.data), host)
		if err != nil && (c.ok || !errors.Is(err, ErrSyntax)) || ok != c.ok || e.Login != c.login || e.Password != c.password {
			t.Errorf("%s: Find(%q) = %q %q %v, want %q %q %v", c.name, c.data, e.Login, e.Password, ok, c.login, c.password, c.ok)
		}
	}
}

func TestLookupSyntax(t *testing.T) {
	p := filepath.Join(t.TempDir(), "netrc")
	if err := os.WriteFile(p, []byte("machine h login a password \"open\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, ok, err := Lookup("h", &Options{Path: p})
	if !errors.Is(err, ErrSyntax) || ok || e != (Entry{}) {
		t.Errorf("Lookup = %+v %v %v, want ErrSyntax", e, ok, err)
	}
}
