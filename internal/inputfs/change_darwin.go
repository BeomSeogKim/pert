package inputfs

import (
	"io/fs"
	"syscall"
)

const cacheListings = true

func sameChangeTime(a, b fs.FileInfo) bool {
	return a.Sys().(*syscall.Stat_t).Ctimespec == b.Sys().(*syscall.Stat_t).Ctimespec
}
