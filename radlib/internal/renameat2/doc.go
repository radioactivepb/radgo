// Package renameat2 calls Linux's renameat2 with RENAME_NOREPLACE, the
// rename that never replaces what is at the destination. sys/atomicfile
// and sys/trash share it. On other systems the package is empty.
package renameat2
