//go:build !darwin

package assoc

// Receiver collects URLs and files macOS sends as Apple events. On other
// systems they arrive as command-line arguments (see Targets), and the
// Receiver never has any.
type Receiver struct{}

// NewReceiver returns a Receiver.
func NewReceiver() (*Receiver, error) { return &Receiver{}, nil }

// Poll returns nothing outside macOS.
func (*Receiver) Poll() (urls, files []string) { return nil, nil }

// Close does nothing outside macOS.
func (*Receiver) Close() error { return nil }
