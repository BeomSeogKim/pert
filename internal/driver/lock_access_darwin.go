package driver

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

type lockFileAccess struct {
	uid, gid     uint32
	owner, group [16]byte
}

// J36: a replacement must keep the old owner, group and mode. Only local
// APFS files with established basic access metadata can be replaced.
func readLockAccess(f *os.File) (lockFileAccess, error) {
	defer runtime.KeepAlive(f)
	fd := f.Fd()
	var volume syscall.Statfs_t
	if err := syscall.Fstatfs(int(fd), &volume); err != nil {
		return lockFileAccess{}, err
	}
	const mountLocal = 0x00001000
	const mountIgnoreOwnership = 0x00200000
	if volume.Fstypename != [16]int8{'a', 'p', 'f', 's'} || volume.Flags&(mountLocal|mountIgnoreOwnership) != mountLocal {
		return lockFileAccess{}, errors.ErrUnsupported
	}

	// sys/kauth.h: the fixed kauth_filesec header plus the ACL count and flags.
	// fstat64_extended reports the full size even if the array will not fit.
	var security struct {
		magic        uint32
		owner, group [16]byte
		entries      uint32
		flags        uint32
	}
	size := unsafe.Sizeof(security)
	var stat syscall.Stat_t
	_, _, err := syscall.Syscall6(syscall.SYS_FSTAT64_EXTENDED, fd, uintptr(unsafe.Pointer(&stat)),
		uintptr(unsafe.Pointer(&security)), uintptr(unsafe.Pointer(&size)), 0, 0)
	if err != 0 {
		return lockFileAccess{}, err
	}
	const filesecMagic = 0x012cc16d
	const filesecNoACL = ^uint32(0)
	if size != unsafe.Sizeof(security) || security.magic != filesecMagic || security.entries != filesecNoACL ||
		security.flags != 0 || stat.Flags != 0 || stat.Mode&(syscall.S_ISUID|syscall.S_ISGID|syscall.S_ISVTX) != 0 {
		return lockFileAccess{}, errors.ErrUnsupported
	}
	return lockFileAccess{uid: stat.Uid, gid: stat.Gid, owner: security.owner, group: security.group}, nil
}
