package privilege

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// ResetEnv replaces the environment and the working folder of a process
// with administrator rights (SR0 B2). In admin approval mode it gets the
// user's own environment, HKCU\Environment included, which the user's
// other programs can write; so nothing of it is kept. The working folder is
// System32.
func ResetEnv() error {
	win, err := win32.GetSystemWindowsDirectory()
	if err != nil {
		return fmt.Errorf("Windows folder: %w", err)
	}
	sys32 := win + `\System32`
	os.Clearenv()
	for _, kv := range [][2]string{{"SystemRoot", win}, {"windir", win}, {"PATH", sys32 + ";" + win}, {"TEMP", win + `\Temp`}, {"TMP", win + `\Temp`}} {
		if err := os.Setenv(kv[0], kv[1]); err != nil {
			return err
		}
	}
	return os.Chdir(sys32)
}
