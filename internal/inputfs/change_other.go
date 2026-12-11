//go:build !darwin && !linux

package inputfs

import "io/fs"

const cacheListings = false

func sameChangeTime(a, b fs.FileInfo) bool { return false }
