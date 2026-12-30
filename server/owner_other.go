//go:build !linux

package main

import "io/fs"

func isRoot() bool                                { return false }
func ownerOf(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
func hardLinks(fs.FileInfo) uint64                { return 1 }
