// Command vtsuite runs the public test suites for terminals against a
// text/vt Screen, and compares with the results that are kept in testdata.
//
// The directory testdata has a file for each suite with the tests that a
// Screen does not pass, or shows otherwise than xterm or kitty, below the
// reason for it: "on purpose", "not supported", or a limit of this tool.
// vtsuite says which tests are no longer as written there, and ends with
// status 1 if there are any. A test that should pass has to be put right; one
// that can't has to go into the file with its reason.
//
// The suites are not part of the repository, and neither is what they
// write: they have licences of their own. Nothing here runs in CI. To run
// them on Linux or macOS (kitty and vttest play recordings, which works
// everywhere):
//
// # esctest
//
//	git clone https://github.com/ThomasDickey/esctest2
//	vtsuite esctest esctest2
//
// It needs python3 and takes some minutes.
//
// # vttest
//
// vttest only shows pages for a person to look at. So a real xterm shows the
// same pages, and says what is on them: first vtsuite walks through the menus
// of the program and writes the pages, then record_xterm.py plays them in an
// xterm, then vtsuite plays them to a Screen.
//
//	vtsuite pages vttest/vttest pages.json
//	xterm -geometry 80x24 -xrm '*allowWindowOps: true' -xrm '*checksumExtension: 23' \
//	      -xrm '*decTerminalID: 520' -xrm '*boldColors: false' \
//	      -e python3 record_xterm.py pages.json xterm.json
//	vtsuite vttest xterm.json
//
// # kitty
//
// kitty's tests call its screen from Python. record_kitty.py runs them in
// kitty's own Python and writes what they did and what kitty showed.
//
//	kitty +launch record_kitty.py kitty-source kitty.json
//	vtsuite kitty kitty.json
package main
