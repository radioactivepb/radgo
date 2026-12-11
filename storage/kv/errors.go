package kv

import (
	"errors"
	"fmt"
)

// Errors returned by the database, possibly wrapped; test with errors.Is.
var (
	ErrLocked         = errors.New("kv: database is locked: it is already open, in this process or another")
	ErrClosed         = errors.New("kv: database or transaction is closed")
	ErrReadOnly       = errors.New("kv: transaction is read-only")
	ErrKeyTooLarge    = errors.New("kv: key is too large")
	ErrKeyEmpty       = errors.New("kv: key is empty")
	ErrBucketNotFound = errors.New("kv: bucket not found")
	ErrBucketExists   = errors.New("kv: bucket already exists")
	ErrBucketName     = errors.New("kv: bucket name is empty or too long")
	ErrValueTooLarge  = errors.New("kv: value is too large")

	errTruncated = errors.New("truncated cell")
)

// CorruptError reports a database file that is damaged or not a database.
type CorruptError struct{ Msg string }

// Error returns the error message.
func (e *CorruptError) Error() string { return "kv: corrupt database: " + e.Msg }

func corruptf(format string, a ...any) error {
	return &CorruptError{fmt.Sprintf(format, a...)}
}
