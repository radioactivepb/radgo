//go:build !unix && !windows

package fswatch

import "io/fs"

type fileID struct{}

func (f fileID) valid() bool { return false }

const idCostly = false

func idOf(string, fs.FileInfo) fileID { return fileID{} }

func isNotDir(error) bool { return false }

func transient(error) bool { return false }
