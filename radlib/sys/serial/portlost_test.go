package serial

// portCalls are the methods, besides Read, Write and Drain, that ask the
// system for something and so can find that the port is lost.
func portCalls(p *Port) map[string]func() error {
	return map[string]func() error{
		"SetOptions":        func() error { return p.SetOptions(nil) },
		"ResetInputBuffer":  p.ResetInputBuffer,
		"ResetOutputBuffer": p.ResetOutputBuffer,
		"SetDTR":            func() error { return p.SetDTR(true) },
		"SetRTS":            func() error { return p.SetRTS(false) },
		"ModemStatus":       func() error { _, err := p.ModemStatus(); return err },
		"Break":             func() error { return p.Break(0) },
	}
}
