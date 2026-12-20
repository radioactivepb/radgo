package fileop

// syncDir does nothing on Windows: a folder cannot be opened for
// FlushFileBuffers without backup privileges, and NTFS journals
// metadata changes.
func syncDir(string) error { return nil }
