//go:build !unix && !windows

package driver

import (
	"errors"
	"os"
)

func lockLinks(*os.File, os.FileInfo) (uint64, error) {
	return 0, errors.ErrUnsupported
}
