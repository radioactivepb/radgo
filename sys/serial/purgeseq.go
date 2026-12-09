package serial

// The Windows backend counts output purges seqlock-style: the count goes
// up once before PurgeComm and once after, so it is odd while a purge is
// running. A Write takes the count before WriteFile (before) and again
// when its WriteFile was aborted (after).

// purgedDuring reports whether a purge may have aborted the Write: one
// was running when the Write began (before is odd), or one started or
// ended since (the count changed).
func purgedDuring(before, after uint64) bool {
	return before%2 == 1 || after != before
}
