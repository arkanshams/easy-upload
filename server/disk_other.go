//go:build !linux

package main

// Only used when developing on another system; 0 means unknown.
func diskSpace(string) (free, total uint64) { return 0, 0 }
