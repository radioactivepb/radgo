package serial

// Ports lists the serial ports on this machine, sorted by name, in the form
// Open accepts. A port in the list may still be busy or need permission to
// open. An empty list with a nil error means none were found.
func Ports() ([]string, error) { return ports() }
