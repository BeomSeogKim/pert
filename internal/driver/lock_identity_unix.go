//go:build unix

package driver

import (
	"errors"
	"os"
	"syscall"
)

func lockLinks(_ *os.File, info os.FileInfo) (uint64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return uint64(stat.Nlink), nil
}
