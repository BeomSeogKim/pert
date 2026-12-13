//go:build !darwin

package driver

import (
	"errors"
	"os"
)

type lockFileAccess struct{}

func readLockAccess(*os.File) (lockFileAccess, error) {
	return lockFileAccess{}, errors.ErrUnsupported
}
