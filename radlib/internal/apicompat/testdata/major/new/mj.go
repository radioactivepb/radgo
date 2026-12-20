package mj

import "example.com/mj/v2/sub"

// Use takes a type of a sibling package.
func Use(t sub.T) {}

// Change changes its signature in v2.
func Change(x string) {}
